/*
 * zerofree.c - Zero unallocated blocks in an unmounted ext2/ext3/ext4 filesystem.
 * Supports e2fsprogs ?offset=<bytes> syntax via unix_io_manager.
 *
 * Licensed under GPLv2 (compatible with libext2fs / e2fsprogs).
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ext2fs/ext2fs.h>

static int is_all_zero(const unsigned char *buf, unsigned int len) {
    unsigned int i;
    for (i = 0; i < len; i++) {
        if (buf[i] != 0)
            return 0;
    }
    return 1;
}

int main(int argc, char **argv) {
    errcode_t ret;
    ext2_filsys fs = NULL;
    char *device_name;
    char *io_options = NULL;
    unsigned char *buf = NULL;
    unsigned char *zeros = NULL;
    blk64_t blk, first_blk, last_blk, zeroed = 0, free_checked = 0;
    unsigned int blocksize;
    int verbose = 0;
    int argi = 1;

    if (argi < argc && strcmp(argv[argi], "-v") == 0) {
        verbose = 1;
        argi++;
    }
    if (argi >= argc) {
        fprintf(stderr, "Usage: %s [-v] device[?offset=BYTES]\n", argv[0]);
        return 1;
    }

    add_error_table(&et_ext2_error_table);

    device_name = strdup(argv[argi]);
    if (!device_name) {
        fprintf(stderr, "Out of memory\n");
        return 1;
    }
    io_options = strchr(device_name, '?');
    if (io_options)
        *io_options++ = '\0';

    ret = ext2fs_open2(device_name, io_options, EXT2_FLAG_RW | EXT2_FLAG_64BITS,
                       0, 0, unix_io_manager, &fs);
    if (ret) {
        com_err(argv[0], ret, "while opening filesystem %s", device_name);
        free(device_name);
        return 1;
    }

    ret = ext2fs_read_block_bitmap(fs);
    if (ret) {
        com_err(argv[0], ret, "while reading block bitmap");
        ext2fs_close_free(&fs);
        free(device_name);
        return 1;
    }

    blocksize = fs->blocksize;
    buf = (unsigned char *)malloc(blocksize);
    zeros = (unsigned char *)calloc(1, blocksize);
    if (!buf || !zeros) {
        fprintf(stderr, "Out of memory allocating block buffers\n");
        free(buf);
        free(zeros);
        ext2fs_close_free(&fs);
        free(device_name);
        return 1;
    }

    first_blk = fs->super->s_first_data_block;
    last_blk = ext2fs_blocks_count(fs->super);

    for (blk = first_blk; blk < last_blk; blk++) {
        if (ext2fs_test_block_bitmap2(fs->block_map, blk))
            continue;

        free_checked++;
        ret = io_channel_read_blk64(fs->io, blk, 1, buf);
        if (ret)
            continue;

        if (!is_all_zero(buf, blocksize)) {
            ret = io_channel_write_blk64(fs->io, blk, 1, zeros);
            if (ret) {
                com_err(argv[0], ret, "while zeroing block %llu", (unsigned long long)blk);
                free(buf);
                free(zeros);
                ext2fs_close_free(&fs);
                free(device_name);
                return 1;
            }
            zeroed++;
        }
    }

    io_channel_flush(fs->io);
    if (verbose) {
        printf("zerofree: zeroed %llu of %llu free blocks (%u bytes/block)\n",
               (unsigned long long)zeroed, (unsigned long long)free_checked, blocksize);
    }

    free(buf);
    free(zeros);
    ext2fs_close_free(&fs);
    free(device_name);
    remove_error_table(&et_ext2_error_table);
    return 0;
}
