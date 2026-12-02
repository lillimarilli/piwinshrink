//go:build windows

package disk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"piwinshrink/internal/partition"
)

func configureDiskHiddenCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindowFlag}
}

// GetFreeSpaceForPath queries Win32 GetDiskFreeSpaceExW on the nearest existing directory of targetPath.
func GetFreeSpaceForPath(targetPath string) (availableBytes int64, driveRoot string, err error) {
	dir, err := nearestExistingDir(targetPath)
	if err != nil {
		return 0, "", err
	}
	driveRoot = filepath.VolumeName(dir)
	if driveRoot != "" && !strings.HasSuffix(driveRoot, `\`) {
		driveRoot += `\`
	}

	dirUTF16, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, driveRoot, err
	}

	var freeCaller, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(dirUTF16, &freeCaller, &totalBytes, &totalFree); err != nil {
		return 0, driveRoot, fmt.Errorf("Speicherplatzabfrage fuer %s fehlgeschlagen: %w", dir, err)
	}
	return int64(freeCaller), driveRoot, nil
}

func peekSmartReadBytes(devicePath string, maxLen int64) int64 {
	devUTF16, err := syscall.UTF16PtrFromString(devicePath)
	if err != nil {
		return maxLen
	}
	h, err := windows.CreateFile(devUTF16, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return maxLen
	}
	defer windows.CloseHandle(h)

	f := os.NewFile(uintptr(h), devicePath)
	tbl, err := partition.ReadTable(f)
	if err != nil {
		return maxLen
	}
	last, err := tbl.LastPartition()
	if err != nil {
		return maxLen
	}
	partEnd := int64((last.EndLBA + 1) * partition.SectorSize)
	if tbl.Scheme == partition.SchemeGPT {
		partEnd += 64 * partition.SectorSize
	}
	const align = 4 * 1024 * 1024
	partEnd = ((partEnd + align - 1) / align) * align
	if partEnd > 0 && partEnd < maxLen {
		return partEnd
	}
	return maxLen
}
