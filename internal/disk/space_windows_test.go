//go:build windows

package disk_test

import (
	"path/filepath"
	"testing"

	"piwinshrink/internal/disk"
)

func TestGetFreeSpaceAndWriteChecks(t *testing.T) {
	tmp := t.TempDir()
	nonExistentFile := filepath.Join(tmp, "subdir", "nested", "output.img")

	avail, root, err := disk.GetFreeSpaceForPath(nonExistentFile)
	if err != nil {
		t.Fatalf("GetFreeSpaceForPath failed: %v", err)
	}
	if avail <= 0 || root == "" {
		t.Fatalf("unexpected free space result: avail=%d, root=%q", avail, root)
	}
	t.Logf("Free space on %s: %.2f GiB", root, float64(avail)/(1024*1024*1024))

	// 1. Should reject when unpacked image exceeds SD card capacity
	tooSmallSD, err := disk.CheckWriteAndDownloadSpace(tmp, 500*1024*1024, true, 16*1024*1024*1024, 8*1024*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if tooSmallSD.Fits {
		t.Fatal("expected CheckWriteAndDownloadSpace to reject 16 GiB image on 8 GiB SD card")
	}

	// 2. Should reject impossible 900 TiB download on local PC cache drive
	tooBigDownload, err := disk.CheckWriteAndDownloadSpace(tmp, 900*1024*1024*1024*1024, false, 4*1024*1024*1024, 32*1024*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if tooBigDownload.Fits {
		t.Fatal("expected CheckWriteAndDownloadSpace to reject 900 TiB download")
	}

	// 3. Reasonable 500 MiB download + 4 GiB image on 16 GiB SD card should pass
	okRes, err := disk.CheckWriteAndDownloadSpace(tmp, 500*1024*1024, false, 4*1024*1024*1024, 16*1024*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if !okRes.Fits {
		t.Fatalf("expected reasonable write/download space check to pass, got: %s", okRes.Summary)
	}
}
