package shrink_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"piwinshrink/internal/bootfat"
	"piwinshrink/internal/cleanup"
	"piwinshrink/internal/compress"
	"piwinshrink/internal/image"
	"piwinshrink/internal/partition"
	"piwinshrink/internal/shrink"
	"piwinshrink/internal/tools"
)

// formatMinimalFAT16 writes a valid FAT16 boot partition with CMDLINE.TXT in the root directory.
func formatMinimalFAT16(f *os.File, partStartByte uint64, partSizeBytes uint64, cmdline string) error {
	const bps = 512
	const spc = 8 // 4 KiB clusters
	const rsvd = 4
	const numFATs = 2
	const rootEnts = 512
	totalSectors := uint32(partSizeBytes / bps)
	fatSectors := uint32(64)

	var bpb [512]byte
	copy(bpb[0:3], []byte{0xEB, 0x3C, 0x90})
	copy(bpb[3:11], []byte("MSDOS5.0"))
	binary.LittleEndian.PutUint16(bpb[11:13], bps)
	bpb[13] = spc
	binary.LittleEndian.PutUint16(bpb[14:16], rsvd)
	bpb[16] = numFATs
	binary.LittleEndian.PutUint16(bpb[17:19], rootEnts)
	if totalSectors < 65536 {
		binary.LittleEndian.PutUint16(bpb[19:21], uint16(totalSectors))
	} else {
		binary.LittleEndian.PutUint32(bpb[32:36], totalSectors)
	}
	bpb[21] = 0xF8
	binary.LittleEndian.PutUint16(bpb[22:24], uint16(fatSectors))
	binary.LittleEndian.PutUint16(bpb[24:26], 63)
	binary.LittleEndian.PutUint16(bpb[26:28], 255)
	copy(bpb[43:54], []byte("BOOTFS     "))
	copy(bpb[54:62], []byte("FAT16   "))
	bpb[510] = 0x55
	bpb[511] = 0xAA

	if _, err := f.WriteAt(bpb[:], int64(partStartByte)); err != nil {
		return err
	}

	// Write FAT1 & FAT2: cluster 0 = FFF8, cluster 1 = FFFF, cluster 2 (CMDLINE.TXT) = FFFF (EOF)
	fatBuf := make([]byte, int(fatSectors*bps))
	binary.LittleEndian.PutUint16(fatBuf[0:2], 0xFFF8)
	binary.LittleEndian.PutUint16(fatBuf[2:4], 0xFFFF)
	binary.LittleEndian.PutUint16(fatBuf[4:6], 0xFFFF)

	fat1Off := int64(partStartByte) + int64(rsvd*bps)
	fat2Off := fat1Off + int64(fatSectors*bps)
	if _, err := f.WriteAt(fatBuf, fat1Off); err != nil {
		return err
	}
	if _, err := f.WriteAt(fatBuf, fat2Off); err != nil {
		return err
	}

	// Root directory entry 0: CMDLINE.TXT at cluster 2
	rootDirOff := fat2Off + int64(fatSectors*bps)
	var dirEnt [32]byte
	copy(dirEnt[0:11], []byte("CMDLINE TXT"))
	dirEnt[11] = 0x20 // Archive
	binary.LittleEndian.PutUint16(dirEnt[26:28], 2)
	binary.LittleEndian.PutUint32(dirEnt[28:32], uint32(len(cmdline)))
	if _, err := f.WriteAt(dirEnt[:], rootDirOff); err != nil {
		return err
	}

	dataStartOff := rootDirOff + int64((rootEnts*32/bps)*bps)
	clusBuf := make([]byte, bps*spc)
	copy(clusBuf, []byte(cmdline))
	if _, err := f.WriteAt(clusBuf, dataStartOff); err != nil {
		return err
	}
	return f.Sync()
}

