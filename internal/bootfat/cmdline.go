package bootfat

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const initResizeToken = "init=/usr/lib/raspi-config/init_resize.sh"

// ReadWriterAt abstracts both *os.File and raw sector-aligned Windows disk handles.
type ReadWriterAt interface {
	io.ReaderAt
	io.WriterAt
}

type fatVolume struct {
	partOffset      int64
	bytesPerSec     uint32
	secPerClus      uint32
	rsvdSecCnt      uint32
	numFATs         uint32
	rootEntCnt      uint32
	totalSectors    uint32
	fatSzSectors    uint32
	rootClus        uint32
	isFAT32         bool
	fatStartOffset  int64
	rootDirOffset   int64
	dataStartOffset int64
	clusterSize     uint32
	maxCluster      uint32
}

func openFATVolume(r io.ReaderAt, partStartByte uint64) (*fatVolume, error) {
	var bpb [512]byte
	if _, err := r.ReadAt(bpb[:], int64(partStartByte)); err != nil {
		return nil, err
	}
	if bpb[510] != 0x55 || bpb[511] != 0xAA {
		return nil, errors.New("ungueltige FAT Bootsektor-Signatur")
	}

	bytesPerSec := uint32(binary.LittleEndian.Uint16(bpb[11:13]))
	secPerClus := uint32(bpb[13])
	rsvdSecCnt := uint32(binary.LittleEndian.Uint16(bpb[14:16]))
	numFATs := uint32(bpb[16])
	rootEntCnt := uint32(binary.LittleEndian.Uint16(bpb[17:19]))
	totSec16 := uint32(binary.LittleEndian.Uint16(bpb[19:21]))
	fatSz16 := uint32(binary.LittleEndian.Uint16(bpb[22:24]))
	totSec32 := binary.LittleEndian.Uint32(bpb[32:36])

	if bytesPerSec == 0 || (bytesPerSec&(bytesPerSec-1)) != 0 || secPerClus == 0 || numFATs == 0 {
		return nil, errors.New("ungueltige FAT-BPB-Parameter")
	}

	totSec := totSec16
	if totSec == 0 {
		totSec = totSec32
	}

	fatSz := fatSz16
	isFAT32 := false
	var rootClus uint32
	if fatSz == 0 {
		fatSz = binary.LittleEndian.Uint32(bpb[36:40])
		rootClus = binary.LittleEndian.Uint32(bpb[44:48])
		isFAT32 = true
	}
	if fatSz == 0 {
		return nil, errors.New("ungueltige FAT-Groesse 0")
	}

	rootDirSectors := ((rootEntCnt * 32) + (bytesPerSec - 1)) / bytesPerSec
	fatStart := int64(partStartByte) + int64(rsvdSecCnt*bytesPerSec)
	rootDirOff := fatStart + int64(numFATs*fatSz*bytesPerSec)
	dataStart := rootDirOff + int64(rootDirSectors*bytesPerSec)

	nonDataSectors := rsvdSecCnt + (numFATs * fatSz) + rootDirSectors
	var dataClusters uint32
	if totSec > nonDataSectors {
		dataClusters = (totSec - nonDataSectors) / secPerClus
	}

	return &fatVolume{
		partOffset:      int64(partStartByte),
		bytesPerSec:     bytesPerSec,
		secPerClus:      secPerClus,
		rsvdSecCnt:      rsvdSecCnt,
		numFATs:         numFATs,
		rootEntCnt:      rootEntCnt,
		totalSectors:    totSec,
		fatSzSectors:    fatSz,
		rootClus:        rootClus,
		isFAT32:         isFAT32,
		fatStartOffset:  fatStart,
		rootDirOffset:   rootDirOff,
		dataStartOffset: dataStart,
		clusterSize:     bytesPerSec * secPerClus,
		maxCluster:      dataClusters + 1,
	}, nil
}

func (v *fatVolume) clusterOffset(clus uint32) int64 {
	return v.dataStartOffset + int64(clus-2)*int64(v.clusterSize)
}

func (v *fatVolume) nextCluster(r io.ReaderAt, clus uint32) (uint32, bool, error) {
	if v.isFAT32 {
		var buf [4]byte
		if _, err := r.ReadAt(buf[:], v.fatStartOffset+int64(clus)*4); err != nil {
			return 0, false, err
		}
		val := binary.LittleEndian.Uint32(buf[:]) & 0x0FFFFFFF
		if val >= 0x0FFFFFF8 || val < 2 {
			return 0, true, nil
		}
		return val, false, nil
	}
	var buf [2]byte
	if _, err := r.ReadAt(buf[:], v.fatStartOffset+int64(clus)*2); err != nil {
		return 0, false, err
	}
	val := uint32(binary.LittleEndian.Uint16(buf[:]))
	if val >= 0xFFF8 || val < 2 {
		return 0, true, nil
	}
	return val, false, nil
}

type shortEntryLocation struct {
	dirEntryOffset int64
	dirEntry       [32]byte
	clusters       []uint32
	fileSize       uint32
}

