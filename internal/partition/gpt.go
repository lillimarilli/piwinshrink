package partition

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"strings"
	"unicode/utf16"
)

func readGPT(r io.ReaderAt, imgSize int64) (*Table, error) {
	var hdr [SectorSize]byte
	if _, err := r.ReadAt(hdr[:], SectorSize); err != nil {
		return nil, fmt.Errorf("konnte GPT-Header (LBA 1) nicht lesen: %w", err)
	}
	if string(hdr[0:8]) != "EFI PART" {
		return nil, errors.New("ungueltige GPT-Signatur in LBA 1")
	}

	headerSize := binary.LittleEndian.Uint32(hdr[12:16])
	if headerSize < 92 || headerSize > SectorSize {
		return nil, fmt.Errorf("ungueltige GPT-Headergroesse: %d", headerSize)
	}

	diskGUID := formatGUIDMixedEndian(hdr[56:72])
	entryLBA := binary.LittleEndian.Uint64(hdr[72:80])
	numEntries := binary.LittleEndian.Uint32(hdr[80:84])
	entrySize := binary.LittleEndian.Uint32(hdr[84:88])

	if entrySize < 128 || numEntries == 0 || numEntries > 1024 {
		return nil, fmt.Errorf("ungueltige GPT-Partitionsparameter (Entries=%d, Size=%d)", numEntries, entrySize)
	}

	totalEntryBytes := int(numEntries * entrySize)
	entriesBuf := make([]byte, totalEntryBytes)
	if _, err := r.ReadAt(entriesBuf, int64(entryLBA*SectorSize)); err != nil {
		return nil, fmt.Errorf("konnte GPT-Partitionstabelle nicht lesen: %w", err)
	}

	tbl := &Table{
		Scheme:         SchemeGPT,
		DiskID:         diskGUID,
		ImageSizeBytes: imgSize,
	}

	zeroGUID := make([]byte, 16)
	for i := uint32(0); i < numEntries; i++ {
		off := int(i * entrySize)
		entry := entriesBuf[off : off+int(entrySize)]
		typeGUIDBytes := entry[0:16]
		if bytes.Equal(typeGUIDBytes, zeroGUID) {
			continue
		}

		uniqueGUIDBytes := entry[16:32]
		startLBA := binary.LittleEndian.Uint64(entry[32:40])
		endLBA := binary.LittleEndian.Uint64(entry[40:48])
		if endLBA < startLBA {
			continue
		}
		sectors := endLBA - startLBA + 1
		typeGUID := formatGUIDMixedEndian(typeGUIDBytes)
		uniqueGUID := formatGUIDMixedEndian(uniqueGUIDBytes)
		name := decodeUTF16LE(entry[56:128])

		tbl.Partitions = append(tbl.Partitions, Partition{
			Index:         int(i + 1),
			Number:        int(i + 1),
			StartLBA:      startLBA,
			EndLBA:        endLBA,
			SectorCount:   sectors,
			StartByte:     startLBA * SectorSize,
			SizeBytes:     sectors * SectorSize,
			GPTTypeGUID:   typeGUID,
			GPTUniqueGUID: uniqueGUID,
			PartUUID:      uniqueGUID,
			Name:          name,
			TypeLabel:     gptTypeLabel(typeGUID),
		})
	}

	return tbl, nil
}

