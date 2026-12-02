package partition

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

const SectorSize = 512

const (
	SchemeMBR = "MBR"
	SchemeGPT = "GPT"
)

// Partition describes a single MBR or GPT partition inside a disk image.
type Partition struct {
	Index         int    `json:"index"` // 1-based partition index in table
	Number        int    `json:"number"`
	StartLBA      uint64 `json:"startLba"`
	EndLBA        uint64 `json:"endLba"`
	SectorCount   uint64 `json:"sectorCount"`
	StartByte     uint64 `json:"startByte"`
	SizeBytes     uint64 `json:"sizeBytes"`
	MBRType       uint8  `json:"mbrType,omitempty"`
	Bootable      bool   `json:"bootable"`
	IsLogical     bool   `json:"isLogical"`
	GPTTypeGUID   string `json:"gptTypeGuid,omitempty"`
	GPTUniqueGUID string `json:"gptUniqueGuid,omitempty"`
	PartUUID      string `json:"partUuid"`
	Name          string `json:"name,omitempty"`
	TypeLabel     string `json:"typeLabel"`
}

// Table represents a parsed MBR or GPT partition table.
type Table struct {
	Scheme         string      `json:"scheme"`
	DiskID         string      `json:"diskId"`
	ImageSizeBytes int64       `json:"imageSizeBytes"`
	Partitions     []Partition `json:"partitions"`
}

// ReadTable inspects a disk image or block device file and parses its MBR or GPT partition table.
func ReadTable(f *os.File) (*Table, error) {
	st, err := f.Stat()
	var imgSize int64
	if err == nil {
		imgSize = st.Size()
	}
	return ReadTableFromReaderAt(f, imgSize)
}

// ReadTableFromReaderAt parses MBR or GPT from any io.ReaderAt (such as *os.File or raw disk block adapter).
func ReadTableFromReaderAt(r io.ReaderAt, imgSize int64) (*Table, error) {
	var lba0 [SectorSize]byte
	if _, err := r.ReadAt(lba0[:], 0); err != nil {
		return nil, fmt.Errorf("konnte Sektor 0 nicht lesen: %w", err)
	}

	if lba0[510] != 0x55 || lba0[511] != 0xAA {
		return nil, errors.New("ungueltige MBR-Signatur (kein 0x55AA an Offset 510) – keine gueltige Disk-Image-Datei")
	}

	hasProtective := false
	for i := 0; i < 4; i++ {
		off := 446 + i*16
		if lba0[off+4] == 0xEE {
			hasProtective = true
			break
		}
	}

	if hasProtective {
		var lba1 [SectorSize]byte
		if _, err := r.ReadAt(lba1[:], SectorSize); err == nil && string(lba1[0:8]) == "EFI PART" {
			return readGPT(r, imgSize)
		}
	}

	return readMBR(r, lba0[:], imgSize)
}

// LastPartition returns the partition located furthest toward the end of the disk.
func (t *Table) LastPartition() (*Partition, error) {
	if len(t.Partitions) == 0 {
		return nil, errors.New("keine Partitionen im Image gefunden")
	}
	sorted := make([]Partition, len(t.Partitions))
	copy(sorted, t.Partitions)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].StartLBA < sorted[j].StartLBA
	})
	last := sorted[len(sorted)-1]
	return &last, nil
}

// ResizeLastPartition updates the partition table entry of the last partition in-place
// (preserving PARTUUID on both MBR and GPT) and truncates the underlying image file cleanly.
func ResizeLastPartition(f *os.File, newPartSizeBytes uint64) (int64, error) {
	tbl, err := ReadTable(f)
	if err != nil {
		return 0, err
	}
	last, err := tbl.LastPartition()
	if err != nil {
		return 0, err
	}
	if last.IsLogical {
		return 0, errors.New("logische EBR-Partitionen werden fuer das automatische Verkleinern aktuell nicht unterstuetzt")
	}

	newSectors := (newPartSizeBytes + SectorSize - 1) / SectorSize
	if newSectors == 0 {
		return 0, errors.New("neue Partitionsgroesse darf nicht 0 Sektoren sein")
	}

	// Safety check: ensure no overlap with preceding partitions
	for _, p := range tbl.Partitions {
		if p.Index != last.Index && p.EndLBA >= last.StartLBA {
			return 0, fmt.Errorf("unerwartete Partitionsueberlappung mit Partition %d", p.Number)
		}
	}

	var newImgSize int64
	switch tbl.Scheme {
	case SchemeMBR:
		newImgSize, err = resizeMBRPartition(f, last.Index, last.StartLBA, newSectors)
	case SchemeGPT:
		newImgSize, err = resizeGPTPartition(f, last.Index, last.StartLBA, newSectors)
	default:
		return 0, fmt.Errorf("unbekanntes Partitionsschema: %s", tbl.Scheme)
	}
	if err != nil {
		return 0, err
	}

	if err := f.Sync(); err != nil {
		return 0, fmt.Errorf("Sync vor Truncate fehlgeschlagen: %w", err)
	}
	if err := f.Truncate(newImgSize); err != nil {
		return 0, fmt.Errorf("Image-Datei konnte nicht auf %d Bytes gekuerzt werden: %w", newImgSize, err)
	}
	if err := f.Sync(); err != nil {
		return 0, fmt.Errorf("Sync nach Truncate fehlgeschlagen: %w", err)
	}
	return newImgSize, nil
}

func formatGUIDMixedEndian(b []byte) string {
	if len(b) < 16 {
		return ""
	}
	d1 := binary.LittleEndian.Uint32(b[0:4])
	d2 := binary.LittleEndian.Uint16(b[4:6])
	d3 := binary.LittleEndian.Uint16(b[6:8])
	return fmt.Sprintf("%08x-%04x-%04x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		d1, d2, d3, b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15])
}