func (v *fatVolume) findShort83(r io.ReaderAt, target83 [11]byte) (*shortEntryLocation, error) {
	checkBlock := func(buf []byte, baseOff int64) (*shortEntryLocation, bool, error) {
		for off := 0; off+32 <= len(buf); off += 32 {
			ent := buf[off : off+32]
			if ent[0] == 0x00 {
				return nil, true, nil
			}
			if ent[0] == 0xE5 || ent[11] == 0x0F || (ent[11]&0x18) != 0 {
				continue
			}
			if bytes.EqualFold(ent[0:11], target83[:]) {
				var hi uint32
				if v.isFAT32 {
					hi = uint32(binary.LittleEndian.Uint16(ent[20:22]))
				}
				lo := uint32(binary.LittleEndian.Uint16(ent[26:28]))
				firstClus := (hi << 16) | lo
				fSize := binary.LittleEndian.Uint32(ent[28:32])

				var chain []uint32
				cur := firstClus
				for cur >= 2 && len(chain) < 4096 {
					chain = append(chain, cur)
					nxt, eof, err := v.nextCluster(r, cur)
					if err != nil {
						return nil, false, err
					}
					if eof {
						break
					}
					cur = nxt
				}

				var loc shortEntryLocation
				loc.dirEntryOffset = baseOff + int64(off)
				copy(loc.dirEntry[:], ent)
				loc.clusters = chain
				loc.fileSize = fSize
				return &loc, true, nil
			}
		}
		return nil, false, nil
	}

	if !v.isFAT32 {
		dirBytes := int(v.rootEntCnt * 32)
		buf := make([]byte, dirBytes)
		if _, err := r.ReadAt(buf, v.rootDirOffset); err != nil {
			return nil, err
		}
		loc, _, err := checkBlock(buf, v.rootDirOffset)
		if err != nil {
			return nil, err
		}
		if loc == nil {
			return nil, os.ErrNotExist
		}
		return loc, nil
	}

	cur := v.rootClus
	for depth := 0; depth < 256 && cur >= 2; depth++ {
		cOff := v.clusterOffset(cur)
		buf := make([]byte, int(v.clusterSize))
		if _, err := r.ReadAt(buf, cOff); err != nil {
			return nil, err
		}
		loc, done, err := checkBlock(buf, cOff)
		if err != nil {
			return nil, err
		}
		if loc != nil {
			return loc, nil
		}
		if done {
			break
		}
		nxt, eof, err := v.nextCluster(r, cur)
		if err != nil {
			return nil, err
		}
		if eof {
			break
		}
		cur = nxt
	}
	return nil, os.ErrNotExist
}

var osErrNotExist = errors.New("Datei im FAT-Rootverzeichnis nicht gefunden")

// EnsureInitResizeInCmdline appends `init=/usr/lib/raspi-config/init_resize.sh` to cmdline.txt if not already present.
func EnsureInitResizeInCmdline(rw ReadWriterAt, bootPartStartByte uint64) (modified bool, err error) {
	content, err := ReadCmdline(rw, bootPartStartByte)
	if err != nil {
		return false, err
	}
	if strings.Contains(content, "init_resize.sh") || strings.Contains(content, "init=") {
		return false, nil
	}
	trimmed := strings.TrimRight(content, "\r\n ")
	hasCRLF := strings.HasSuffix(content, "\r\n")
	newLine := trimmed + " " + initResizeToken + "\n"
	if hasCRLF {
		newLine = trimmed + " " + initResizeToken + "\r\n"
	}
	if err := WriteFile(rw, bootPartStartByte, "cmdline.txt", []byte(newLine)); err != nil {
		return false, err
	}
	return true, nil
}

// AppendCmdlineParams appends kernel parameters to cmdline.txt cleanly without duplicating tokens.
func AppendCmdlineParams(rw ReadWriterAt, bootPartStartByte uint64, extraParams string) error {
	extraParams = strings.TrimSpace(extraParams)
	if extraParams == "" {
		return nil
	}
	content, err := ReadCmdline(rw, bootPartStartByte)
	if err != nil {
		return fmt.Errorf("cmdline.txt konnte nicht gelesen werden: %w", err)
	}
	trimmed := strings.TrimRight(content, "\r\n ")
	hasCRLF := strings.HasSuffix(content, "\r\n")

	// Strip previous systemd.run or ds=nocloud tokens if re-applying customisation
	fields := strings.Fields(trimmed)
	var filtered []string
	for _, tok := range fields {
		if strings.HasPrefix(tok, "systemd.run=") ||
			strings.HasPrefix(tok, "systemd.run_success_action=") ||
			strings.HasPrefix(tok, "systemd.unit=kernel-command-line") ||
			strings.HasPrefix(tok, "ds=nocloud") ||
			(strings.HasPrefix(tok, "cfg80211.ieee80211_regdom=") && strings.Contains(extraParams, "cfg80211.ieee80211_regdom=")) {
			continue
		}
		filtered = append(filtered, tok)
	}

	combined := strings.Join(filtered, " ") + " " + extraParams + "\n"
	if hasCRLF {
		combined = strings.Join(filtered, " ") + " " + extraParams + "\r\n"
	}
	return WriteFile(rw, bootPartStartByte, "cmdline.txt", []byte(combined))
}

// ReadCmdline reads the current content of cmdline.txt from a FAT16/FAT32 boot partition.
func ReadCmdline(r io.ReaderAt, bootPartStartByte uint64) (string, error) {
	b, err := ReadFile(r, bootPartStartByte, "cmdline.txt")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
