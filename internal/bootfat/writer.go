package bootfat

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
)

type rootSlotSpan struct {
	blockIdx int
	slotIdx  int
}

type rootDirBuffer struct {
	vol     *fatVolume
	offsets []int64 // byte offset of each block (1 block for FAT16, clusterSize blocks for FAT32)
	blockSz int
	data    []byte // concatenated directory bytes
}

func (v *fatVolume) loadRootDir(r io.ReaderAt) (*rootDirBuffer, error) {
	if !v.isFAT32 {
		sz := int(v.rootEntCnt * 32)
		buf := make([]byte, sz)
		if _, err := r.ReadAt(buf, v.rootDirOffset); err != nil {
			return nil, err
		}
		return &rootDirBuffer{
			vol:     v,
			offsets: []int64{v.rootDirOffset},
			blockSz: sz,
			data:    buf,
		}, nil
	}

	var offsets []int64
	var full bytes.Buffer
	cur := v.rootClus
	for depth := 0; depth < 512 && cur >= 2; depth++ {
		off := v.clusterOffset(cur)
		offsets = append(offsets, off)
		blk := make([]byte, int(v.clusterSize))
		if _, err := r.ReadAt(blk, off); err != nil {
			return nil, err
		}
		full.Write(blk)
		nxt, eof, err := v.nextCluster(r, cur)
		if err != nil {
			return nil, err
		}
		if eof {
			break
		}
		cur = nxt
	}
	return &rootDirBuffer{
		vol:     v,
		offsets: offsets,
		blockSz: int(v.clusterSize),
		data:    full.Bytes(),
	}, nil
}

func (rb *rootDirBuffer) flush(w io.WriterAt) error {
	for i, off := range rb.offsets {
		start := i * rb.blockSz
		end := start + rb.blockSz
		if _, err := w.WriteAt(rb.data[start:end], off); err != nil {
			return err
		}
	}
	return nil
}

type parsedDirItem struct {
	longName   string
	short83    [11]byte
	firstSlot  int
	lastSlot   int // inclusive 32-byte slot index
	firstClus  uint32
	fileSize   uint32
	isSubdir   bool
}

func parseDirItems(data []byte, isFAT32 bool) []parsedDirItem {
	var items []parsedDirItem
	var lfnParts []string
	lfnStartSlot := -1

	totalSlots := len(data) / 32
	for slot := 0; slot < totalSlots; slot++ {
		ent := data[slot*32 : (slot+1)*32]
		if ent[0] == 0x00 {
			break
		}
		if ent[0] == 0xE5 {
			lfnParts = nil
			lfnStartSlot = -1
			continue
		}
		if ent[11] == 0x0F {
			if (ent[0] & 0x40) != 0 {
				lfnParts = nil
				lfnStartSlot = slot
			}
			lfnParts = append([]string{decodeLFNSlot(ent)}, lfnParts...)
			continue
		}
		if (ent[11] & 0x08) != 0 {
			// Volume label
			lfnParts = nil
			lfnStartSlot = -1
			continue
		}

		var shortArr [11]byte
		copy(shortArr[:], ent[0:11])
		var hi uint32
		if isFAT32 {
			hi = uint32(binary.LittleEndian.Uint16(ent[20:22]))
		}
		lo := uint32(binary.LittleEndian.Uint16(ent[26:28]))
		fSize := binary.LittleEndian.Uint32(ent[28:32])

		startSlot := slot
		longStr := ""
		if len(lfnParts) > 0 && lfnStartSlot >= 0 {
			longStr = strings.Join(lfnParts, "")
			startSlot = lfnStartSlot
		} else {
			longStr = format83Name(shortArr)
		}

		items = append(items, parsedDirItem{
			longName:  longStr,
			short83:   shortArr,
			firstSlot: startSlot,
			lastSlot:  slot,
			firstClus: (hi << 16) | lo,
			fileSize:  fSize,
			isSubdir:  (ent[11] & 0x10) != 0,
		})

		lfnParts = nil
		lfnStartSlot = -1
	}
	return items
}

