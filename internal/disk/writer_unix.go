//go:build !windows

package disk

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"piwinshrink/internal/compress"
	"piwinshrink/internal/partition"
)

// IsRunningAsAdmin returns true on Linux and macOS when running with effective UID 0 (root).
func IsRunningAsAdmin() bool {
	return os.Geteuid() == 0
}

// ReadPhysicalDriveToImage reads a verified SD card strictly read-only on Linux or macOS into dstImgPath.
func ReadPhysicalDriveToImage(ctx context.Context, driveNumber int, dstImgPath string, smartLimit bool, cb compress.ProgressFunc) (int64, error) {
	driveInfo, err := VerifySafeSDCardTarget(ctx, driveNumber)
	if err != nil {
		return 0, err
	}
	if !IsRunningAsAdmin() {
		return 0, errors.New("fuer den direkten Lesezugriff auf physische SD-Karten sind Root-/Administratorrechte erforderlich")
	}

	rawPath := rawDevicePath(driveInfo)
	devFile, err := os.Open(rawPath)
	if err != nil {
		// Fallback to standard block device path if /dev/rdiskN failed
		devFile, err = os.Open(driveInfo.DevicePath)
		if err != nil {
			return 0, fmt.Errorf("Zugriff auf %s fehlgeschlagen: %w", driveInfo.DevicePath, err)
		}
	}
	defer devFile.Close()

	readLimit := int64(driveInfo.SizeBytes)
	if smartLimit {
		if tbl, tErr := partition.ReadTable(devFile); tErr == nil {
			if last, lErr := tbl.LastPartition(); lErr == nil {
				partEnd := int64((last.EndLBA + 1) * partition.SectorSize)
				if tbl.Scheme == partition.SchemeGPT {
					partEnd += 64 * partition.SectorSize
				}
				const align = 4 * 1024 * 1024
				partEnd = ((partEnd + align - 1) / align) * align
				if partEnd > 0 && partEnd < readLimit {
					readLimit = partEnd
				}
			}
		}
		_, _ = devFile.Seek(0, io.SeekStart)
	}

	if err := os.MkdirAll(filepath.Dir(dstImgPath), 0o755); err != nil {
		return 0, err
	}
	if avail, root, spErr := GetFreeSpaceForPath(dstImgPath); spErr == nil && avail < readLimit+safetyMarginBytes {
		return 0, fmt.Errorf("nicht genuegend Speicherplatz auf %s: SD-Backup benoetigt %s, verfuegbar sind nur %s",
			root, humanBytes(readLimit+safetyMarginBytes), humanBytes(avail))
	}

	out, err := os.OpenFile(dstImgPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	completed := false
	defer func() {
		out.Close()
		if !completed {
			_ = os.Remove(dstImgPath)
		}
	}()

	const chunkSize = 4 * 1024 * 1024
	buf := make([]byte, chunkSize)
	var totalWritten int64
	start := time.Now()
	lastEmit := time.Time{}

	for totalWritten < readLimit {
		if err := ctx.Err(); err != nil {
			return totalWritten, err
		}
		rem := readLimit - totalWritten
		toRead := int64(chunkSize)
		if rem < toRead {
			toRead = ((rem + 4095) / 4096) * 4096
		}
		n, rErr := io.ReadFull(devFile, buf[:toRead])
		if rErr != nil && !errors.Is(rErr, io.EOF) && !errors.Is(rErr, io.ErrUnexpectedEOF) {
			return totalWritten, fmt.Errorf("Lesefehler auf %s bei Offset %d: %w", rawPath, totalWritten, rErr)
		}
		if n == 0 {
			break
		}
		writeN := int64(n)
		if writeN > rem {
			writeN = rem
		}
		if _, wErr := out.Write(buf[:writeN]); wErr != nil {
			return totalWritten, wErr
		}
		totalWritten += writeN

		now := time.Now()
		if cb != nil && (now.Sub(lastEmit) >= 150*time.Millisecond || totalWritten >= readLimit) {
			lastEmit = now
			elapsed := now.Sub(start).Seconds()
			var mbps float64
			if elapsed > 0 {
				mbps = (float64(totalWritten) / (1024 * 1024)) / elapsed
			}
			cb(totalWritten, readLimit, mbps)
		}
	}

	if err := out.Sync(); err != nil {
		return totalWritten, err
	}
	completed = true
	return totalWritten, nil
}

// WriteImageToSDCard safely unmounts and flashes a raw or compressed image onto a verified SD card on Linux or macOS.
func WriteImageToSDCard(ctx context.Context, opts WriteOptions) (*WriteResult, error) {
	startTime := time.Now()
	logLine := func(s string) {
		if opts.OnLog != nil {
			opts.OnLog(s)
		}
	}

	driveInfo, err := VerifySafeSDCardTarget(ctx, opts.DriveNumber)
	if err != nil {
		return nil, err
	}
	if !IsRunningAsAdmin() {
		return nil, errors.New("fuer das Beschreiben einer SD-Karte sind Root-/Administratorrechte erforderlich")
	}

	logLine(fmt.Sprintf("Sicherheitspruefung bestanden: %s (%s, %.2f GiB)",
		driveInfo.DevicePath, driveInfo.FriendlyName, float64(driveInfo.SizeBytes)/(1024*1024*1024)))

	stream, totalEstBytes, cleanupStream, err := openImageReadStream(ctx, opts.ImagePath, opts.ExpectedUnpackedSz)
	if err != nil {
		return nil, err
	}
	defer cleanupStream()

	if totalEstBytes > 0 && uint64(totalEstBytes) > driveInfo.SizeBytes {
		return nil, fmt.Errorf("Image (%d MiB) ist groesser als die ausgewaehlte SD-Karte (%d MiB)",
			totalEstBytes/(1024*1024), driveInfo.SizeBytes/(1024*1024))
	}

	if err := unmountDrivePartitions(ctx, driveInfo, logLine); err != nil {
		return nil, err
	}

	rawPath := rawDevicePath(driveInfo)
	devFile, err := os.OpenFile(rawPath, os.O_RDWR|os.O_SYNC, 0)
	if err != nil {
		devFile, err = os.OpenFile(driveInfo.DevicePath, os.O_RDWR|os.O_SYNC, 0)
		if err != nil {
			return nil, fmt.Errorf("SD-Karte %s konnte nicht zum Schreiben geoeffnet werden: %w", rawPath, err)
		}
		rawPath = driveInfo.DevicePath
	}
	defer devFile.Close()

	chunkBuf := make([]byte, flashChunkSize)
	firstChunkSaved := make([]byte, flashChunkSize)
	zeroBuf := make([]byte, flashChunkSize)

	hasher := sha256.New()
	var totalWritten int64
	var firstChunkValidLen int
	hasFirstChunk := false

	writeStart := time.Now()
	lastEmit := time.Time{}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, rErr := readFullOrEOF(stream, chunkBuf)
		if n > 0 {
			if uint64(totalWritten+int64(n)) > driveInfo.SizeBytes {
				return nil, fmt.Errorf("entpacktes Image ueberschreitet die Kapazitaet der SD-Karte")
			}
			alignedLen := ((n + alignBlockSize - 1) / alignBlockSize) * alignBlockSize
			if alignedLen > n {
				clear(chunkBuf[n:alignedLen])
			}
			hasher.Write(chunkBuf[:alignedLen])

			if totalWritten == 0 {
				copy(firstChunkSaved[:alignedLen], chunkBuf[:alignedLen])
				firstChunkValidLen = alignedLen
				hasFirstChunk = true
				if _, err := devFile.WriteAt(zeroBuf[:alignedLen], 0); err != nil {
					return nil, fmt.Errorf("Schreibfehler bei Sektor 0 auf %s: %w", rawPath, err)
				}
			} else {
				if _, err := devFile.WriteAt(chunkBuf[:alignedLen], totalWritten); err != nil {
					return nil, fmt.Errorf("Schreibfehler bei Offset %d auf %s: %w", totalWritten, rawPath, err)
				}
			}

			totalWritten += int64(alignedLen)
			now := time.Now()
			if opts.OnStageProgress != nil && (now.Sub(lastEmit) >= 140*time.Millisecond || rErr == io.EOF) {
				lastEmit = now
				elapsed := now.Sub(writeStart).Seconds()
				var mbps float64
				if elapsed > 0 {
					mbps = (float64(totalWritten) / (1024 * 1024)) / elapsed
				}
				est := totalEstBytes
				if est < totalWritten {
					est = totalWritten
				}
				opts.OnStageProgress("write", totalWritten, est, mbps)
			}
		}

		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			return nil, fmt.Errorf("Fehler beim Lesen/Entpacken des Quell-Images: %w", rErr)
		}
	}

	if !hasFirstChunk || totalWritten == 0 {
		return nil, errors.New("Quell-Image ist leer (0 Bytes)")
	}

	// Write saved first 4 MiB (MBR/GPT + Bootsector) last so OS automounters never jump in mid-write
	if _, err := devFile.WriteAt(firstChunkSaved[:firstChunkValidLen], 0); err != nil {
		return nil, fmt.Errorf("Fehler beim Schreiben des Partitionsheaders: %w", err)
	}
	_ = devFile.Sync()
	expectedSum := fmt.Sprintf("%x", hasher.Sum(nil))

	verified := false
	if opts.VerifyAfterWrite {
		logLine("Starte SHA-256 Read-Back-Verifikation...")
		verifyHash := sha256.New()
		vStart := time.Now()
		var verifiedBytes int64
		for verifiedBytes < totalWritten {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			rem := totalWritten - verifiedBytes
			toRead := flashChunkSize
			if rem < int64(toRead) {
				toRead = int(rem)
			}
			if _, err := devFile.ReadAt(chunkBuf[:toRead], verifiedBytes); err != nil {
				return nil, fmt.Errorf("Verifikations-Lesefehler bei Offset %d: %w", verifiedBytes, err)
			}
			verifyHash.Write(chunkBuf[:toRead])
			verifiedBytes += int64(toRead)

			if opts.OnStageProgress != nil {
				elapsed := time.Since(vStart).Seconds()
				var mbps float64
				if elapsed > 0 {
					mbps = (float64(verifiedBytes) / (1024 * 1024)) / elapsed
				}
				opts.OnStageProgress("verify", verifiedBytes, totalWritten, mbps)
			}
		}
		gotSum := fmt.Sprintf("%x", verifyHash.Sum(nil))
		if !strings.EqualFold(gotSum, expectedSum) {
			return nil, fmt.Errorf("Verifikation fehlgeschlagen (erwartet %s, gelesen %s)", expectedSum[:12], gotSum[:12])
		}
		verified = true
		logLine("Verifikation erfolgreich (100% SHA-256 Match).")
	}

	if opts.PostFlash != nil {
		logLine("Wende OS-Customisation auf Boot-Partition an...")
		alignedRW := &posixAlignedRW{f: devFile, page: make([]byte, alignBlockSize)}
		if err := opts.PostFlash(alignedRW); err != nil {
			return nil, fmt.Errorf("OS-Customisation fehlgeschlagen: %w", err)
		}
		_ = devFile.Sync()
	}

	refreshKernelPartitionTable(driveInfo)

	return &WriteResult{
		DriveNumber:  opts.DriveNumber,
		DevicePath:   driveInfo.DevicePath,
		BytesWritten: totalWritten,
		Verified:     verified,
		SHA256Hex:    expectedSum,
		Elapsed:      time.Since(startTime),
	}, nil
}

