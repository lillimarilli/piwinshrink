package disk

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/klauspost/pgzip"

	"piwinshrink/internal/bootfat"
	"piwinshrink/internal/image"
	"piwinshrink/internal/tools"
)

const (
	safetyMarginBytes  = 128 * 1024 * 1024             // 128 MiB reserve so host volume never hits 0 bytes free
	maxSDCardSizeBytes = 2 * 1024 * 1024 * 1024 * 1024 // 2 TiB max physical SDXC card standard
	alignBlockSize     = 4096
	flashChunkSize     = 4 * 1024 * 1024 // 4 MiB aligned flash blocks
)

// TargetReadWriter abstracts random-access reads and writes on a raw locked SD card across Windows/Linux/macOS.
type TargetReadWriter = bootfat.ReadWriterAt

// PostFlashHook runs while the raw SD card is still exclusively open/unmounted,
// allowing OS Customisation (user-data / firstrun.sh / cmdline.txt) to be written safely.
type PostFlashHook func(rw TargetReadWriter) error

// DriveInfo describes a verified physical SD/microSD card storage device.
type DriveInfo struct {
	Number       int      `json:"number"`
	DevicePath   string   `json:"devicePath"` // \\.\PhysicalDriveN, /dev/mmcblk0, /dev/sdX, or /dev/diskN
	FriendlyName string   `json:"friendlyName"`
	BusType      string   `json:"busType"`
	MediaType    string   `json:"mediaType"`
	SizeBytes    uint64   `json:"sizeBytes"`
	DriveLetters []string `json:"driveLetters"` // Drive letters on Windows or mountpoints/device name on Unix
	IsRemovable  bool     `json:"isRemovable"`
	IsSystemDisk bool     `json:"isSystemDisk"`
}

// SpaceCheckResult reports whether a target drive/folder (and/or SD card) has enough capacity.
type SpaceCheckResult struct {
	Fits               bool   `json:"fits"`
	TargetDriveRoot    string `json:"targetDriveRoot"`
	AvailableBytes     int64  `json:"availableBytes"`
	RequiredPeakBytes  int64  `json:"requiredPeakBytes"`
	EstimatedFinalSize int64  `json:"estimatedFinalSize,omitempty"`
	FitsInPlaceInstead bool   `json:"fitsInPlaceInstead,omitempty"`
	Summary            string `json:"summary"`
}

// WriteOptions configures flashing an image (raw or compressed) onto a verified SD card.
type WriteOptions struct {
	DriveNumber        int
	ImagePath          string
	ExpectedUnpackedSz int64
	VerifyAfterWrite   bool
	PostFlash          PostFlashHook
	OnStageProgress    func(stage string, doneBytes, totalBytes int64, mbps float64)
	OnLog              func(msg string)
}

// WriteResult summarizes a completed SD card flashing run.
type WriteResult struct {
	DriveNumber  int           `json:"driveNumber"`
	DevicePath   string        `json:"devicePath"`
	BytesWritten int64         `json:"bytesWritten"`
	Verified     bool          `json:"verified"`
	SHA256Hex    string        `json:"sha256Hex"`
	Elapsed      time.Duration `json:"elapsed"`
}