func buildMBRHeader(f *os.File, diskSig uint32, p1Start, p1Sectors uint32, p2Start, p2Sectors uint32) error {
	var mbr [512]byte
	binary.LittleEndian.PutUint32(mbr[0x1B8:0x1BC], diskSig)

	// Partition 1: FAT16 LBA (0x0E)
	mbr[446] = 0x80
	mbr[446+4] = 0x0E
	binary.LittleEndian.PutUint32(mbr[446+8:446+12], p1Start)
	binary.LittleEndian.PutUint32(mbr[446+12:446+16], p1Sectors)

	// Partition 2: Linux ext4 (0x83)
	mbr[462] = 0x00
	mbr[462+4] = 0x83
	binary.LittleEndian.PutUint32(mbr[462+8:462+12], p2Start)
	binary.LittleEndian.PutUint32(mbr[462+12:462+16], p2Sectors)

	mbr[510] = 0x55
	mbr[511] = 0xAA
	_, err := f.WriteAt(mbr[:], 0)
	return err
}

func buildGPTImageHeaders(f *os.File, totalSectors uint64, p1Start, p1End uint64, p2Start, p2End uint64, p2UniqueGUID [16]byte) error {
	// 1. Protective MBR
	var mbr [512]byte
	mbr[446+4] = 0xEE
	binary.LittleEndian.PutUint32(mbr[446+8:446+12], 1)
	binary.LittleEndian.PutUint32(mbr[446+12:446+16], uint32(totalSectors-1))
	mbr[510] = 0x55
	mbr[511] = 0xAA
	if _, err := f.WriteAt(mbr[:], 0); err != nil {
		return err
	}

	const numEntries = 128
	const entrySize = 128
	const entrySectors = (numEntries * entrySize) / 512 // 32
	entries := make([]byte, numEntries*entrySize)

	// Entry 0: Basic Data GUID
	basicGUID := [16]byte{0xA2, 0xA0, 0xD0, 0xEB, 0xE5, 0xB9, 0x33, 0x44, 0x87, 0xC0, 0x68, 0xB6, 0xB7, 0x26, 0x99, 0xC7}
	p1Unique := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	copy(entries[0:16], basicGUID[:])
	copy(entries[16:32], p1Unique[:])
	binary.LittleEndian.PutUint64(entries[32:40], p1Start)
	binary.LittleEndian.PutUint64(entries[40:48], p1End)

	// Entry 1: Linux Filesystem GUID (0FC63DAF-8483-4772-8E79-3D69D8477DE4)
	linuxGUID := [16]byte{0xAF, 0x3D, 0xC6, 0x0F, 0x83, 0x84, 0x72, 0x47, 0x8E, 0x79, 0x3D, 0x69, 0xD8, 0x47, 0x7D, 0xE4}
	copy(entries[128:144], linuxGUID[:])
	copy(entries[144:160], p2UniqueGUID[:])
	binary.LittleEndian.PutUint64(entries[160:168], p2Start)
	binary.LittleEndian.PutUint64(entries[168:176], p2End)

	entriesCRC := crc32.ChecksumIEEE(entries)
	altLBA := totalSectors - 1
	backupEntriesLBA := altLBA - entrySectors

	makeHdr := func(myLBA, otherLBA, entLBA uint64) [512]byte {
		var h [512]byte
		copy(h[0:8], []byte("EFI PART"))
		binary.LittleEndian.PutUint32(h[8:12], 0x00010000)
		binary.LittleEndian.PutUint32(h[12:16], 92)
		binary.LittleEndian.PutUint64(h[24:32], myLBA)
		binary.LittleEndian.PutUint64(h[32:40], otherLBA)
		binary.LittleEndian.PutUint64(h[40:48], 34)
		binary.LittleEndian.PutUint64(h[48:56], backupEntriesLBA-1)
		copy(h[56:72], []byte("DISK-GUID-TEST16"))
		binary.LittleEndian.PutUint64(h[72:80], entLBA)
		binary.LittleEndian.PutUint32(h[80:84], numEntries)
		binary.LittleEndian.PutUint32(h[84:88], entrySize)
		binary.LittleEndian.PutUint32(h[88:92], entriesCRC)
		crc := crc32.ChecksumIEEE(h[:92])
		binary.LittleEndian.PutUint32(h[16:20], crc)
		return h
	}

	primHdr := makeHdr(1, altLBA, 2)
	backHdr := makeHdr(altLBA, 1, backupEntriesLBA)

	if _, err := f.WriteAt(primHdr[:], 512); err != nil {
		return err
	}
	if _, err := f.WriteAt(entries, 2*512); err != nil {
		return err
	}
	if _, err := f.WriteAt(entries, int64(backupEntriesLBA*512)); err != nil {
		return err
	}
	_, err := f.WriteAt(backHdr[:], int64(altLBA*512))
	return err
}

