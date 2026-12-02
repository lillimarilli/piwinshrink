//go:build windows

package disk

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"piwinshrink/internal/compress"
	"piwinshrink/internal/partition"
)

const (
	ioctlDiskGetLengthInfo       = 0x0007405C
	ioctlVolumeGetVolumeDiskExts = 0x00560000
	ioctlStorageQueryProperty    = 0x002D1400
	createNoWindowFlag           = 0x08000000

	storageBusTypeUSB = 0x07
	storageBusTypeSD  = 0x0C
	storageBusTypeMMC = 0x0D
)

// IsRunningAsAdmin returns true if the current Windows process token is elevated.
func IsRunningAsAdmin() bool {
	var token windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token)
	if err != nil {
		return false
	}
	defer token.Close()
	return token.IsElevated()
}

// RelaunchAsAdmin triggers a Windows UAC prompt (`runas`) to restart the current executable elevated.
func RelaunchAsAdmin(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()

	verbPtr, _ := syscall.UTF16PtrFromString("runas")
	exePtr, _ := syscall.UTF16PtrFromString(exe)
	var argStr string
	if len(args) > 0 {
		quoted := make([]string, 0, len(args))
		for _, a := range args {
			quoted = append(quoted, syscall.EscapeArg(a))
		}
		argStr = strings.Join(quoted, " ")
	}
	argPtr, _ := syscall.UTF16PtrFromString(argStr)
	cwdPtr, _ := syscall.UTF16PtrFromString(cwd)

	return windows.ShellExecute(0, verbPtr, exePtr, argPtr, cwdPtr, windows.SW_SHOWNORMAL)
}

// queryKernelSDDescriptor queries IOCTL_STORAGE_QUERY_PROPERTY directly on \\.\PhysicalDriveN
// (works with 0 access rights, even without Administrator privileges!) to verify RemovableMedia & BusType.
func queryKernelSDDescriptor(driveNumber int) (isRemovableSD bool, busType uint32, err error) {
	devPath := fmt.Sprintf(`\\.\PhysicalDrive%d`, driveNumber)
	devUTF16, err := syscall.UTF16PtrFromString(devPath)
	if err != nil {
		return false, 0, err
	}

	h, err := windows.CreateFile(
		devUTF16,
		0, // Metadata-only query (IOCTL_STORAGE_QUERY_PROPERTY uses FILE_ANY_ACCESS)
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		return false, 0, err
	}
	defer windows.CloseHandle(h)

	// STORAGE_PROPERTY_QUERY { PropertyId: StorageDeviceProperty (0), QueryType: PropertyStandardQuery (0) }
	var query [12]byte
	var outBuf [512]byte
	var bytesRet uint32
	err = windows.DeviceIoControl(
		h,
		ioctlStorageQueryProperty,
		&query[0], uint32(len(query)),
		&outBuf[0], uint32(len(outBuf)),
		&bytesRet,
		nil,
	)
	if err != nil || bytesRet < 32 {
		return false, 0, fmt.Errorf("IOCTL_STORAGE_QUERY_PROPERTY fehlgeschlagen: %w", err)
	}

	removableFlag := outBuf[10] != 0
	busType = binary.LittleEndian.Uint32(outBuf[28:32])

	// Strict rule: Either native SD/MMC controller OR USB card reader with RemovableMedia == TRUE!
	// External USB HDDs/SSDs (like Sabrent, Samsung T7, WD Elements) report BusType=USB with RemovableMedia=FALSE.
	isSD := (busType == storageBusTypeSD || busType == storageBusTypeMMC) ||
		(busType == storageBusTypeUSB && removableFlag)

	return isSD, busType, nil
}

