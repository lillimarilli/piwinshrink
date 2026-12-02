package image

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"piwinshrink/internal/partition"
)

const ext4Magic = 0xEF53

// Ext4Info holds superblock metadata read directly from an ext2/ext3/ext4 partition.
type Ext4Info struct {
	VolumeName          string   `json:"volumeName"`
	UUID                string   `json:"uuid"`
	LastMountedOn       string   `json:"lastMountedOn"`
	BlockSize           uint64   `json:"blockSize"`
	BlocksCount         uint64   `json:"blocksCount"`
	FreeBlocksCount     uint64   `json:"freeBlocksCount"`
	UsedBlocksCount     uint64   `json:"usedBlocksCount"`
	TotalBytes          uint64   `json:"totalBytes"`
	UsedBytes           uint64   `json:"usedBytes"`
	FreeBytes           uint64   `json:"freeBytes"`
	Has64Bit            bool     `json:"has64Bit"`
	HasMetadataCsumSeed bool     `json:"hasMetadataCsumSeed"`
	HasOrphanFile       bool     `json:"hasOrphanFile"`
	Features            []string `json:"features"`
}

// InspectionResult summarizes an entire Raspberry Pi / Linux disk image for GUI and CLI preview.
type InspectionResult struct {
	FilePath                  string              `json:"filePath"`
	FileName                  string              `json:"fileName"`
	IsCompressedInput         bool                `json:"isCompressedInput"`
	CompressionFormat         string              `json:"compressionFormat,omitempty"`
	FileSizeBytes             int64               `json:"fileSizeBytes"`
	Table                     *partition.Table    `json:"table,omitempty"`
	BootPartition             *partition.Partition `json:"bootPartition,omitempty"`
	RootPartition             *partition.Partition `json:"rootPartition,omitempty"`
	RootExt4                  *Ext4Info           `json:"rootExt4,omitempty"`
	EstimatedShrunkBytes      int64               `json:"estimatedShrunkBytes"`
	EstimatedSavedBytes       int64               `json:"estimatedSavedBytes"`
	EstimatedSavedPercent     float64             `json:"estimatedSavedPercent"`
	Shrinkable                bool                `json:"shrinkable"`
	ReasonIfNotShrinkable     string              `json:"reasonIfNotShrinkable,omitempty"`
}

// DetectCompression checks whether a file path or magic header is .gz, .xz, or .zst.
func DetectCompression(path string) (bool, string) {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".gz"):
		return true, "gzip"
	case strings.HasSuffix(lower, ".xz"):
		return true, "xz"
	case strings.HasSuffix(lower, ".zst") || strings.HasSuffix(lower, ".zstd"):
		return true, "zstd"
	}
	f, err := os.Open(path)
	if err != nil {
		return false, ""
	}
	defer f.Close()
	var hdr [6]byte
	if n, _ := f.Read(hdr[:]); n >= 4 {
		if hdr[0] == 0x1F && hdr[1] == 0x8B {
			return true, "gzip"
		}
		if n == 6 && bytes.Equal(hdr[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0x00}) {
			return true, "xz"
		}
		if bytes.Equal(hdr[:4], []byte{0x28, 0xB5, 0x2F, 0xFD}) {
			return true, "zstd"
		}
	}
	return false, ""
}

// Inspect analyzes a raw or compressed disk image file in milliseconds.
func Inspect(path string) (*InspectionResult, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("Datei nicht gefunden: %w", err)
	}
	if st.IsDir() {
		return nil, errors.New("angegebener Pfad ist ein Verzeichnis, keine Image-Datei")
	}

	res := &InspectionResult{
		FilePath:      path,
		FileName:      filepath.Base(path),
		FileSizeBytes: st.Size(),
	}

	isComp, compFmt := DetectCompression(path)
	if isComp {
		res.IsCompressedInput = true
		res.CompressionFormat = compFmt
		res.Shrinkable = true
		return res, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	tbl, err := partition.ReadTable(f)
	if err != nil {
		res.Shrinkable = false
		res.ReasonIfNotShrinkable = err.Error()
		return res, nil
	}
	res.Table = tbl

	if len(tbl.Partitions) > 1 {
		p0 := tbl.Partitions[0]
		res.BootPartition = &p0
	}

	last, err := tbl.LastPartition()
	if err != nil {
		res.Shrinkable = false
		res.ReasonIfNotShrinkable = err.Error()
		return res, nil
	}
	res.RootPartition = last

	if last.IsLogical {
		res.Shrinkable = false
		res.ReasonIfNotShrinkable = "Die letzte Partition ist eine logische EBR-Partition (nur primaere MBR- oder GPT-Partitionen werden unterstuetzt)."
		return res, nil
	}

	ext4Info, err := ReadExt4Superblock(f, last.StartByte)
	if err != nil {
		res.Shrinkable = false
		res.ReasonIfNotShrinkable = fmt.Sprintf("Letzte Partition (Offset %d) enthaelt kein gueltiges ext2/ext3/ext4-Dateisystem: %v", last.StartByte, err)
		return res, nil
	}
	res.RootExt4 = ext4Info
	res.Shrinkable = true

	// Conservative estimate: start offset + used bytes + ~8% ext4 metadata/journal overhead + 20 MiB buffer
	overhead := ext4Info.UsedBytes/12 + 20*1024*1024
	estPartBytes := ext4Info.UsedBytes + overhead
	if estPartBytes > last.SizeBytes {
		estPartBytes = last.SizeBytes
	}
	estTotal := int64(last.StartByte + estPartBytes)
	if tbl.Scheme == partition.SchemeGPT {
		estTotal += 34 * partition.SectorSize
	}
	if estTotal > st.Size() {
		estTotal = st.Size()
	}
	res.EstimatedShrunkBytes = estTotal
	res.EstimatedSavedBytes = st.Size() - estTotal
	if st.Size() > 0 && res.EstimatedSavedBytes > 0 {
		res.EstimatedSavedPercent = (float64(res.EstimatedSavedBytes) / float64(st.Size())) * 100.0
	}

	return res, nil
}