func populateTestExt4(t *testing.T, ctx context.Context, imgPath string, partStartByte uint64, partSizeBytes uint64, withInitResize bool) [32]byte {
	t.Helper()
	mgr := tools.Default()
	cygImg, err := tools.ToCygwinPath(imgPath)
	if err != nil {
		t.Fatalf("ToCygwinPath: %v", err)
	}
	spec, err := tools.DeviceSpec(imgPath, partStartByte)
	if err != nil {
		t.Fatalf("DeviceSpec: %v", err)
	}

	blocks4k := partSizeBytes / 4096
	// Format with modern Bookworm/Trixie ext4 features (metadata_csum_seed, orphan_file, 64bit)!
	// Note: mke2fs uses `-E offset=<bytes>` rather than `?offset=<bytes>`.
	res, err := mgr.Run(ctx, "mke2fs.exe", []string{
		"-t", "ext4",
		"-b", "4096",
		"-L", "rootfs",
		"-E", fmt.Sprintf("offset=%d", partStartByte),
		"-O", "64bit,metadata_csum,metadata_csum_seed,orphan_file",
		"-F",
		cygImg,
		fmt.Sprintf("%d", blocks4k),
	}, nil, nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("mke2fs 1.47.2 failed (code %d): %v\n%s", res.ExitCode, err, res.Output)
	}

	payload := make([]byte, 2*1024*1024)
	_, _ = rand.Read(payload)
	payloadHash := sha256.Sum256(payload)

	tmpPayload := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(tmpPayload, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	cygPayload, _ := tools.ToCygwinPath(tmpPayload)

	tmpJunk := filepath.Join(t.TempDir(), "junk.bin")
	_ = os.WriteFile(tmpJunk, bytes.Repeat([]byte("LOGDATA"), 8192), 0o644)
	cygJunk, _ := tools.ToCygwinPath(tmpJunk)

	var dbg bytes.Buffer
	for _, dir := range []string{
		"/etc", "/usr", "/usr/lib", "/usr/lib/raspi-config",
		"/var", "/var/log", "/var/cache", "/var/cache/apt", "/var/cache/apt/archives",
		"/tmp", "/root", "/home", "/home/pi",
	} {
		fmt.Fprintf(&dbg, "mkdir %s\n", dir)
	}
	fmt.Fprintf(&dbg, "write \"%s\" /etc/payload.bin\n", cygPayload)
	fmt.Fprintf(&dbg, "write \"%s\" /var/log/syslog.1.gz\n", cygJunk)
	fmt.Fprintf(&dbg, "write \"%s\" /var/cache/apt/archives/curl_1.0_arm64.deb\n", cygJunk)
	fmt.Fprintf(&dbg, "write \"%s\" /tmp/tempjunk.dat\n", cygJunk)
	fmt.Fprintf(&dbg, "write \"%s\" /root/.bash_history\n", cygJunk)
	fmt.Fprintf(&dbg, "write \"%s\" /home/pi/.bash_history\n", cygJunk)
	if withInitResize {
		fmt.Fprintf(&dbg, "write \"%s\" /usr/lib/raspi-config/init_resize.sh\n", cygJunk)
	}

	dRes, err := mgr.Run(ctx, "debugfs.exe", []string{"-w", spec}, &dbg, nil)
	if err != nil || dRes.ExitCode != 0 {
		t.Fatalf("debugfs populate failed: %v\n%s", err, dRes.Output)
	}

	return payloadHash
}

func TestShrinkMBRImage_CmdlineAutoExpandAndZstd(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	srcImg := filepath.Join(tmpDir, "raspios-bookworm-mbr.img")
	outImg := filepath.Join(tmpDir, "raspios-shrunk.img")

	const p1StartLBA = 2048             // 1 MiB
	const p1Sectors = 65536             // 32 MiB FAT16
	const p2StartLBA = 67584            // 33 MiB
	const p2Sectors = 524288            // 256 MiB ext4
	const totalBytes = (p2StartLBA + p2Sectors) * 512 // 289 MiB

	f, err := os.Create(srcImg)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(totalBytes); err != nil {
		t.Fatal(err)
	}
	if err := buildMBRHeader(f, 0xdeadbeef, p1StartLBA, p1Sectors, p2StartLBA, p2Sectors); err != nil {
		t.Fatal(err)
	}
	origCmdline := "console=serial0,115200 console=tty1 root=PARTUUID=deadbeef-02 rootfstype=ext4 fsck.repair=yes rootwait\n"
	if err := formatMinimalFAT16(f, p1StartLBA*512, p1Sectors*512, origCmdline); err != nil {
		t.Fatal(err)
	}
	f.Close()

	expectedHash := populateTestExt4(t, ctx, srcImg, p2StartLBA*512, p2Sectors*512, true)

	// Verify Inspector reads Bookworm/Trixie ext4 features properly
	insp, err := image.Inspect(srcImg)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if !insp.Shrinkable || !insp.RootExt4.HasMetadataCsumSeed || !insp.RootExt4.HasOrphanFile {
		t.Fatalf("Expected Bookworm/Trixie ext4 features detected, got: %+v", insp.RootExt4)
	}

	res, err := shrink.Run(ctx, shrink.Config{
		InputPath:         srcImg,
		OutputPath:        outImg,
		InPlace:           false,
		SkipAutoExpand:    false,
		CleanLogsAndCache: true,
		AnonymizeImage:    true,
		ZeroFreeSpace:     true,
		Compression:       compress.FormatZstd,
		ParallelCompress:  true,
		KeepUncompressed:  true,
	}, shrink.Callbacks{})
	if err != nil {
		t.Fatalf("shrink.Run failed: %v", err)
	}

	t.Logf("MBR Shrink Result: %d MiB -> %d MiB raw -> %d MiB .zst (%.1f%% saved)",
		res.OriginalSizeBytes/(1024*1024), res.ShrunkImgBytes/(1024*1024), res.FinalOutputBytes/(1024*1024), res.SavedPercent)

	// Must be > p2StartByte (33 MiB) AND way smaller than original 289 MiB!
	if res.ShrunkImgBytes <= p2StartLBA*512 || res.ShrunkImgBytes >= 140*1024*1024 {
		t.Fatalf("unexpected shrunk size: %d bytes", res.ShrunkImgBytes)
	}
	if res.PartUUID != "deadbeef-02" {
		t.Fatalf("PARTUUID changed! got %s, want deadbeef-02", res.PartUUID)
	}
	if res.AutoExpandMode != "cmdline.txt (init_resize.sh)" {
		t.Fatalf("expected cmdline.txt autoexpand, got %s", res.AutoExpandMode)
	}
	if res.CleanedFilesCount < 5 {
		t.Fatalf("expected >=5 cleaned files, got %d", res.CleanedFilesCount)
	}

	// Check cmdline.txt contains init_resize.sh
	fShrunk, err := os.Open(outImg)
	if err != nil {
		t.Fatal(err)
	}
	updatedCmd, err := bootfat.ReadCmdline(fShrunk, p1StartLBA*512)
	fShrunk.Close()
	if err != nil || !strings.Contains(updatedCmd, "init=/usr/lib/raspi-config/init_resize.sh") {
		t.Fatalf("cmdline.txt missing init_resize.sh: %q (err=%v)", updatedCmd, err)
	}

	// Verify e2fsck -fn on shrunk image passes with 0 errors
	mgr := tools.Default()
	shrunkSpec, _ := tools.DeviceSpec(outImg, p2StartLBA*512)
	fsckRes, err := mgr.Run(ctx, "e2fsck.exe", []string{"-fn", shrunkSpec}, nil, nil)
	if err != nil || fsckRes.ExitCode != 0 {
		t.Fatalf("post-shrink e2fsck -fn failed (code %d): %s", fsckRes.ExitCode, fsckRes.Output)
	}

	// Verify payload SHA-256 & deleted logs
	ed := &cleanup.Ext4Editor{Mgr: mgr, ImagePath: outImg, PartStartByte: p2StartLBA * 512}
	gotPayload, err := ed.ReadFile(ctx, "/etc/payload.bin")
	if err != nil {
		t.Fatalf("ReadFile /etc/payload.bin failed: %v", err)
	}
	if sha256.Sum256(gotPayload) != expectedHash {
		t.Fatal("payload SHA-256 mismatch after shrinking!")
	}
	if ed.FileExists(ctx, "/var/log/syslog.1.gz") || ed.FileExists(ctx, "/root/.bash_history") {
		t.Fatal("expected log/history files to be cleaned up by -p / --anonymize")
	}

	// Decompress .zst and verify byte-for-byte match with shrunk .img
	unpacked := filepath.Join(tmpDir, "unpacked.img")
	if err := compress.DecompressFile(ctx, res.FinalOutputPath, unpacked, "zstd", mgr, nil); err != nil {
		t.Fatalf("DecompressFile zstd failed: %v", err)
	}
	rawA, _ := os.ReadFile(outImg)
	rawB, _ := os.ReadFile(unpacked)
	if !bytes.Equal(rawA, rawB) {
		t.Fatal("decompressed .img.zst does not match shrunk .img byte-for-byte")
	}
}

func TestShrinkGPTImage_RcLocalAutoExpandAndXZ(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	srcImg := filepath.Join(tmpDir, "ubuntu-pi-gpt.img")
	outImg := filepath.Join(tmpDir, "ubuntu-pi-gpt-shrunk.img")

	const p1StartLBA = 2048
	const p1EndLBA = 34815 // 16 MiB
	const p2StartLBA = 34816
	const p2Sectors = 393216 // 192 MiB
	const p2EndLBA = p2StartLBA + p2Sectors - 1
	const totalSectors = p2EndLBA + 64

	// Mixed-endian bytes for GUID 11223344-5566-7788-99aa-bbccddeeff00
	p2GUID := [16]byte{0x44, 0x33, 0x22, 0x11, 0x66, 0x55, 0x88, 0x77, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x00}

	f, err := os.Create(srcImg)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(totalSectors * 512)); err != nil {
		t.Fatal(err)
	}
	if err := buildGPTImageHeaders(f, totalSectors, p1StartLBA, p1EndLBA, p2StartLBA, p2EndLBA, p2GUID); err != nil {
		t.Fatal(err)
	}
	f.Close()

	// Populate WITHOUT init_resize.sh so fallback /etc/rc.local injection is tested
	expectedHash := populateTestExt4(t, ctx, srcImg, p2StartLBA*512, p2Sectors*512, false)

	res, err := shrink.Run(ctx, shrink.Config{
		InputPath:         srcImg,
		OutputPath:        outImg,
		InPlace:           false,
		SkipAutoExpand:    false,
		CleanLogsAndCache: true,
		ZeroFreeSpace:     true,
		Compression:       compress.FormatXZ,
		ParallelCompress:  true,
		KeepUncompressed:  true,
	}, shrink.Callbacks{})
	if err != nil {
		t.Fatalf("GPT shrink.Run failed: %v", err)
	}

	if res.PartitionScheme != partition.SchemeGPT {
		t.Fatalf("expected GPT scheme, got %s", res.PartitionScheme)
	}
	if res.PartUUID != "11223344-5566-7788-99aa-bbccddeeff00" {
		t.Fatalf("GPT PARTUUID changed! got %s", res.PartUUID)
	}
	if res.AutoExpandMode != "rc.local" {
		t.Fatalf("expected rc.local autoexpand fallback, got %s", res.AutoExpandMode)
	}

	// Verify backup GPT header exists at the exact last sector of shrunk image
	fOut, err := os.Open(outImg)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := fOut.Stat()
	var lastSec [512]byte
	_, err = fOut.ReadAt(lastSec[:], st.Size()-512)
	fOut.Close()
	if err != nil || string(lastSec[0:8]) != "EFI PART" {
		t.Fatalf("backup GPT header missing at end of shrunk image!")
	}

	// Verify /etc/rc.local and payload inside shrunk GPT ext4
	mgr := tools.Default()
	ed := &cleanup.Ext4Editor{Mgr: mgr, ImagePath: outImg, PartStartByte: p2StartLBA * 512}
	rcBytes, err := ed.ReadFile(ctx, "/etc/rc.local")
	if err != nil || !strings.Contains(string(rcBytes), "## PiShrink") {
		t.Fatalf("missing /etc/rc.local autoexpand script: %v", err)
	}
	gotPayload, err := ed.ReadFile(ctx, "/etc/payload.bin")
	if err != nil || sha256.Sum256(gotPayload) != expectedHash {
		t.Fatal("GPT payload hash mismatch")
	}

	// Decompress .xz and verify byte-for-byte match
	unpacked := filepath.Join(tmpDir, "unpacked-gpt.img")
	if err := compress.DecompressFile(ctx, res.FinalOutputPath, unpacked, "xz", mgr, nil); err != nil {
		t.Fatalf("DecompressFile xz failed: %v", err)
	}
	rawA, _ := os.ReadFile(outImg)
	rawB, _ := os.ReadFile(unpacked)
	if !bytes.Equal(rawA, rawB) {
		t.Fatal("decompressed .img.xz does not match shrunk GPT .img")
	}
}

