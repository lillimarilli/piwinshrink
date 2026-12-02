//go:build windows

package disk

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fsctlLockVolume           = 0x00090018
	fsctlUnlockVolume         = 0x0009001C
	fsctlDismountVolume       = 0x00090020
	fsctlAllowExtendedDasdIO  = 0x00090083
	ioctlDiskUpdateProperties = 0x00070140
)

// allocPageAligned allocates memory via VirtualAlloc guaranteed to be 4096-byte page aligned
// as required by Win32 FILE_FLAG_NO_BUFFERING on raw disk handles.
func allocPageAligned(size int) ([]byte, func(), error) {
	addr, err := windows.VirtualAlloc(0, uintptr(size), windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		return nil, nil, err
	}
	slice := unsafe.Slice((*byte)(unsafe.Pointer(addr)), size)
	freeFn := func() {
		_ = windows.VirtualFree(addr, 0, windows.MEM_RELEASE)
	}
	return slice, freeFn, nil
}

// lockAndDismountDriveVolumes finds every mounted volume residing on driveNumber,
// locks it exclusively and dismounts its filesystem so Windows allows raw PhysicalDrive writes.
func lockAndDismountDriveVolumes(driveNumber int, logFn func(string)) ([]windows.Handle, func(), error) {
	var locked []windows.Handle
	cleanup := func() {
		for _, h := range locked {
			var ret uint32
			_ = windows.DeviceIoControl(h, fsctlUnlockVolume, nil, 0, nil, 0, &ret, nil)
			_ = windows.CloseHandle(h)
		}
		locked = nil
	}

	candidates := collectVolumePathsForDisk(driveNumber)
	for _, volPath := range candidates {
		volUTF16, err := syscall.UTF16PtrFromString(volPath)
		if err != nil {
			continue
		}
		h, err := windows.CreateFile(
			volUTF16,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
			nil,
			windows.OPEN_EXISTING,
			0,
			0,
		)
		if err != nil {
			continue
		}

		var bytesRet uint32
		_ = windows.DeviceIoControl(h, fsctlAllowExtendedDasdIO, nil, 0, nil, 0, &bytesRet, nil)

		// Retry FSCTL_LOCK_VOLUME briefly in case Explorer/Defender is finishing an index scan
		var lockErr error
		for attempt := 0; attempt < 15; attempt++ {
			lockErr = windows.DeviceIoControl(h, fsctlLockVolume, nil, 0, nil, 0, &bytesRet, nil)
			if lockErr == nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if lockErr != nil {
			// Fallback: dismount directly even if lock had an open Explorer preview handle
			if dErr := windows.DeviceIoControl(h, fsctlDismountVolume, nil, 0, nil, 0, &bytesRet, nil); dErr != nil {
				_ = windows.CloseHandle(h)
				cleanup()
				return nil, nil, fmt.Errorf("Volume %s auf SD-Karte wird von einem anderen Programm blockiert: %w", volPath, lockErr)
			}
		} else {
			_ = windows.DeviceIoControl(h, fsctlDismountVolume, nil, 0, nil, 0, &bytesRet, nil)
		}

		if logFn != nil {
			logFn(fmt.Sprintf("Volume %s gesperrt und ausgehaengt.", volPath))
		}
		locked = append(locked, h)
	}

	return locked, cleanup, nil
}

func collectVolumePathsForDisk(driveNumber int) []string {
	seen := make(map[string]bool)
	var out []string

	// 1. Check drive letters D:..Z:
	for c := 'D'; c <= 'Z'; c++ {
		dev := `\\.\` + string(c) + `:`
		for _, n := range getVolumeDiskNumbers(dev) {
			if n == driveNumber && !seen[dev] {
				seen[dev] = true
				out = append(out, dev)
			}
		}
	}

	// 2. Enumerate Volume{GUID} handles (catches partitions without drive letters!)
	var volNameBuf [windows.MAX_PATH]uint16
	findHandle, err := windows.FindFirstVolume(&volNameBuf[0], uint32(len(volNameBuf)))
	if err == nil {
		defer windows.FindVolumeClose(findHandle)
		for {
			volStr := windows.UTF16ToString(volNameBuf[:])
			volNoSlash := strings.TrimSuffix(volStr, `\`)
			if volNoSlash != "" && !seen[volNoSlash] {
				for _, n := range getVolumeDiskNumbers(volNoSlash) {
					if n == driveNumber {
						seen[volNoSlash] = true
						out = append(out, volNoSlash)
					}
				}
			}
			if windows.FindNextVolume(findHandle, &volNameBuf[0], uint32(len(volNameBuf))) != nil {
				break
			}
		}
	}
	return out
}

// WriteImageToSDCard safely flashes a raw or compressed (.zst/.xz/.gz) image onto a verified SD card.
func WriteImageToSDCard(ctx context.Context, opts WriteOptions) (*WriteResult, error) {
	startTime := time.Now()
	logLine := func(s string) {
		if opts.OnLog != nil {
			opts.OnLog(s)
		}
	}

	// CRITICAL 4-LAYER SAFETY BARRIER: Never allow internal or external hard drives!
	driveInfo, err := VerifySafeSDCardTarget(ctx, opts.DriveNumber)
	if err != nil {
		return nil, err
	}
	if !IsRunningAsAdmin() {
		return nil, errors.New("fuer das Beschreiben einer SD-Karte sind Administratorrechte erforderlich")
	}

	logLine(fmt.Sprintf("Sicherheitspruefung bestanden: PhysicalDrive%d (%s, %s, %.2f GiB)",
		driveInfo.Number, driveInfo.FriendlyName, driveInfo.MediaType, float64(driveInfo.SizeBytes)/(1024*1024*1024)))

	stream, totalEstBytes, cleanupStream, err := openImageReadStream(ctx, opts.ImagePath, opts.ExpectedUnpackedSz)
	if err != nil {
		return nil, err
	}
	defer cleanupStream()

	if totalEstBytes > 0 && uint64(totalEstBytes) > driveInfo.SizeBytes {
		return nil, fmt.Errorf("Image (%d MiB) ist groesser als die ausgewaehlte SD-Karte (%d MiB)",
			totalEstBytes/(1024*1024), driveInfo.SizeBytes/(1024*1024))
	}

	_, unlockVols, err := lockAndDismountDriveVolumes(opts.DriveNumber, logLine)
	if err != nil {
		return nil, err
	}
	defer unlockVols()

	devPath := fmt.Sprintf(`\\.\PhysicalDrive%d`, opts.DriveNumber)
	devUTF16, err := syscall.UTF16PtrFromString(devPath)
	if err != nil {
		return nil, err
	}

	hDisk, err := windows.CreateFile(
		devUTF16,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_WRITE_THROUGH,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("SD-Karte %s konnte nicht zum Schreiben geoeffnet werden: %w", devPath, err)
	}
	defer windows.CloseHandle(hDisk)

	var bytesRet uint32
	_ = windows.DeviceIoControl(hDisk, fsctlAllowExtendedDasdIO, nil, 0, nil, 0, &bytesRet, nil)

	chunkBuf, freeChunk, err := allocPageAligned(flashChunkSize)
	if err != nil {
		return nil, err
	}
	defer freeChunk()

	firstChunkSaved, freeFirst, err := allocPageAligned(flashChunkSize)
	if err != nil {
		return nil, err
	}
	defer freeFirst()

	zeroBuf, freeZero, err := allocPageAligned(flashChunkSize)
	if err != nil {
		return nil, err
	}
	defer freeZero()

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
				return nil, fmt.Errorf("entpacktes Image ueberschreitet die Kapazitaet der SD-Karte (%d GiB)", driveInfo.SizeBytes/(1024*1024*1024))
			}

			alignedLen := ((n + alignBlockSize - 1) / alignBlockSize) * alignBlockSize
			if alignedLen > n {
				clear(chunkBuf[n:alignedLen])
			}
			hasher.Write(chunkBuf[:alignedLen])

			if totalWritten == 0 {
				// Save first 4 MiB (MBR/GPT + Bootsector) for the very end & zero out sector 0..firstChunk now
				// so Windows Explorer does not try to mount partitions mid-write!
				copy(firstChunkSaved[:alignedLen], chunkBuf[:alignedLen])
				firstChunkValidLen = alignedLen
				hasFirstChunk = true
				if err := writeAtAligned(hDisk, zeroBuf[:alignedLen], 0); err != nil {
					return nil, fmt.Errorf("Schreibfehler auf SD-Karte bei Sektor 0: %w", err)
				}
			} else {
				if err := writeAtAligned(hDisk, chunkBuf[:alignedLen], totalWritten); err != nil {
					return nil, fmt.Errorf("Schreibfehler auf SD-Karte bei Offset %d: %w", totalWritten, err)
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

	// Write the saved first 4 MiB (MBR/GPT header) last!
	if err := writeAtAligned(hDisk, firstChunkSaved[:firstChunkValidLen], 0); err != nil {
		return nil, fmt.Errorf("Fehler beim abschliessenden Schreiben des Partitionsheaders: %w", err)
	}
	_ = windows.FlushFileBuffers(hDisk)
	expectedSum := fmt.Sprintf("%x", hasher.Sum(nil))

	// Optional read-back verification BEFORE applying PostFlash customisation (since customisation alters FAT sectors!)
	verified := false
	if opts.VerifyAfterWrite {
		logLine("Starte SHA-256 Read-Back-Verifikation der geschriebenen Sektoren...")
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
			if err := readAtAligned(hDisk, chunkBuf[:toRead], verifiedBytes); err != nil {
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
		if gotSum != expectedSum {
			return nil, fmt.Errorf("Verifikation fehlgeschlagen! Geschriebene SD-Daten stimmen nicht ueberein (erwartet %s, gelesen %s)", expectedSum[:12], gotSum[:12])
		}
		verified = true
		logLine("Verifikation erfolgreich (100% SHA-256 Match).")
	}

	// Apply OS Customisation directly onto the FAT boot partition while volumes are still locked!
	if opts.PostFlash != nil {
		logLine("Wende OS-Customisation auf Boot-Partition an...")
		alignedRW, err := NewAlignedBlockReadWriter(hDisk)
		if err != nil {
			return nil, err
		}
		if err := opts.PostFlash(alignedRW); err != nil {
			alignedRW.Close()
			return nil, fmt.Errorf("OS-Customisation fehlgeschlagen: %w", err)
		}
		alignedRW.Close()
		_ = windows.FlushFileBuffers(hDisk)
	}

	// Refresh Windows partition layout table
	_ = windows.DeviceIoControl(hDisk, ioctlDiskUpdateProperties, nil, 0, nil, 0, &bytesRet, nil)

	return &WriteResult{
		DriveNumber:  opts.DriveNumber,
		DevicePath:   devPath,
		BytesWritten: totalWritten,
		Verified:     verified,
		SHA256Hex:    expectedSum,
		Elapsed:      time.Since(startTime),
	}, nil
}

func writeAtAligned(h windows.Handle, alignedData []byte, offset int64) error {
	var ov windows.Overlapped
	ov.Offset = uint32(uint64(offset) & 0xFFFFFFFF)
	ov.OffsetHigh = uint32(uint64(offset) >> 32)
	var written uint32
	err := windows.WriteFile(h, alignedData, &written, &ov)
	if err != nil {
		return err
	}
	if int(written) != len(alignedData) {
		return io.ErrShortWrite
	}
	return nil
}

func readAtAligned(h windows.Handle, alignedData []byte, offset int64) error {
	var ov windows.Overlapped
	ov.Offset = uint32(uint64(offset) & 0xFFFFFFFF)
	ov.OffsetHigh = uint32(uint64(offset) >> 32)
	var readN uint32
	err := windows.ReadFile(h, alignedData, &readN, &ov)
	if err != nil {
		return err
	}
	if int(readN) != len(alignedData) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// AlignedBlockReadWriter adapts a Win32 NO_BUFFERING disk handle to arbitrary byte-granularity
// ReadAt and WriteAt calls via 4 KiB page-aligned read-modify-write.
type AlignedBlockReadWriter struct {
	h    windows.Handle
	page []byte
	free func()
}

func NewAlignedBlockReadWriter(h windows.Handle) (*AlignedBlockReadWriter, error) {
	buf, freeFn, err := allocPageAligned(alignBlockSize)
	if err != nil {
		return nil, err
	}
	return &AlignedBlockReadWriter{h: h, page: buf, free: freeFn}, nil
}

func (a *AlignedBlockReadWriter) Close() {
	if a.free != nil {
		a.free()
		a.free = nil
	}
}

func (a *AlignedBlockReadWriter) ReadAt(p []byte, off int64) (int, error) {
	copied := 0
	for copied < len(p) {
		curOff := off + int64(copied)
		alignedOff := (curOff / alignBlockSize) * alignBlockSize
		inPageOff := int(curOff - alignedOff)
		if err := readAtAligned(a.h, a.page, alignedOff); err != nil {
			return copied, err
		}
		avail := alignBlockSize - inPageOff
		rem := len(p) - copied
		if avail > rem {
			avail = rem
		}
		copy(p[copied:copied+avail], a.page[inPageOff:inPageOff+avail])
		copied += avail
	}
	return copied, nil
}

func (a *AlignedBlockReadWriter) WriteAt(p []byte, off int64) (int, error) {
	written := 0
	for written < len(p) {
		curOff := off + int64(written)
		alignedOff := (curOff / alignBlockSize) * alignBlockSize
		inPageOff := int(curOff - alignedOff)
		avail := alignBlockSize - inPageOff
		rem := len(p) - written
		if avail > rem {
			avail = rem
		}

		if inPageOff != 0 || avail != alignBlockSize {
			if err := readAtAligned(a.h, a.page, alignedOff); err != nil {
				return written, err
			}
		}
		copy(a.page[inPageOff:inPageOff+avail], p[written:written+avail])
		if err := writeAtAligned(a.h, a.page, alignedOff); err != nil {
			return written, err
		}
		written += avail
	}
	return written, nil
}

func (a *AlignedBlockReadWriter) Sync() error {
	return windows.FlushFileBuffers(a.h)
}
