package partition

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
)

func readMBR(r io.ReaderAt, lba0 []byte, imgSize int64) (*Table, error) {
	diskSig := binary.LittleEndian.Uint32(lba0[0x1B8:0x1BC])
	diskID := fmt.Sprintf("%08x", diskSig)

	tbl := &Table{
		Scheme:         SchemeMBR,
		DiskID:         diskID,
		ImageSizeBytes: imgSize,
	}

	for i := 0; i < 4; i++ {
		off := 446 + i*16
		status := lba0[off]
		partType := lba0[off+4]
		startLBA := uint64(binary.LittleEndian.Uint32(lba0[off+8 : off+12]))
		sectors := uint64(binary.LittleEndian.Uint32(lba0[off+12 : off+16]))

		if partType == 0x00 || sectors == 0 {
			continue
		}

		// Extended container partition (0x05 / 0x0F / 0x85): parse EBR chain if present
		if partType == 0x05 || partType == 0x0F || partType == 0x85 {
			logicals := readExtendedPartitions(r, startLBA, diskSig)
			tbl.Partitions = append(tbl.Partitions, logicals...)
			continue
		}

		partNum := i + 1
		tbl.Partitions = append(tbl.Partitions, Partition{
			Index:       partNum,
			Number:      partNum,
			StartLBA:    startLBA,
			EndLBA:      startLBA + sectors - 1,
			SectorCount: sectors,
			StartByte:   startLBA * SectorSize,
			SizeBytes:   sectors * SectorSize,
			MBRType:     partType,
			Bootable:    status == 0x80,
			IsLogical:   false,
			PartUUID:    fmt.Sprintf("%08x-%02d", diskSig, partNum),
			TypeLabel:   mbrTypeLabel(partType),
		})
	}

	return tbl, nil
}

func readExtendedPartitions(r io.ReaderAt, extBaseLBA uint64, diskSig uint32) []Partition {
	var out []Partition
	curEBR := extBaseLBA
	logicalNum := 5

	for depth := 0; depth < 32; depth++ {
		var ebr [SectorSize]byte
		if _, err := r.ReadAt(ebr[:], int64(curEBR*SectorSize)); err != nil {
			break
		}
		if ebr[510] != 0x55 || ebr[511] != 0xAA {
			break
		}
		// Entry 0: logical partition relative to curEBR
		pType := ebr[446+4]
		relStart := uint64(binary.LittleEndian.Uint32(ebr[446+8 : 446+12]))
		sectors := uint64(binary.LittleEndian.Uint32(ebr[446+12 : 446+16]))
		if pType != 0 && sectors > 0 {
			absStart := curEBR + relStart
			out = append(out, Partition{
				Index:       logicalNum,
				Number:      logicalNum,
				StartLBA:    absStart,
				EndLBA:      absStart + sectors - 1,
				SectorCount: sectors,
				StartByte:   absStart * SectorSize,
				SizeBytes:   sectors * SectorSize,
				MBRType:     pType,
				Bootable:    ebr[446] == 0x80,
				IsLogical:   true,
				PartUUID:    fmt.Sprintf("%08x-%02d", diskSig, logicalNum),
				TypeLabel:   mbrTypeLabel(pType),
			})
			logicalNum++
		}
		// Entry 1: link to next EBR relative to extBaseLBA
		nextType := ebr[462+4]
		nextRel := uint64(binary.LittleEndian.Uint32(ebr[462+8 : 462+12]))
		if nextType == 0 || nextRel == 0 {
			break
		}
		curEBR = extBaseLBA + nextRel
	}
	return out
}

func resizeMBRPartition(f *os.File, partIndex int, expectedStartLBA, newSectors uint64) (int64, error) {
	if partIndex < 1 || partIndex > 4 {
		return 0, fmt.Errorf("ungueltiger primaerer MBR-Partitionsindex %d", partIndex)
	}
	if expectedStartLBA+newSectors > math.MaxUint32 {
		return 0, fmt.Errorf("MBR-Limit (2 TiB) ueberschritten: %d Sektoren", expectedStartLBA+newSectors)
	}

	var lba0 [SectorSize]byte
	if _, err := f.ReadAt(lba0[:], 0); err != nil {
		return 0, fmt.Errorf("konnte MBR nicht lesen: %w", err)
	}

	off := 446 + (partIndex-1)*16
	curStart := uint64(binary.LittleEndian.Uint32(lba0[off+8 : off+12]))
	if curStart != expectedStartLBA {
		return 0, fmt.Errorf("MBR Start-LBA Mismatch in Eintrag %d: erwartet %d, gefunden %d", partIndex, expectedStartLBA, curStart)
	}

	endLBA := expectedStartLBA + newSectors - 1
	endCHS := lbaToCHS(endLBA)
	copy(lba0[off+5:off+8], endCHS[:])
	binary.LittleEndian.PutUint32(lba0[off+12:off+16], uint32(newSectors))

	if _, err := f.WriteAt(lba0[:], 0); err != nil {
		return 0, fmt.Errorf("konnte aktualisierten MBR nicht schreiben: %w", err)
	}

	newTotalBytes := int64((expectedStartLBA + newSectors) * SectorSize)
	return newTotalBytes, nil
}

func lbaToCHS(lba uint64) [3]byte {
	const heads = 255
	const sectors = 63
	maxLBA := uint64(1024*heads*sectors - 1)
	if lba >= maxLBA {
		return [3]byte{0xFE, 0xFF, 0xFF}
	}
	s := (lba % sectors) + 1
	t := lba / sectors
	h := t % heads
	c := t / heads
	return [3]byte{
		byte(h),
		byte((s & 0x3F) | ((c >> 2) & 0xC0)),
		byte(c & 0xFF),
	}
}

func mbrTypeLabel(t uint8) string {
	switch t {
	case 0x01:
		return "FAT12"
	case 0x04, 0x06, 0x0E:
		return "FAT16"
	case 0x0B, 0x0C:
		return "FAT32"
	case 0x07:
		return "NTFS/exFAT"
	case 0x82:
		return "Linux Swap"
	case 0x83:
		return "Linux (ext4)"
	case 0xEA:
		return "Linux Boot"
	case 0xEF:
		return "EFI System"
	default:
		return fmt.Sprintf("MBR 0x%02X", t)
	}
}