func resizeGPTPartition(f *os.File, partIndex int, expectedStartLBA, newSectors uint64) (int64, error) {
	var hdr [SectorSize]byte
	if _, err := f.ReadAt(hdr[:], SectorSize); err != nil {
		return 0, fmt.Errorf("konnte GPT-Header nicht lesen: %w", err)
	}
	if string(hdr[0:8]) != "EFI PART" {
		return 0, errors.New("ungueltige GPT-Signatur")
	}

	headerSize := binary.LittleEndian.Uint32(hdr[12:16])
	entryLBA := binary.LittleEndian.Uint64(hdr[72:80])
	numEntries := binary.LittleEndian.Uint32(hdr[80:84])
	entrySize := binary.LittleEndian.Uint32(hdr[84:88])

	if partIndex < 1 || uint32(partIndex) > numEntries {
		return 0, fmt.Errorf("ungueltiger GPT-Partitionsindex %d", partIndex)
	}

	totalEntryBytes := int(numEntries * entrySize)
	entrySectors := uint64((totalEntryBytes + SectorSize - 1) / SectorSize)
	entriesBuf := make([]byte, int(entrySectors*SectorSize))
	if _, err := f.ReadAt(entriesBuf[:totalEntryBytes], int64(entryLBA*SectorSize)); err != nil {
		return 0, fmt.Errorf("konnte GPT-Eintraege nicht lesen: %w", err)
	}

	off := (partIndex - 1) * int(entrySize)
	curStart := binary.LittleEndian.Uint64(entriesBuf[off+32 : off+40])
	if curStart != expectedStartLBA {
		return 0, fmt.Errorf("GPT Start-LBA Mismatch: erwartet %d, gefunden %d", expectedStartLBA, curStart)
	}

	newEndLBA := expectedStartLBA + newSectors - 1
	binary.LittleEndian.PutUint64(entriesBuf[off+40:off+48], newEndLBA)

	entriesCRC := crc32.ChecksumIEEE(entriesBuf[:totalEntryBytes])

	backupEntriesLBA := newEndLBA + 1
	newAlternateLBA := backupEntriesLBA + entrySectors
	newLastUsableLBA := newEndLBA
	newTotalSectors := newAlternateLBA + 1

	// 1. Update Primary GPT Header (LBA 1)
	var primaryHdr [SectorSize]byte
	copy(primaryHdr[:], hdr[:])
	binary.LittleEndian.PutUint64(primaryHdr[24:32], 1)               // MyLBA = 1
	binary.LittleEndian.PutUint64(primaryHdr[32:40], newAlternateLBA) // AlternateLBA
	binary.LittleEndian.PutUint64(primaryHdr[48:56], newLastUsableLBA)
	binary.LittleEndian.PutUint32(primaryHdr[88:92], entriesCRC)
	binary.LittleEndian.PutUint32(primaryHdr[16:20], 0)
	primaryCRC := crc32.ChecksumIEEE(primaryHdr[:headerSize])
	binary.LittleEndian.PutUint32(primaryHdr[16:20], primaryCRC)

	// 2. Build Backup GPT Header (at newAlternateLBA)
	var backupHdr [SectorSize]byte
	copy(backupHdr[:], primaryHdr[:])
	binary.LittleEndian.PutUint64(backupHdr[24:32], newAlternateLBA)  // MyLBA
	binary.LittleEndian.PutUint64(backupHdr[32:40], 1)                // AlternateLBA = 1
	binary.LittleEndian.PutUint64(backupHdr[72:80], backupEntriesLBA) // PartitionEntryLBA
	binary.LittleEndian.PutUint32(backupHdr[16:20], 0)
	backupCRC := crc32.ChecksumIEEE(backupHdr[:headerSize])
	binary.LittleEndian.PutUint32(backupHdr[16:20], backupCRC)

	// 3. Update Protective MBR at LBA 0
	var lba0 [SectorSize]byte
	if _, err := f.ReadAt(lba0[:], 0); err != nil {
		return 0, fmt.Errorf("konnte Protective MBR nicht lesen: %w", err)
	}
	for i := 0; i < 4; i++ {
		mOff := 446 + i*16
		if lba0[mOff+4] == 0xEE {
			protSectors := newTotalSectors - 1
			if protSectors > math.MaxUint32 {
				protSectors = math.MaxUint32
			}
			endCHS := lbaToCHS(protSectors)
			copy(lba0[mOff+5:mOff+8], endCHS[:])
			binary.LittleEndian.PutUint32(lba0[mOff+12:mOff+16], uint32(protSectors))
			break
		}
	}

	if _, err := f.WriteAt(lba0[:], 0); err != nil {
		return 0, fmt.Errorf("konnte Protective MBR nicht schreiben: %w", err)
	}
	if _, err := f.WriteAt(primaryHdr[:], SectorSize); err != nil {
		return 0, fmt.Errorf("konnte Primary GPT Header nicht schreiben: %w", err)
	}
	if _, err := f.WriteAt(entriesBuf[:totalEntryBytes], int64(entryLBA*SectorSize)); err != nil {
		return 0, fmt.Errorf("konnte Primary GPT Entries nicht schreiben: %w", err)
	}
	if _, err := f.WriteAt(entriesBuf[:totalEntryBytes], int64(backupEntriesLBA*SectorSize)); err != nil {
		return 0, fmt.Errorf("konnte Backup GPT Entries nicht schreiben: %w", err)
	}
	if _, err := f.WriteAt(backupHdr[:], int64(newAlternateLBA*SectorSize)); err != nil {
		return 0, fmt.Errorf("konnte Backup GPT Header nicht schreiben: %w", err)
	}

	return int64(newTotalSectors * SectorSize), nil
}

func decodeUTF16LE(b []byte) string {
	u16 := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		v := binary.LittleEndian.Uint16(b[i : i+2])
		if v == 0 {
			break
		}
		u16 = append(u16, v)
	}
	return strings.TrimSpace(string(utf16.Decode(u16)))
}

func gptTypeLabel(guid string) string {
	switch strings.ToLower(guid) {
	case "c12a7328-f81f-11d2-ba4b-00a0c93ec93b":
		return "EFI System"
	case "ebd0a0a2-b9e5-4433-87c0-68b6b72699c7":
		return "Basic Data (FAT)"
	case "0fc63daf-8483-4772-8e79-3d69d8477de4":
		return "Linux Filesystem (ext4)"
	case "b921b045-1df0-41c3-af44-4c6f280d3fae":
		return "Linux Root (ARM64)"
	case "0657fd6d-a4ab-43c4-84e5-0933c84b4f4f":
		return "Linux Swap"
	default:
		return "GPT Partition"
	}
}
