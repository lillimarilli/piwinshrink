//go:build linux

package disk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// RelaunchAsAdmin restarts the application via pkexec on Linux desktops.
func RelaunchAsAdmin(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	pkexec, err := exec.LookPath("pkexec")
	if err != nil {
		return errors.New("pkexec nicht gefunden – bitte das Programm im Terminal mit 'sudo' starten")
	}
	cmdArgs := []string{"env"}
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR"} {
		if v := os.Getenv(k); v != "" {
			cmdArgs = append(cmdArgs, k+"="+v)
		}
	}
	cmdArgs = append(cmdArgs, exe)
	cmdArgs = append(cmdArgs, args...)
	return exec.Command(pkexec, cmdArgs...).Start()
}

type lsblkOutput struct {
	Blockdevices []lsblkNode `json:"blockdevices"`
}

type lsblkNode struct {
	Name        string      `json:"name"`
	KName       string      `json:"kname"`
	Path        string      `json:"path"`
	Size        json.Number `json:"size"`
	RM          bool        `json:"rm"`
	Hotplug     bool        `json:"hotplug"`
	Tran        string      `json:"tran"`
	Type        string      `json:"type"`
	Model       string      `json:"model"`
	Mountpoints []string    `json:"mountpoints"`
	Children    []lsblkNode `json:"children"`
}

// ListRemovableDrives enumerates ONLY genuine SD/microSD card devices on Linux,
// blocking all internal NVMe/SATA disks AND external USB hard drives/SSDs (where /sys/block/<dev>/removable == 0).
func ListRemovableDrives(ctx context.Context) ([]DriveInfo, error) {
	out, err := exec.CommandContext(ctx, "lsblk", "-J", "-b", "-o", "NAME,KNAME,PATH,SIZE,RM,HOTPLUG,TRAN,TYPE,MODEL,MOUNTPOINTS").Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk Abfrage fehlgeschlagen: %w", err)
	}

	var parsed lsblkOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, err
	}

	var result []DriveInfo
	for idx, dev := range parsed.Blockdevices {
		if dev.Type != "disk" {
			continue
		}
		sz, _ := strconv.ParseUint(dev.Size.String(), 10, 64)
		if sz == 0 || sz > maxSDCardSizeBytes {
			continue
		}
		if hasProtectedLinuxMount(dev) {
			continue
		}

		kname := dev.KName
		if kname == "" {
			kname = dev.Name
		}
		tranLower := strings.ToLower(strings.TrimSpace(dev.Tran))
		sysRemovable := readSysBlockRemovable(kname)

		// Strict rule: native MMC/SD bus OR USB card reader with kernel removable=="1"!
		// External USB HDDs/SSDs report tran=="usb" with /sys/block/sdX/removable == "0".
		isGenuineSD := tranLower == "mmc" || tranLower == "sd" || strings.HasPrefix(kname, "mmcblk") ||
			(tranLower == "usb" && (dev.RM || sysRemovable))
		if !isGenuineSD {
			continue
		}

		devPath := dev.Path
		if devPath == "" {
			devPath = "/dev/" + dev.Name
		}
		model := strings.TrimSpace(dev.Model)
		if model == "" {
			model = "SD/MMC Card (" + dev.Name + ")"
		}

		mounts := collectMounts(dev)
		driveNum := stableLinuxDiskNumber(dev.Name, idx)

		result = append(result, DriveInfo{
			Number:       driveNum,
			DevicePath:   devPath,
			FriendlyName: model,
			BusType:      strings.ToUpper(nonEmpty(dev.Tran, "SD/MMC")),
			MediaType:    "Removable Media",
			SizeBytes:    sz,
			DriveLetters: append([]string{devPath}, mounts...),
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
	allowed, err := ListRemovableDrives(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range allowed {
		if d.Number == driveNumber {
			if d.SizeBytes == 0 || d.SizeBytes > maxSDCardSizeBytes {
				return nil, fmt.Errorf("SICHERHEITS-SPERRE: Ungueltige SD-Kartengroesse auf %s", d.DevicePath)
			}
			return &d, nil
		}
	}
	return nil, fmt.Errorf("SICHERHEITS-SPERRE: Laufwerk #%d ist keine verifizierte SD-Karte (Festplatten gesperrt)", driveNumber)
}

func rawDevicePath(d *DriveInfo) string {
	return d.DevicePath
}

func unmountDrivePartitions(ctx context.Context, d *DriveInfo, logFn func(string)) error {
	matches, _ := filepath.Glob(d.DevicePath + "*")
	for _, p := range matches {
		if p == d.DevicePath {
			continue
		}
		_ = exec.CommandContext(ctx, "umount", p).Run()
	}
	if logFn != nil {
		logFn("Gemountete Partitionen auf " + d.DevicePath + " ausgehaengt.")
	}
	return nil
}

func refreshKernelPartitionTable(d *DriveInfo) {
	_ = exec.Command("partprobe", d.DevicePath).Run()
	_ = exec.Command("blockdev", "--rereadpt", d.DevicePath).Run()
}

func readSysBlockRemovable(kname string) bool {
	b, err := os.ReadFile(filepath.Join("/sys/block", filepath.Base(kname), "removable"))
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(b)) == "1"
}

func hasProtectedLinuxMount(n lsblkNode) bool {
	for _, mp := range n.Mountpoints {
		mp = strings.TrimSpace(mp)
		if mp == "/" || mp == "/boot" || mp == "/boot/efi" || mp == "/boot/firmware" ||
			mp == "/home" || mp == "/usr" || mp == "/var" || mp == "[SWAP]" {
			return true
		}
	}
	for _, ch := range n.Children {
		if hasProtectedLinuxMount(ch) {
			return true
		}
	}
	return false
}

func collectMounts(n lsblkNode) []string {
	var out []string
	for _, mp := range n.Mountpoints {
		if strings.TrimSpace(mp) != "" {
			out = append(out, mp)
		}
	}
	for _, ch := range n.Children {
		out = append(out, collectMounts(ch)...)
	}
	return out
}

func stableLinuxDiskNumber(name string, fallback int) int {
	if strings.HasPrefix(name, "mmcblk") {
		if n, err := strconv.Atoi(strings.TrimPrefix(name, "mmcblk")); err == nil {
			return 100 + n
		}
	}
	if strings.HasPrefix(name, "sd") && len(name) == 3 && name[2] >= 'a' && name[2] <= 'z' {
		return int(name[2] - 'a')
	}
	return 200 + fallback
}

func nonEmpty(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