// ReadExt4Superblock parses the 1024-byte ext2/ext3/ext4 superblock located at partStartByte + 1024.
func ReadExt4Superblock(f *os.File, partStartByte uint64) (*Ext4Info, error) {
	var sb [1024]byte
	if _, err := f.ReadAt(sb[:], int64(partStartByte)+1024); err != nil {
		return nil, err
	}

	magic := binary.LittleEndian.Uint16(sb[0x38:0x3A])
	if magic != ext4Magic {
		return nil, fmt.Errorf("ungueltige Superblock-Signatur 0x%04X (erwartet 0xEF53)", magic)
	}

	logBlockSize := binary.LittleEndian.Uint32(sb[0x18:0x1C])
	if logBlockSize > 16 {
		return nil, fmt.Errorf("ungueltige ext4 Blockgroessen-Potenz %d", logBlockSize)
	}
	blockSize := uint64(1024) << logBlockSize

	incompat := binary.LittleEndian.Uint32(sb[0x60:0x64])
	roCompat := binary.LittleEndian.Uint32(sb[0x64:0x68])
	compat := binary.LittleEndian.Uint32(sb[0x5C:0x60])

	has64Bit := (incompat & 0x0080) != 0

	blocksLo := uint64(binary.LittleEndian.Uint32(sb[0x04:0x08]))
	freeLo := uint64(binary.LittleEndian.Uint32(sb[0x0C:0x10]))
	var blocksHi, freeHi uint64
	if has64Bit {
		blocksHi = uint64(binary.LittleEndian.Uint32(sb[0x150:0x154]))
		freeHi = uint64(binary.LittleEndian.Uint32(sb[0x158:0x15C]))
	}

	totalBlocks := (blocksHi << 32) | blocksLo
	freeBlocks := (freeHi << 32) | freeLo
	var usedBlocks uint64
	if totalBlocks > freeBlocks {
		usedBlocks = totalBlocks - freeBlocks
	}

	uuidBytes := sb[0x68:0x78]
	uuidStr := fmt.Sprintf("%02x%02x%02x%02x-%02x%02x-%02x%02x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		uuidBytes[0], uuidBytes[1], uuidBytes[2], uuidBytes[3],
		uuidBytes[4], uuidBytes[5],
		uuidBytes[6], uuidBytes[7],
		uuidBytes[8], uuidBytes[9],
		uuidBytes[10], uuidBytes[11], uuidBytes[12], uuidBytes[13], uuidBytes[14], uuidBytes[15])

	volName := strings.TrimRight(string(bytes.TrimRight(sb[0x78:0x88], "\x00")), " ")
	lastMounted := strings.TrimRight(string(bytes.TrimRight(sb[0x88:0xC8], "\x00")), " ")

	var feats []string
	if (compat & 0x0004) != 0 {
		feats = append(feats, "has_journal")
	}
	if (incompat & 0x0040) != 0 {
		feats = append(feats, "extents")
	}
	if has64Bit {
		feats = append(feats, "64bit")
	}
	if (incompat & 0x0200) != 0 {
		feats = append(feats, "flex_bg")
	}
	hasCsumSeed := (incompat & 0x2000) != 0
	if hasCsumSeed {
		feats = append(feats, "metadata_csum_seed")
	}
	hasOrphanFile := (compat & 0x1000) != 0
	if hasOrphanFile {
		feats = append(feats, "orphan_file")
	}
	if (roCompat & 0x0400) != 0 {
		feats = append(feats, "metadata_csum")
	}

	return &Ext4Info{
		VolumeName:          volName,
		UUID:                uuidStr,
		LastMountedOn:       lastMounted,
		BlockSize:           blockSize,
		BlocksCount:         totalBlocks,
		FreeBlocksCount:     freeBlocks,
		UsedBlocksCount:     usedBlocks,
		TotalBytes:          totalBlocks * blockSize,
		UsedBytes:           usedBlocks * blockSize,
		FreeBytes:           freeBlocks * blockSize,
		Has64Bit:            has64Bit,
		HasMetadataCsumSeed: hasCsumSeed,
		HasOrphanFile:       hasOrphanFile,
		Features:            feats,
	}, nil
}