func decodeLFNSlot(ent []byte) string {
	offsets := []int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30}
	var u16 []uint16
	for _, o := range offsets {
		ch := binary.LittleEndian.Uint16(ent[o : o+2])
		if ch == 0x0000 || ch == 0xFFFF {
			break
		}
		u16 = append(u16, ch)
	}
	return string(utf16.Decode(u16))
}

func format83Name(s [11]byte) string {
	base := strings.TrimRight(string(s[0:8]), " ")
	ext := strings.TrimRight(string(s[8:11]), " ")
	if ext == "" {
		return base
	}
	return base + "." + ext
}

// ReadFile reads any file (8.3 or VFAT LFN, e.g. "cmdline.txt", "user-data", "config.txt") from the FAT root directory.
func ReadFile(r io.ReaderAt, bootPartStartByte uint64, fileName string) ([]byte, error) {
	vol, err := openFATVolume(r, bootPartStartByte)
	if err != nil {
		return nil, err
	}
	rb, err := vol.loadRootDir(r)
	if err != nil {
		return nil, err
	}
	items := parseDirItems(rb.data, vol.isFAT32)
	for _, it := range items {
		if !it.isSubdir && strings.EqualFold(it.longName, fileName) {
			if it.fileSize == 0 {
				return []byte{}, nil
			}
			var out bytes.Buffer
			cur := it.firstClus
			rem := int(it.fileSize)
			buf := make([]byte, int(vol.clusterSize))
			for cur >= 2 && rem > 0 {
				if _, err := r.ReadAt(buf, vol.clusterOffset(cur)); err != nil {
					return nil, err
				}
				take := len(buf)
				if rem < take {
					take = rem
				}
				out.Write(buf[:take])
				rem -= take
				if rem <= 0 {
					break
				}
				nxt, eof, err := vol.nextCluster(r, cur)
				if err != nil {
					return nil, err
				}
				if eof {
					break
				}
				cur = nxt
			}
			return out.Bytes(), nil
		}
	}
	return nil, os.ErrNotExist
}

// ListRootFiles returns all filenames present in the root directory of the FAT boot partition.
func ListRootFiles(r io.ReaderAt, bootPartStartByte uint64) ([]string, error) {
	vol, err := openFATVolume(r, bootPartStartByte)
	if err != nil {
		return nil, err
	}
	rb, err := vol.loadRootDir(r)
	if err != nil {
		return nil, err
	}
	items := parseDirItems(rb.data, vol.isFAT32)
	var names []string
	for _, it := range items {
		if !it.isSubdir {
			names = append(names, it.longName)
		}
	}
	return names, nil
}