// TestShrinkDirtyJournalRecoveryAtOffset specifically reproduces the real-world SD card case where
// the ext4 root partition at offset > 0 has EXT3_FEATURE_INCOMPAT_RECOVER set ("recovering journal"),
// verifying that our patched e2fsck 1.47.2 re-opens with ?offset= instead of failing with Bad magic number.
func TestShrinkDirtyJournalRecoveryAtOffset(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	srcImg := filepath.Join(tmpDir, "dirty-journal-sd.img")
	outImg := filepath.Join(tmpDir, "dirty-journal-shrunk.img")

	const p1StartLBA = 2048
	const p1Sectors = 32768 // 16 MiB
	const p2StartLBA = 34816
	const p2Sectors = 262144 // 128 MiB
	const totalBytes = (p2StartLBA + p2Sectors) * 512

	f, err := os.Create(srcImg)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Truncate(totalBytes)
	_ = buildMBRHeader(f, 0xabcdef01, p1StartLBA, p1Sectors, p2StartLBA, p2Sectors)
	_ = formatMinimalFAT16(f, p1StartLBA*512, p1Sectors*512, "console=tty1 root=PARTUUID=abcdef01-02 rootwait\n")
	f.Close()

	_ = populateTestExt4(t, ctx, srcImg, p2StartLBA*512, p2Sectors*512, true)

	// Mark ext4 journal as needing recovery (EXT3_FEATURE_INCOMPAT_RECOVER) via debugfs!
	mgr := tools.Default()
	spec, _ := tools.DeviceSpec(srcImg, p2StartLBA*512)
	dRes, err := mgr.Run(ctx, "debugfs.exe", []string{"-w", "-R", "feature needs_recovery", spec}, nil, nil)
	if err != nil || dRes.ExitCode != 0 {
		t.Fatalf("failed to set needs_recovery feature: %v (%s)", err, dRes.Output)
	}

	res, err := shrink.Run(ctx, shrink.Config{
		InputPath:      srcImg,
		OutputPath:     outImg,
		SkipAutoExpand: false,
		ZeroFreeSpace:  true,
	}, shrink.Callbacks{})
	if err != nil {
		t.Fatalf("Shrink with dirty journal at offset failed (journal.c re-open bug!): %v", err)
	}
	t.Logf("Dirty-journal SD image shrunk cleanly: %d MiB -> %d MiB",
		res.OriginalSizeBytes/(1024*1024), res.ShrunkImgBytes/(1024*1024))

	// Also verify Pure-Go ZeroFreeSpaceExt4 fallback preserves 100% ext4 integrity!
	if _, err := shrink.ZeroFreeSpaceExt4(ctx, outImg, p2StartLBA*512); err != nil {
		t.Fatalf("ZeroFreeSpaceExt4 failed: %v", err)
	}
	outSpec, _ := tools.DeviceSpec(outImg, p2StartLBA*512)
	chk, err := mgr.Run(ctx, "e2fsck", []string{"-fn", outSpec}, nil, nil)
	if err != nil || chk.ExitCode != 0 {
		t.Fatalf("e2fsck after Pure-Go ZeroFreeSpaceExt4 failed: %v (%s)", err, chk.Output)
	}
}