// posixAlignedRW ensures 4096-byte aligned reads and writes when operating on macOS /dev/rdiskN character devices.
type posixAlignedRW struct {
	f    *os.File
	page []byte
}

func (a *posixAlignedRW) ReadAt(p []byte, off int64) (int, error) {
	copied := 0
	for copied < len(p) {
		curOff := off + int64(copied)
		alignedOff := (curOff / alignBlockSize) * alignBlockSize
		inPage := int(curOff - alignedOff)
		if _, err := a.f.ReadAt(a.page, alignedOff); err != nil {
			return copied, err
		}
		avail := alignBlockSize - inPage
		rem := len(p) - copied
		if avail > rem {
			avail = rem
		}
		copy(p[copied:copied+avail], a.page[inPage:inPage+avail])
		copied += avail
	}
	return copied, nil
}

func (a *posixAlignedRW) WriteAt(p []byte, off int64) (int, error) {
	written := 0
	for written < len(p) {
		curOff := off + int64(written)
		alignedOff := (curOff / alignBlockSize) * alignBlockSize
		inPage := int(curOff - alignedOff)
		avail := alignBlockSize - inPage
		rem := len(p) - written
		if avail > rem {
			avail = rem
		}
		if inPage != 0 || avail != alignBlockSize {
			if _, err := a.f.ReadAt(a.page, alignedOff); err != nil {
				return written, err
			}
		}
		copy(a.page[inPage:inPage+avail], p[written:written+avail])
		if _, err := a.f.WriteAt(a.page, alignedOff); err != nil {
			return written, err
		}
		written += avail
	}
	return written, nil
}
