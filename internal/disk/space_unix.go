//go:build !windows

package disk

import (
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/sys/unix"

	"piwinshrink/internal/partition"
)

func configureDiskHiddenCmd(cmd *exec.Cmd) {}

// GetFreeSpaceForPath queries POSIX statfs on Linux and macOS for available non-superuser disk space.
func GetFreeSpaceForPath(targetPath string) (availableBytes int64, driveRoot string, err error) {
	dir, err := nearestExistingDir(targetPath)
	if err != nil {
		return 0, "", err
	}
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, dir, fmt.Errorf("Speicherplatzabfrage fuer %s fehlgeschlagen: %w", dir, err)
	}
	bsize := uint64(st.Bsize)
	if bsize == 0 {
		bsize = 4096
	}
	avail := int64(uint64(st.Bavail) * bsize)
	return avail, dir, nil
}

func peekSmartReadBytes(devicePath string, maxLen int64) int64 {
	f, err := os.Open(devicePath)
	if err != nil {
		return maxLen
	}
	defer f.Close()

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