// systemDiskNumbers returns a map of PhysicalDrive numbers backing C: or %SystemDrive%.
func systemDiskNumbers() map[int]bool {
	sysMap := make(map[int]bool)
	sysDrive := os.Getenv("SystemDrive")
	if sysDrive == "" {
		sysDrive = "C:"
	}
	sysDrive = strings.TrimSuffix(sysDrive, `\`)

	for _, letter := range []string{sysDrive, "C:"} {
		exts := getVolumeDiskNumbers(`\\.\` + letter)
		for _, n := range exts {
			sysMap[n] = true
		}
	}
	return sysMap
}

func getVolumeDiskNumbers(volDevicePath string) []int {
	volUTF16, err := syscall.UTF16PtrFromString(volDevicePath)
	if err != nil {
		return nil
	}
	h, err := windows.CreateFile(
		volUTF16,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)

	var buf [256]byte
	var bytesRet uint32
	err = windows.DeviceIoControl(h, ioctlVolumeGetVolumeDiskExts, nil, 0, &buf[0], uint32(len(buf)), &bytesRet, nil)
	if err != nil || bytesRet < 12 {
		return nil
	}
	count := binary.LittleEndian.Uint32(buf[0:4])
	var out []int
	for i := uint32(0); i < count && (8+i*24+4) <= bytesRet; i++ {
		off := 8 + i*24
		out = append(out, int(binary.LittleEndian.Uint32(buf[off:off+4])))
	}
	return out
}

type psDiskRow struct {
	Number       int      `json:"Number"`
	FriendlyName string   `json:"FriendlyName"`
	BusType      string   `json:"BusType"`
	MediaType    string   `json:"MediaType"`
	Size         uint64   `json:"Size"`
	IsSystem     bool     `json:"IsSystem"`
	IsBoot       bool     `json:"IsBoot"`
	Letters      []string `json:"Letters"`
}

// ListRemovableDrives enumerates ONLY genuine SD/microSD card drives on Windows,
// strictly blocking all internal SSDs/HDDs AND external USB hard drives/SSDs.
func ListRemovableDrives(ctx context.Context) ([]DriveInfo, error) {
	sysDisks := systemDiskNumbers()

	psScript := `
$ErrorActionPreference = 'SilentlyContinue'
$wmiByIdx = @{}
Get-CimInstance Win32_DiskDrive | ForEach-Object { $wmiByIdx[[int]$_.Index] = [string]$_.MediaType }
$disks = Get-Disk | ForEach-Object {
    $d = $_
    $idx = [int]$d.Number
    $letters = @(Get-Partition -DiskNumber $idx | Where-Object { $_.DriveLetter } | ForEach-Object { "$($_.DriveLetter):" })
    $mType = if ($wmiByIdx.ContainsKey($idx)) { $wmiByIdx[$idx] } else { "" }
    [PSCustomObject]@{
        Number = $idx
        FriendlyName = [string]$d.FriendlyName
        BusType = [string]$d.BusType
        MediaType = $mType
        Size = [uint64]$d.Size
        IsSystem = [bool]$d.IsSystem
        IsBoot = [bool]$d.IsBoot
        Letters = $letters
    }
}
ConvertTo-Json -InputObject @($disks) -Compress
`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindowFlag,
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("Laufwerksabfrage fehlgeschlagen: %w", err)
	}

	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}

	var rows []psDiskRow
	if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
		var single psDiskRow
		if err2 := json.Unmarshal([]byte(trimmed), &single); err2 != nil {
			return nil, fmt.Errorf("ungueltige Laufwerksantwort: %w", err)
		}
		rows = []psDiskRow{single}
	}

	var result []DriveInfo
	for _, r := range rows {
		if r.Size == 0 || r.Size > maxSDCardSizeBytes {
			continue // Skip empty card-reader slots (0 B) and drives > 2 TiB SDXC spec
		}
		isSys := r.IsSystem || r.IsBoot || sysDisks[r.Number]
		for _, l := range r.Letters {
			if strings.EqualFold(l, "C:") {
				isSys = true
			}
		}
		if isSys {
			continue
		}

		// Layer 1: WMI MediaType check — block Fixed AND External hard disk media!
		mediaLower := strings.ToLower(strings.TrimSpace(r.MediaType))
		if strings.Contains(mediaLower, "fixed") || strings.Contains(mediaLower, "external hard disk") {
			continue
		}
		busUpper := strings.ToUpper(r.BusType)
		wmiRemovable := strings.Contains(mediaLower, "removable") || busUpper == "SD" || busUpper == "MMC"
		if !wmiRemovable {
			continue
		}

		// Layer 2: Direct Win32 Kernel IOCTL_STORAGE_QUERY_PROPERTY check
		kernelOK, _, kErr := queryKernelSDDescriptor(r.Number)
		if kErr != nil || !kernelOK {
			continue
		}

		result = append(result, DriveInfo{
			Number:       r.Number,
			DevicePath:   fmt.Sprintf(`\\.\PhysicalDrive%d`, r.Number),
			FriendlyName: r.FriendlyName,
			BusType:      r.BusType,
			MediaType:    r.MediaType,
			SizeBytes:    r.Size,
			DriveLetters: r.Letters,
			IsRemovable:  true,
			IsSystemDisk: false,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].SizeBytes < result[j].SizeBytes
	})

	return result, nil
}

// VerifySafeSDCardTarget performs an independent multi-layer safety check before ANY raw read or write.
// It guarantees that internal SSDs/HDDs and external USB hard drives can NEVER be overwritten.
func VerifySafeSDCardTarget(ctx context.Context, driveNumber int) (*DriveInfo, error) {
	if driveNumber < 0 {
		return nil, errors.New("ungueltige PhysicalDrive-Nummer")
	}
	sysDisks := systemDiskNumbers()
	if sysDisks[driveNumber] {
		return nil, fmt.Errorf("SICHERHEITS-SPERRE: PhysicalDrive%d ist das Windows-Systemlaufwerk", driveNumber)
	}

	kernelOK, _, err := queryKernelSDDescriptor(driveNumber)
	if err != nil {
		return nil, fmt.Errorf("Kernel-Geraetepruefung fuer PhysicalDrive%d fehlgeschlagen: %w", driveNumber, err)
	}
	if !kernelOK {
		return nil, fmt.Errorf("SICHERHEITS-SPERRE: PhysicalDrive%d ist KEIN SD-/Wechseldatentraeger (Festplatten und externe USB-Laufwerke sind gesperrt)", driveNumber)
	}

	// Cross-verify against WMI/CIM list (which also validates non-zero capacity <= 2 TiB and MediaType == Removable Media)
	allowed, err := ListRemovableDrives(ctx)
	if err != nil {
		return nil, fmt.Errorf("Sicherheitsabgleich der Wechseldatentraeger fehlgeschlagen: %w", err)
	}
	for _, d := range allowed {
		if d.Number == driveNumber {
			if d.SizeBytes == 0 {
				return nil, fmt.Errorf("keine SD-Karte in PhysicalDrive%d eingelegt (Kapazitaet 0 B)", driveNumber)
			}
			if d.SizeBytes > maxSDCardSizeBytes {
				return nil, fmt.Errorf("SICHERHEITS-SPERRE: PhysicalDrive%d ueberschreitet das SDXC-Maximum von 2 TiB", driveNumber)
			}
			return &d, nil
		}
	}
	return nil, fmt.Errorf("keine gueltige SD-Karte in PhysicalDrive%d gefunden (oder Laufwerk durch Festplattensperre blockiert)", driveNumber)
}

// ReadPhysicalDriveToImage reads a verified SD card (`\\.\PhysicalDriveN`) strictly read-only into dstImgPath.
func ReadPhysicalDriveToImage(ctx context.Context, driveNumber int, dstImgPath string, smartLimit bool, cb compress.ProgressFunc) (int64, error) {
	driveInfo, err := VerifySafeSDCardTarget(ctx, driveNumber)
	if err != nil {
		return 0, err
	}
	if !IsRunningAsAdmin() {
		return 0, errors.New("fuer den direkten Lesezugriff auf physische SD-Karten sind Administratorrechte erforderlich")
	}

	devPath := fmt.Sprintf(`\\.\PhysicalDrive%d`, driveNumber)
	devUTF16, err := syscall.UTF16PtrFromString(devPath)
	if err != nil {
		return 0, err
	}

	h, err := windows.CreateFile(
		devUTF16,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_SEQUENTIAL_SCAN,
		0,
	)
	if err != nil {
		return 0, fmt.Errorf("Zugriff auf %s fehlgeschlagen: %w", devPath, err)
	}
	defer windows.CloseHandle(h)

	var lengthBytes int64
	var bytesRet uint32
	err = windows.DeviceIoControl(
		h,
		ioctlDiskGetLengthInfo,
		nil, 0,
		(*byte)(unsafe.Pointer(&lengthBytes)),
		uint32(unsafe.Sizeof(lengthBytes)),
		&bytesRet,
		nil,
	)
	if err != nil || lengthBytes <= 0 {
		lengthBytes = int64(driveInfo.SizeBytes)
	}
	if lengthBytes <= 0 {
		return 0, fmt.Errorf("Kapazitaet von %s konnte nicht ermittelt werden: %w", devPath, err)
	}

	devFile := os.NewFile(uintptr(h), devPath)
	readLimit := lengthBytes

	if smartLimit {
		if tbl, tErr := partition.ReadTable(devFile); tErr == nil {
			if last, lErr := tbl.LastPartition(); lErr == nil {
				partEnd := int64((last.EndLBA + 1) * partition.SectorSize)
				if tbl.Scheme == partition.SchemeGPT {
					partEnd += 64 * partition.SectorSize
				}
				const align = 4 * 1024 * 1024
				partEnd = ((partEnd + align - 1) / align) * align
				if partEnd > 0 && partEnd < lengthBytes {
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
			strings.TrimSuffix(root, `\`), humanBytes(readLimit+safetyMarginBytes), humanBytes(avail))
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
			toRead = ((rem + 511) / 512) * 512
		}

		n, rErr := io.ReadFull(devFile, buf[:toRead])
		if rErr != nil && !errors.Is(rErr, io.EOF) && !errors.Is(rErr, io.ErrUnexpectedEOF) {
			return totalWritten, fmt.Errorf("Lesefehler auf %s bei Offset %d: %w", devPath, totalWritten, rErr)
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
