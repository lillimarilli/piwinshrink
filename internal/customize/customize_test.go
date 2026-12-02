package customize_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"piwinshrink/internal/bootfat"
	"piwinshrink/internal/customize"
)

func TestCryptSHA256_OfficialDrepperVector(t *testing.T) {
	// Official Ulrich Drepper SHA-256 crypt specification test vector (5000 rounds)
	got := customize.CryptSHA256WithSalt("Hello world!", "saltstring")
	want := "$5$saltstring$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5"
	if got != want {
		t.Fatalf("CryptSHA256 mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func createTestBootDiskImage(t *testing.T) (string, uint64) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "custom-test.img")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	const p1StartLBA = 2048
	const p1Sectors = 32768 // 16 MiB FAT16
	const totalBytes = (p1StartLBA + p1Sectors) * 512
	if err := f.Truncate(totalBytes); err != nil {
		t.Fatal(err)
	}

	// MBR with Partition 1
	var mbr [512]byte
	mbr[446] = 0x80
	mbr[446+4] = 0x0E
	binary.LittleEndian.PutUint32(mbr[446+8:446+12], p1StartLBA)
	binary.LittleEndian.PutUint32(mbr[446+12:446+16], p1Sectors)
	mbr[510] = 0x55
	mbr[511] = 0xAA
	if _, err := f.WriteAt(mbr[:], 0); err != nil {
		t.Fatal(err)
	}

	// Minimal FAT16 BPB + FAT1/2 + cmdline.txt & config.txt
	partStart := uint64(p1StartLBA * 512)
	const bps = 512
	const spc = 8 // 4 KiB cluster
	const rsvd = 4
	const numFATs = 2
	const rootEnts = 512
	const fatSectors = 64

	var bpb [512]byte
	copy(bpb[0:3], []byte{0xEB, 0x3C, 0x90})
	copy(bpb[3:11], []byte("MSDOS5.0"))
	binary.LittleEndian.PutUint16(bpb[11:13], bps)
	bpb[13] = spc
	binary.LittleEndian.PutUint16(bpb[14:16], rsvd)
	bpb[16] = numFATs
	binary.LittleEndian.PutUint16(bpb[17:19], rootEnts)
	binary.LittleEndian.PutUint16(bpb[19:21], uint16(p1Sectors))
	bpb[21] = 0xF8
	binary.LittleEndian.PutUint16(bpb[22:24], fatSectors)
	bpb[510] = 0x55
	bpb[511] = 0xAA
	if _, err := f.WriteAt(bpb[:], int64(partStart)); err != nil {
		t.Fatal(err)
	}

	fatBuf := make([]byte, fatSectors*bps)
	binary.LittleEndian.PutUint16(fatBuf[0:2], 0xFFF8)
	binary.LittleEndian.PutUint16(fatBuf[2:4], 0xFFFF)
	fat1Off := int64(partStart) + rsvd*bps
	_, _ = f.WriteAt(fatBuf, fat1Off)
	_, _ = f.WriteAt(fatBuf, fat1Off+fatSectors*bps)

	if err := bootfat.WriteFile(f, partStart, "cmdline.txt", []byte("console=tty1 root=PARTUUID=12345678-02 rootwait\n")); err != nil {
		t.Fatalf("seed cmdline.txt: %v", err)
	}
	if err := bootfat.WriteFile(f, partStart, "config.txt", []byte("arm_64bit=1\n")); err != nil {
		t.Fatalf("seed config.txt: %v", err)
	}
	return p, partStart
}

func TestApplyCustomisation_CloudInitAndSystemd(t *testing.T) {
	imgPath, bootOff := createTestBootDiskImage(t)
	f, err := os.OpenFile(imgPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	cfg := customize.Settings{
		Enabled:          true,
		Hostname:         "garten-pi",
		Username:         "harald",
		PasswordPlain:    "GeheimesPasswort123!",
		PasswordlessSudo: true,
		WifiConfigured:   true,
		WifiSSID:         "HofNetz_5G",
		WifiPassword:     "WlanKey987!",
		WifiCountry:      "AT",
		SSHEnabled:       true,
		SSHPasswordAuth:  true,
		Timezone:         "Europe/Vienna",
		KeyboardLayout:   "de",
		EnableI2C:        true,
	}

	// 1. Test Trixie cloudinit-rpi (VFAT LFN files: user-data, meta-data, network-config)
	fmtUsed, err := customize.ApplyToDiskOrImage(f, cfg, "cloudinit-rpi", nil)
	if err != nil {
		t.Fatalf("ApplyToDiskOrImage cloudinit-rpi failed: %v", err)
	}
	if fmtUsed != "cloudinit-rpi" {
		t.Fatalf("expected cloudinit-rpi, got %s", fmtUsed)
	}

	userDataBytes, err := bootfat.ReadFile(f, bootOff, "user-data")
	if err != nil {
		t.Fatalf("ReadFile user-data failed: %v", err)
	}
	userData := string(userDataBytes)
	if !strings.HasPrefix(userData, "#cloud-config\n") ||
		!strings.Contains(userData, `hostname: "garten-pi"`) ||
		!strings.Contains(userData, `name: "harald"`) ||
		!strings.Contains(userData, `passwd: "$5$`) ||
		!strings.Contains(userData, "systemctl, enable, --now, ssh") ||
		!strings.Contains(userData, "i2c: true") {
		t.Fatalf("unexpected cloud-init user-data:\n%s", userData)
	}

	netBytes, err := bootfat.ReadFile(f, bootOff, "network-config")
	if err != nil {
		t.Fatalf("ReadFile network-config failed: %v", err)
	}
	if !strings.Contains(string(netBytes), `"HofNetz_5G":`) || !strings.Contains(string(netBytes), `regulatory-domain: "AT"`) {
		t.Fatalf("unexpected network-config:\n%s", string(netBytes))
	}

	cmdStr, err := bootfat.ReadCmdline(f, bootOff)
	if err != nil || !strings.Contains(cmdStr, "ds=nocloud;i=") || !strings.Contains(cmdStr, "cfg80211.ieee80211_regdom=AT") {
		t.Fatalf("cmdline.txt missing nocloud / regdom params: %q", cmdStr)
	}

	// 2. Test Bookworm systemd firstrun.sh on fresh image
	imgPath2, bootOff2 := createTestBootDiskImage(t)
	f2, err := os.OpenFile(imgPath2, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()

	fmtUsed2, err := customize.ApplyToDiskOrImage(f2, cfg, "systemd", nil)
	if err != nil || fmtUsed2 != "systemd" {
		t.Fatalf("ApplyToDiskOrImage systemd failed: %v (%s)", err, fmtUsed2)
	}
	firstRun, err := bootfat.ReadFile(f2, bootOff2, "firstrun.sh")
	if err != nil || !strings.Contains(string(firstRun), "set_wlan") || !strings.Contains(string(firstRun), "enable_ssh") {
		t.Fatalf("unexpected firstrun.sh:\n%s", string(firstRun))
	}
	cmdStr2, _ := bootfat.ReadCmdline(f2, bootOff2)
	if !strings.Contains(cmdStr2, "systemd.run=/boot/firstrun.sh") {
		t.Fatalf("cmdline.txt missing systemd.run: %q", cmdStr2)
	}
	cfgTxt, _ := bootfat.ReadFile(f2, bootOff2, "config.txt")
	if !strings.Contains(string(cfgTxt), "dtparam=i2c_arm=on") {
		t.Fatalf("config.txt missing i2c dtparam: %q", string(cfgTxt))
	}
}
