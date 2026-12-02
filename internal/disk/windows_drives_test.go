//go:build windows

package disk_test

import (
	"context"
	"strings"
	"testing"

	"piwinshrink/internal/disk"
)

func TestStrictSDCardHardwareGuard(t *testing.T) {
	ctx := context.Background()

	// 1. System drive 0 must NEVER pass VerifySafeSDCardTarget
	if _, err := disk.VerifySafeSDCardTarget(ctx, 0); err == nil {
		t.Fatal("CRITICAL: PhysicalDrive0 (internal SSD/system disk) was not blocked by VerifySafeSDCardTarget!")
	}

	// 2. ListRemovableDrives must NEVER contain Fixed or External hard disk media or >2TiB drives
	drives, err := disk.ListRemovableDrives(ctx)
	if err != nil {
		t.Fatalf("ListRemovableDrives failed: %v", err)
	}
	for _, d := range drives {
		t.Logf("Allowed SD Drive: #%d %s | Media=%q | Bus=%s | Size=%d GiB | Letters=%v",
			d.Number, d.FriendlyName, d.MediaType, d.BusType, d.SizeBytes/(1024*1024*1024), d.DriveLetters)
		mLow := strings.ToLower(d.MediaType)
		if strings.Contains(mLow, "fixed") || strings.Contains(mLow, "external hard disk") {
			t.Fatalf("CRITICAL: Hard disk leaked into SD card list: %+v", d)
		}
		if d.SizeBytes > 2*1024*1024*1024*1024 {
			t.Fatalf("CRITICAL: Drive > 2 TiB leaked into SD card list: %+v", d)
		}
		// Verify that VerifySafeSDCardTarget succeeds on every allowed SD card!
		verified, vErr := disk.VerifySafeSDCardTarget(ctx, d.Number)
		if vErr != nil {
			t.Fatalf("VerifySafeSDCardTarget unexpectedly rejected valid SD card #%d: %v", d.Number, vErr)
		}
		if verified.SizeBytes == 0 {
			t.Fatalf("VerifySafeSDCardTarget returned 0 B size for SD card #%d", d.Number)
		}
	}
}