// WriteFile creates or overwrites a file (with full VFAT LFN support for names like "user-data",
// "meta-data", "network-config", "firstrun.sh", "cmdline.txt") in the root directory of a FAT16/FAT32 partition.
func WriteFile(rw ReadWriterAt, bootPartStartByte uint64, fileName string, content []byte) error {
	fileName = strings.TrimSpace(fileName)
	if fileName == "" {
		return errors.New("leerer Dateiname fuer FAT-Schreibvorgang")
	}

	vol, err := openFATVolume(rw, bootPartStartByte)
	if err != nil {
		return err
	}

	fatBytes := int(vol.fatSzSectors * vol.bytesPerSec)
	fatTable := make([]byte, fatBytes)
	if _, err := rw.ReadAt(fatTable, vol.fatStartOffset); err != nil {
		return fmt.Errorf("konnte FAT-Tabelle nicht lesen: %w", err)
	}

	rb, err := vol.loadRootDir(rw)
	if err != nil {
		return err
	}

	// 1. If a file with the same name already exists, delete its directory slots & free its cluster chain
	items := parseDirItems(rb.data, vol.isFAT32)
	usedShort := make(map[[11]byte]bool)
	for _, it := range items {
		if !it.isSubdir && strings.EqualFold(it.longName, fileName) {
			freeClusterChainInFAT(vol, fatTable, it.firstClus)
			for s := it.firstSlot; s <= it.lastSlot; s++ {
				rb.data[s*32] = 0xE5
			}
		} else {
			usedShort[it.short83] = true
		}
	}

	// 2. Allocate clusters for content (if non-empty)
	neededClusters := 0
	if len(content) > 0 {
		neededClusters = (len(content) + int(vol.clusterSize) - 1) / int(vol.clusterSize)
	}

	var allocated []uint32
	if neededClusters > 0 {
		allocated, err = allocateClustersInFAT(vol, fatTable, neededClusters)
		if err != nil {
			return err
		}
		// Write file payload into allocated clusters
		clusBuf := make([]byte, int(vol.clusterSize))
		for i, clus := range allocated {
			clear(clusBuf)
			start := i * int(vol.clusterSize)
			end := start + int(vol.clusterSize)
			if end > len(content) {
				end = len(content)
			}
			copy(clusBuf, content[start:end])
			if _, err := rw.WriteAt(clusBuf, vol.clusterOffset(clus)); err != nil {
				return fmt.Errorf("Fehler beim Schreiben von FAT-Datencluster %d: %w", clus, err)
			}
		}
	}

	// 3. Build VFAT LFN slots + 8.3 short entry
	short83, needsLFN := generateShort83(fileName, usedShort)
	var entrySlots [][32]byte
	if needsLFN {
		entrySlots = append(entrySlots, buildLFNSlots(fileName, short83)...)
	}

	var firstClus uint32
	if len(allocated) > 0 {
		firstClus = allocated[0]
	}
	var shortSlot [32]byte
	copy(shortSlot[0:11], short83[:])
	shortSlot[11] = 0x20 // Archive attribute
	if vol.isFAT32 {
		binary.LittleEndian.PutUint16(shortSlot[20:22], uint16(firstClus>>16))
	}
	binary.LittleEndian.PutUint16(shortSlot[26:28], uint16(firstClus&0xFFFF))
	binary.LittleEndian.PutUint32(shortSlot[28:32], uint32(len(content)))
	entrySlots = append(entrySlots, shortSlot)

	// 4. Find contiguous free directory slots (0xE5 or 0x00), extending FAT32 root dir if needed
	startSlot := findContiguousFreeSlots(rb.data, len(entrySlots))
	if startSlot < 0 && vol.isFAT32 {
		// Allocate one more cluster for FAT32 root directory
		newDirClus, aErr := allocateClustersInFAT(vol, fatTable, 1)
		if aErr != nil {
			return fmt.Errorf("konnte FAT32-Rootverzeichnis nicht erweitern: %w", aErr)
		}
		// Link last root cluster -> newDirClus[0]
		cur := vol.rootClus
		for {
			nxt := getFATEntry(vol, fatTable, cur)
			if (vol.isFAT32 && nxt >= 0x0FFFFFF8) || nxt < 2 {
				break
			}
			cur = nxt
		}
		setFATEntry(vol, fatTable, cur, newDirClus[0])
		newBlk := make([]byte, int(vol.clusterSize))
		rb.offsets = append(rb.offsets, vol.clusterOffset(newDirClus[0]))
		rb.data = append(rb.data, newBlk...)
		startSlot = findContiguousFreeSlots(rb.data, len(entrySlots))
	}
	if startSlot < 0 {
		return errors.New("kein freier Verzeichnisplatz in der FAT-Bootpartition verfuegbar")
	}

	for i, sl := range entrySlots {
		off := (startSlot + i) * 32
		wasEnd := rb.data[off] == 0x00
		copy(rb.data[off:off+32], sl[:])
		if wasEnd && (startSlot+i+1)*32 < len(rb.data) {
			// Preserve end-of-directory marker if we consumed the 0x00 sentinel
			// (next slot is already 0x00 in zero-initialized blocks)
		}
	}

	// 5. Write updated FAT copies (FAT1, FAT2, ...) and flush root directory
	for fIdx := uint32(0); fIdx < vol.numFATs; fIdx++ {
		fOff := vol.fatStartOffset + int64(fIdx)*int64(fatBytes)
		if _, err := rw.WriteAt(fatTable, fOff); err != nil {
			return fmt.Errorf("Fehler beim Schreiben von FAT #%d: %w", fIdx+1, err)
		}
	}
	return rb.flush(rw)
}