// CheckShrinkSpace estimates peak disk space needed when shrinking an image (Copy vs. In-Place + Compression).
func CheckShrinkSpace(inputPath, outputPath string, inPlace bool, compression string) (*SpaceCheckResult, error) {
	insp, err := image.Inspect(inputPath)
	if err != nil {
		return nil, err
	}

	checkPath := outputPath
	if inPlace || strings.TrimSpace(checkPath) == "" {
		checkPath = inputPath
	}
	avail, root, err := GetFreeSpaceForPath(checkPath)
	if err != nil {
		return nil, err
	}

	hasComp := strings.TrimSpace(compression) != ""
	var peakNeeded int64
	var estFinal int64

	if insp.IsCompressedInput {
		estUnpacked := int64(float64(insp.FileSizeBytes) * 3.2)
		estShrunk := int64(float64(estUnpacked) * 0.75)
		estFinal = estShrunk
		peakNeeded = estUnpacked + safetyMarginBytes
		if hasComp {
			estArchive := int64(float64(estShrunk) * 0.45)
			peakNeeded += estArchive
			estFinal = estArchive
		}
	} else {
		estShrunk := insp.EstimatedShrunkBytes
		if estShrunk <= 0 {
			estShrunk = insp.FileSizeBytes
		}
		estFinal = estShrunk
		var compTemp int64
		if hasComp {
			compTemp = int64(float64(estShrunk) * 0.45)
			estFinal = compTemp
		}

		if inPlace {
			peakNeeded = compTemp + 64*1024*1024
		} else {
			peakNeeded = insp.FileSizeBytes + compTemp + safetyMarginBytes
		}
	}

	fits := avail >= peakNeeded
	inPlacePeak := int64(64 * 1024 * 1024)
	if hasComp && !insp.IsCompressedInput {
		inPlacePeak += int64(float64(insp.EstimatedShrunkBytes) * 0.45)
	}
	fitsInPlace := !fits && !inPlace && !insp.IsCompressedInput && avail >= inPlacePeak

	rootClean := strings.TrimSuffix(root, `\`)
	if rootClean == "" {
		rootClean = root
	}
	var summary string
	if fits {
		summary = fmt.Sprintf("Speicher auf %s reicht aus (benoetigt max. %s, frei: %s)",
			rootClean, humanBytes(peakNeeded), humanBytes(avail))
	} else if fitsInPlace {
		summary = fmt.Sprintf("Zu wenig Platz auf %s fuer Arbeitskopie (benoetigt %s, frei %s) – Tipp: 'In-Place verkleinern' passt!",
			rootClean, humanBytes(peakNeeded), humanBytes(avail))
	} else {
		summary = fmt.Sprintf("NICHT GENUG PLATZ auf %s! Benoetigt %s, aber nur %s frei.",
			rootClean, humanBytes(peakNeeded), humanBytes(avail))
	}

	return &SpaceCheckResult{
		Fits:               fits,
		TargetDriveRoot:    root,
		AvailableBytes:     avail,
		RequiredPeakBytes:  peakNeeded,
		EstimatedFinalSize: estFinal,
		FitsInPlaceInstead: fitsInPlace,
		Summary:            summary,
	}, nil
}

// CheckSDBackupSpace checks whether reading an SD card into outputPath (+ optional compression) fits on the host disk.
func CheckSDBackupSpace(ctx context.Context, driveNumber int, smartRead bool, outputPath string, compression string) (*SpaceCheckResult, error) {
	dInfo, err := VerifySafeSDCardTarget(ctx, driveNumber)
	if err != nil {
		return nil, err
	}
	avail, root, err := GetFreeSpaceForPath(outputPath)
	if err != nil {
		return nil, err
	}

	readBytes := int64(dInfo.SizeBytes)
	if smartRead && IsRunningAsAdmin() {
		if peek := peekSmartReadBytes(dInfo.DevicePath, readBytes); peek > 0 && peek < readBytes {
			readBytes = peek
		}
	}

	peakNeeded := readBytes + safetyMarginBytes
	if strings.TrimSpace(compression) != "" {
		peakNeeded += int64(float64(readBytes) * 0.30)
	}

	rootClean := strings.TrimSuffix(root, `\`)
	if rootClean == "" {
		rootClean = root
	}
	fits := avail >= peakNeeded
	var summary string
	if fits {
		summary = fmt.Sprintf("Ziel %s OK (benoetigt max. %s, frei: %s)",
			rootClean, humanBytes(peakNeeded), humanBytes(avail))
	} else {
		summary = fmt.Sprintf("NICHT GENUG PLATZ auf %s! SD-Backup benoetigt ca. %s, frei sind nur %s.",
			rootClean, humanBytes(peakNeeded), humanBytes(avail))
	}

	return &SpaceCheckResult{
		Fits:              fits,
		TargetDriveRoot:   root,
		AvailableBytes:    avail,
		RequiredPeakBytes: peakNeeded,
		Summary:           summary,
	}, nil
}

// CheckWriteAndDownloadSpace checks BOTH host download-cache free space AND SD card target capacity.
func CheckWriteAndDownloadSpace(cacheDir string, downloadBytes int64, isCached bool, unpackedBytes int64, sdCardBytes uint64) (*SpaceCheckResult, error) {
	if sdCardBytes > 0 && unpackedBytes > 0 && uint64(unpackedBytes) > sdCardBytes {
		return &SpaceCheckResult{
			Fits:              false,
			TargetDriveRoot:   "SD-Karte",
			AvailableBytes:    int64(sdCardBytes),
			RequiredPeakBytes: unpackedBytes,
			Summary: fmt.Sprintf("SD-Karte zu klein! Entpacktes Image benoetigt %s, SD-Karte hat nur %s.",
				humanBytes(unpackedBytes), humanBytes(int64(sdCardBytes))),
		}, nil
	}

	if !isCached && downloadBytes > 0 {
		avail, root, err := GetFreeSpaceForPath(cacheDir)
		if err != nil {
			return nil, err
		}
		rootClean := strings.TrimSuffix(root, `\`)
		if rootClean == "" {
			rootClean = root
		}
		needed := downloadBytes + safetyMarginBytes
		if avail < needed {
			return &SpaceCheckResult{
				Fits:              false,
				TargetDriveRoot:   root,
				AvailableBytes:    avail,
				RequiredPeakBytes: needed,
				Summary: fmt.Sprintf("Zu wenig Platz fuer Download auf %s (benoetigt %s, frei %s)!",
					rootClean, humanBytes(needed), humanBytes(avail)),
			}, nil
		}
		return &SpaceCheckResult{
			Fits:              true,
			TargetDriveRoot:   root,
			AvailableBytes:    avail,
			RequiredPeakBytes: needed,
			Summary: fmt.Sprintf("Download-Speicher auf %s OK (Download %s, frei %s) & SD-Karte passt.",
				rootClean, humanBytes(downloadBytes), humanBytes(avail)),
		}, nil
	}

	return &SpaceCheckResult{
		Fits:              true,
		TargetDriveRoot:   "SD-Karte",
		AvailableBytes:    int64(sdCardBytes),
		RequiredPeakBytes: unpackedBytes,
		Summary: fmt.Sprintf("Kapazitaetspruefung OK (Image entpackt %s, SD-Karte %s).",
			humanBytes(unpackedBytes), humanBytes(int64(sdCardBytes))),
	}, nil
}

func openImageReadStream(ctx context.Context, path string, hintBytes int64) (io.Reader, int64, func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, nil, err
	}

	isComp, compFmt := image.DetectCompression(path)
	if !isComp {
		return f, st.Size(), func() { _ = f.Close() }, nil
	}

	est := hintBytes
	if est <= 0 {
		est = st.Size() * 3
	}

	switch compFmt {
	case "gzip":
		gr, err := pgzip.NewReader(f)
		if err != nil {
			stdGr, err2 := gzip.NewReader(f)
			if err2 != nil {
				f.Close()
				return nil, 0, nil, err
			}
			return stdGr, est, func() { _ = stdGr.Close(); _ = f.Close() }, nil
		}
		return gr, est, func() { _ = gr.Close(); _ = f.Close() }, nil

	case "zstd":
		zr, err := zstd.NewReader(f)
		if err != nil {
			f.Close()
			return nil, 0, nil, err
		}
		return zr, est, func() { zr.Close(); _ = f.Close() }, nil

	case "xz":
		xzExe, err := tools.Default().ResolveBinary("xz")
		if err != nil {
			f.Close()
			return nil, 0, nil, err
		}
		cmd := exec.CommandContext(ctx, xzExe, "-d", "-T0", "-c")
		cmd.Dir = filepath.Dir(xzExe)
		configureDiskHiddenCmd(cmd)
		cmd.Stdin = f
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			f.Close()
			return nil, 0, nil, err
		}
		if err := cmd.Start(); err != nil {
			f.Close()
			return nil, 0, nil, err
		}
		cleanup := func() {
			_ = stdout.Close()
			_ = cmd.Wait()
			_ = f.Close()
		}
		return stdout, est, cleanup, nil

	default:
		f.Close()
		return nil, 0, nil, fmt.Errorf("unbekanntes Kompressionsformat: %s", compFmt)
	}
}

func readFullOrEOF(r io.Reader, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			if errors.Is(err, io.EOF) {
				return total, io.EOF
			}
			return total, err
		}
	}
	return total, nil
}

func nearestExistingDir(targetPath string) (string, error) {
	if strings.TrimSpace(targetPath) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return os.TempDir(), nil
		}
		return wd, nil
	}
	abs, err := filepath.Abs(targetPath)
	if err != nil {
		return "", err
	}
	dir := abs
	for {
		st, sErr := os.Stat(dir)
		if sErr == nil && st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, nil
		}
		dir = parent
	}
}

func humanBytes(b int64) string {
	const u = 1024
	if b < u {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(u), 0
	for n := b / u; n >= u; n /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.2f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}
