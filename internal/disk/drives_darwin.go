//go:build darwin

package disk

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// RelaunchAsAdmin prompts macOS Authorization Services via osascript to restart elevated.
func RelaunchAsAdmin(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	quotedExe := `'` + strings.ReplaceAll(exe, `'`, `'\''`) + `'`
	for _, a := range args {
		quotedExe += ` '` + strings.ReplaceAll(a, `'`, `'\''`) + `'`
	}
	appleScript := fmt.Sprintf(`do shell script "%s >/dev/null 2>&1 &" with administrator privileges`, quotedExe)
	return exec.Command("osascript", "-e", appleScript).Start()
}

var (
	darwinDiskDevRe = regexp.MustCompile(`^/dev/disk(\d+)$`)
	darwinBytesRe   = regexp.MustCompile(`\((\d+)\s+Bytes\)`)
)

// ListRemovableDrives enumerates ONLY genuine removable SD/microSD cards on macOS
// (supporting both built-in MacBook Apple SDXC slots and external USB SD readers while
// strictly blocking internal Apple SSDs, APFS containers, and external USB/Thunderbolt HDDs/SSDs).
func ListRemovableDrives(ctx context.Context) ([]DriveInfo, error) {
	listOut, err := exec.CommandContext(ctx, "diskutil", "list").Output()
	if err != nil {
		return nil, fmt.Errorf("diskutil list fehlgeschlagen: %w", err)
	}

	seenDisks := make(map[int]string)
	for _, line := range strings.Split(string(listOut), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "/dev/disk") {
			continue
		}
		// Skip synthesized APFS virtual disks immediately
		if strings.Contains(strings.ToLower(line), "synthesized") || strings.Contains(strings.ToLower(line), "disk image") {
			continue
		}
		devToken := strings.Fields(line)[0]
		if m := darwinDiskDevRe.FindStringSubmatch(devToken); len(m) == 2 {
			num, _ := strconv.Atoi(m[1])
			seenDisks[num] = devToken
		}
	}

	var result []DriveInfo
	for num, devPath := range seenDisks {
		if num == 0 {
			continue // Never allow disk0 (macOS internal boot SSD)
		}
		infoOut, err := exec.CommandContext(ctx, "diskutil", "info", devPath).Output()
		if err != nil {
			continue
		}
		kv := parseDiskutilKeyValues(string(infoOut))

		// Block virtual / disk image devices
		if strings.EqualFold(kv["Virtual"], "Yes") {
			continue
		}

		// Layer 1: Must explicitly report Removable Media: Removable!
		// External USB/Thunderbolt SSDs & HDDs report "Fixed" here on macOS.
		remVal := strings.ToLower(kv["Removable Media"])
		if remVal != "removable" && !strings.HasPrefix(remVal, "yes") {
			continue
		}

		// Layer 2: Parse exact byte capacity and enforce 0 < size <= 2 TiB SDXC limit
		sizeBytes := parseDiskutilBytes(kv["Disk Size"])
		if sizeBytes == 0 || sizeBytes > maxSDCardSizeBytes {
			continue
		}

		proto := kv["Protocol"]
		protoLower := strings.ToLower(proto)
		// Allow Secure Digital (built-in Apple SDXC reader) or USB card readers
		if !strings.Contains(protoLower, "secure digital") && !strings.Contains(protoLower, "sd") && !strings.Contains(protoLower, "usb") {
			continue
		}

		name := kv["Device / Media Name"]
		if name == "" {
			name = "SD Card (" + devPath + ")"
		}

		result = append(result, DriveInfo{
			Number:       num,
			DevicePath:   devPath,
			FriendlyName: name,
			BusType:      proto,
			MediaType:    "Removable Media",
			SizeBytes:    sizeBytes,
			DriveLetters: []string{devPath},
			IsRemovable:  true,
			IsSystemDisk: false,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].SizeBytes < result[j].SizeBytes
	})
	return result, nil
}

func VerifySafeSDCardTarget(ctx context.Context, driveNumber int) (*DriveInfo, error) {
	if driveNumber <= 0 {
		return nil, fmt.Errorf("SICHERHEITS-SPERRE: disk%d ist das macOS-Systemlaufwerk", driveNumber)
	}
	allowed, err := ListRemovableDrives(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range allowed {
		if d.Number == driveNumber {
			return &d, nil
		}
	}
	return nil, fmt.Errorf("SICHERHEITS-SPERRE: /dev/disk%d ist keine verifizierte SD-Karte (interne & externe Festplatten sind gesperrt)", driveNumber)
}

// rawDevicePath returns /dev/rdiskN on macOS for unbuffered high-speed raw SD card I/O.
func rawDevicePath(d *DriveInfo) string {
	return fmt.Sprintf("/dev/rdisk%d", d.Number)
}

func unmountDrivePartitions(ctx context.Context, d *DriveInfo, logFn func(string)) error {
	out, err := exec.CommandContext(ctx, "diskutil", "unmountDisk", d.DevicePath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("diskutil unmountDisk %s fehlgeschlagen: %w (%s)", d.DevicePath, err, strings.TrimSpace(string(out)))
	}
	if logFn != nil {
		logFn(strings.TrimSpace(string(out)))
	}
	return nil
}

func refreshKernelPartitionTable(_ *DriveInfo) {}

func parseDiskutilKeyValues(text string) map[string]string {
	m := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		m[k] = v
	}
	return m
}

func parseDiskutilBytes(diskSizeField string) uint64 {
	m := darwinBytesRe.FindStringSubmatch(diskSizeField)
	if len(m) < 2 {
		return 0
	}
	v, _ := strconv.ParseUint(m[1], 10, 64)
	return v
}