func getFATEntry(vol *fatVolume, fatTable []byte, clus uint32) uint32 {
	if vol.isFAT32 {
		off := int(clus * 4)
		if off+4 > len(fatTable) {
			return 0x0FFFFFFF
		}
		return binary.LittleEndian.Uint32(fatTable[off:off+4]) & 0x0FFFFFFF
	}
	off := int(clus * 2)
	if off+2 > len(fatTable) {
		return 0xFFFF
	}
	return uint32(binary.LittleEndian.Uint16(fatTable[off : off+2]))
}

func setFATEntry(vol *fatVolume, fatTable []byte, clus uint32, val uint32) {
	if vol.isFAT32 {
		off := int(clus * 4)
		if off+4 <= len(fatTable) {
			top4 := binary.LittleEndian.Uint32(fatTable[off:off+4]) & 0xF0000000
			binary.LittleEndian.PutUint32(fatTable[off:off+4], top4|(val&0x0FFFFFFF))
		}
		return
	}
	off := int(clus * 2)
	if off+2 <= len(fatTable) {
		binary.LittleEndian.PutUint16(fatTable[off:off+2], uint16(val&0xFFFF))
	}
}

func freeClusterChainInFAT(vol *fatVolume, fatTable []byte, startClus uint32) {
	cur := startClus
	for steps := 0; cur >= 2 && steps < 65536; steps++ {
		nxt := getFATEntry(vol, fatTable, cur)
		setFATEntry(vol, fatTable, cur, 0)
		if (vol.isFAT32 && nxt >= 0x0FFFFFF8) || (!vol.isFAT32 && nxt >= 0xFFF8) || nxt < 2 {
			break
		}
		cur = nxt
	}
}

func allocateClustersInFAT(vol *fatVolume, fatTable []byte, count int) ([]uint32, error) {
	out := make([]uint32, 0, count)
	maxClus := vol.maxCluster
	for clus := uint32(2); clus <= maxClus && len(out) < count; clus++ {
		if getFATEntry(vol, fatTable, clus) == 0 {
			out = append(out, clus)
		}
	}
	if len(out) < count {
		return nil, fmt.Errorf("nicht genuegend freier Speicher auf der FAT-Bootpartition (%d Cluster benoetigt)", count)
	}
	eofMarker := uint32(0xFFFF)
	if vol.isFAT32 {
		eofMarker = 0x0FFFFFFF
	}
	for i := 0; i < len(out); i++ {
		if i+1 < len(out) {
			setFATEntry(vol, fatTable, out[i], out[i+1])
		} else {
			setFATEntry(vol, fatTable, out[i], eofMarker)
		}
	}
	return out, nil
}

func findContiguousFreeSlots(dirData []byte, needed int) int {
	total := len(dirData) / 32
	run := 0
	runStart := -1
	for s := 0; s < total; s++ {
		b0 := dirData[s*32]
		if b0 == 0x00 || b0 == 0xE5 {
			if run == 0 {
				runStart = s
			}
			run++
			if run >= needed {
				return runStart
			}
			if b0 == 0x00 {
				// All subsequent slots in a zeroed tail are also free if within total!
				if total-runStart >= needed {
					return runStart
				}
				break
			}
		} else {
			run = 0
			runStart = -1
		}
	}
	return -1
}

