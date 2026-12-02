package shrink

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
)

const (
	ext4SuperMagic     = 0xEF53
	ext4Incompat64Bit  = 0x0080
	ext4BgBlockUninit  = 0x0002
)

// ZeroFreeSpaceExt4 zeroes all non-zero unallocated data blocks in an unmounted ext2/ext3/ext4 partition
// directly in pure Go. Serves as a fast cross-platform fallback on macOS/Linux when external `zerofree` is not installed.
func ZeroFreeSpaceExt4(ctx context.Context, filePath string, partOffset uint64) (zeroedBlocks uint64, err error) {
	f, err := os.OpenFile(filePath, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	var sb [1024]byte
	if _, err := f.ReadAt(sb[:], int64(partOffset)+1024); err != nil {
		return 0, err
	}
	if binary.LittleEndian.Uint16(sb[0x38:0x3A]) != ext4SuperMagic {
		return 0, fmt.Errorf("kein gueltiger ext4-Superblock an Offset %d", partOffset)
	}

	logBlockSz := binary.LittleEndian.Uint32(sb[0x18:0x1C])
	blockSize := uint64(1024) << logBlockSz
	firstDataBlock := uint64(binary.LittleEndian.Uint32(sb[0x14:0x18]))
	blocksPerGroup := uint64(binary.LittleEndian.Uint32(sb[0x20:0x24]))
	incompat := binary.LittleEndian.Uint32(sb[0x60:0x64])
	has64 := (incompat & ext4Incompat64Bit) != 0

	blocksLo := uint64(binary.LittleEndian.Uint32(sb[0x04:0x08]))
	var blocksHi uint64
	descSize := uint64(32)
	if has64 {
		blocksHi = uint64(binary.LittleEndian.Uint32(sb[0x150:0x154]))
		dSz := uint64(binary.LittleEndian.Uint16(sb[0xFE:0x100]))
		if dSz >= 64 {
			descSize = dSz
		} else {
			descSize = 64
		}
	}
	totalBlocks := (blocksHi << 32) | blocksLo
	if blocksPerGroup == 0 || totalBlocks <= firstDataBlock {
		return 0, nil
	}

	groupCount := (totalBlocks - firstDataBlock + blocksPerGroup - 1) / blocksPerGroup

	// Group Descriptor Table starts right after the superblock's block:
	// block 2 when blockSize == 1024, or block 1 when blockSize >= 2048.
	gdtBlock := uint64(1)
	if blockSize == 1024 {
		gdtBlock = 2
	}
	gdtOffset := int64(partOffset + gdtBlock*blockSize)
	gdtBytes := make([]byte, int(groupCount*descSize))
	if _, err := f.ReadAt(gdtBytes, gdtOffset); err != nil {
		return 0, err
	}

	bitmapBuf := make([]byte, int(blockSize))
	dataBuf := make([]byte, int(blockSize))
	zeroBuf := make([]byte, int(blockSize))

	for g := uint64(0); g < groupCount; g++ {
		if err := ctx.Err(); err != nil {
			return zeroedBlocks, err
		}
		gd := gdtBytes[g*descSize : (g+1)*descSize]
		bmLo := uint64(binary.LittleEndian.Uint32(gd[0x00:0x04]))
		var bmHi uint64
		if has64 && descSize >= 64 {
			bmHi = uint64(binary.LittleEndian.Uint32(gd[0x20:0x24]))
		}
		bitmapBlk := (bmHi << 32) | bmLo
		bgFlags := binary.LittleEndian.Uint16(gd[0x12:0x14])

		groupStartBlk := firstDataBlock + g*blocksPerGroup
		groupEndBlk := groupStartBlk + blocksPerGroup
		if groupEndBlk > totalBlocks {
			groupEndBlk = totalBlocks
		}

		var uninit bool
		if (bgFlags & ext4BgBlockUninit) != 0 {
			uninit = true
		} else {
			if _, err := f.ReadAt(bitmapBuf, int64(partOffset+bitmapBlk*blockSize)); err != nil {
				continue
			}
		}

		for blk := groupStartBlk; blk < groupEndBlk; blk++ {
			idxInGroup := blk - groupStartBlk
			if !uninit {
				byteIdx := idxInGroup >> 3
				bitMask := byte(1 << (idxInGroup & 7))
				if (bitmapBuf[byteIdx] & bitMask) != 0 {
					continue // Allocated block — never touch!
				}
			} else {
				// Even in BLOCK_UNINIT groups, never touch the block bitmap/inode bitmap/inode table metadata blocks!
				inodeBmLo := uint64(binary.LittleEndian.Uint32(gd[0x04:0x08]))
				inodeTblLo := uint64(binary.LittleEndian.Uint32(gd[0x08:0x0C]))
				var inodeBmHi, inodeTblHi uint64
				if has64 && descSize >= 64 {
					inodeBmHi = uint64(binary.LittleEndian.Uint32(gd[0x24:0x28]))
					inodeTblHi = uint64(binary.LittleEndian.Uint32(gd[0x28:0x2C]))
				}
				inodeBm := (inodeBmHi << 32) | inodeBmLo
				inodeTbl := (inodeTblHi << 32) | inodeTblLo
				if blk == bitmapBlk || blk == inodeBm || (blk >= inodeTbl && blk < inodeTbl+512) || idxInGroup < 64 {
					continue
				}
			}

			absOff := int64(partOffset + blk*blockSize)
			if _, err := f.ReadAt(dataBuf, absOff); err != nil {
				continue
			}
			if !isSliceZero(dataBuf) {
				if _, err := f.WriteAt(zeroBuf, absOff); err != nil {
					return zeroedBlocks, err
				}
				zeroedBlocks++
			}
		}
	}

	return zeroedBlocks, f.Sync()
}

func isSliceZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