func generateShort83(fileName string, used map[[11]byte]bool) ([11]byte, bool) {
	// Always attach VFAT LFN when lowercase letters, hyphens+long base, or >8.3 lengths exist
	// so Linux vfat driver preserves exact case (e.g. "cmdline.txt", "user-data", "firstrun.sh").
	needsLFN := fileName != strings.ToUpper(fileName)

	cleanChar := func(r rune) byte {
		if r >= 'a' && r <= 'z' {
			return byte(r - 'a' + 'A')
		}
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("$%'-_@~`!(){}^#&", r) {
			return byte(r)
		}
		return '_'
	}

	basePart := fileName
	extPart := ""
	if dot := strings.LastIndexByte(fileName, '.'); dot >= 0 {
		basePart = fileName[:dot]
		extPart = fileName[dot+1:]
		if strings.Contains(basePart, ".") {
			needsLFN = true
			basePart = strings.ReplaceAll(basePart, ".", "_")
		}
	}
	if len(basePart) > 8 || len(extPart) > 3 || len(basePart) == 0 {
		needsLFN = true
	}

	var baseClean []byte
	for _, r := range basePart {
		if r != ' ' {
			baseClean = append(baseClean, cleanChar(r))
		}
	}
	if len(baseClean) == 0 {
		baseClean = []byte("FILE")
	}
	var extClean []byte
	for _, r := range extPart {
		if r != ' ' && len(extClean) < 3 {
			extClean = append(extClean, cleanChar(r))
		}
	}

	makeCandidate := func(num int) [11]byte {
		var s [11]byte
		for i := range s {
			s[i] = ' '
		}
		if num == 0 && !needsLFN && len(baseClean) <= 8 {
			copy(s[0:8], baseClean)
		} else {
			suffix := fmt.Sprintf("~%d", num)
			maxPrefix := 8 - len(suffix)
			if maxPrefix > len(baseClean) {
				maxPrefix = len(baseClean)
			}
			copy(s[0:maxPrefix], baseClean[:maxPrefix])
			copy(s[maxPrefix:maxPrefix+len(suffix)], []byte(suffix))
		}
		copy(s[8:11], extClean)
		return s
	}

	if !needsLFN {
		cand := makeCandidate(0)
		if !used[cand] {
			return cand, false
		}
		needsLFN = true
	}
	for n := 1; n < 9999; n++ {
		cand := makeCandidate(n)
		if !used[cand] {
			return cand, true
		}
	}
	return makeCandidate(9999), true
}

func lfnChecksum(short83 [11]byte) uint8 {
	var sum uint8
	for i := 0; i < 11; i++ {
		sum = ((sum & 1) << 7) + (sum >> 1) + short83[i]
	}
	return sum
}

func buildLFNSlots(fileName string, short83 [11]byte) [][32]byte {
	u16 := utf16.Encode([]rune(fileName))
	chk := lfnChecksum(short83)
	numSlots := (len(u16) + 12) / 13
	if numSlots == 0 {
		numSlots = 1
	}

	slots := make([][32]byte, numSlots)
	charOffsets := []int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30}

	for seq := 1; seq <= numSlots; seq++ {
		var sl [32]byte
		ord := byte(seq)
		if seq == numSlots {
			ord |= 0x40
		}
		sl[0] = ord
		sl[11] = 0x0F // LFN attribute
		sl[12] = 0x00
		sl[13] = chk
		sl[26] = 0x00
		sl[27] = 0x00

		baseIdx := (seq - 1) * 13
		for k, off := range charOffsets {
			idx := baseIdx + k
			var val uint16
			switch {
			case idx < len(u16):
				val = u16[idx]
			case idx == len(u16):
				val = 0x0000 // Null terminator
			default:
				val = 0xFFFF // Padding
			}
			binary.LittleEndian.PutUint16(sl[off:off+2], val)
		}
		// Stored in reverse order before the 8.3 entry
		slots[numSlots-seq] = sl
	}
	return slots
}
