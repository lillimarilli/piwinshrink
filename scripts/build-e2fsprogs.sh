#!/usr/bin/env bash
set -euo pipefail

# Optional standalone builder for Linux & macOS:
# Compiles patched e2fsprogs 1.47.2 + zerofree into internal/tools/bundle/tools_unix.tar.zst
# so the resulting binary doesn't even require apt/brew e2fsprogs installed!

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SRC_ROOT="$REPO_ROOT/.build/unix-src"
BUNDLE_DIR="$REPO_ROOT/internal/tools/bundle/unix"
E2VER="1.47.2"

mkdir -p "$SRC_ROOT" "$BUNDLE_DIR"
cd "$SRC_ROOT"

if [ ! -f "e2fsprogs-$E2VER.tar.gz" ]; then
    echo "==> Downloading e2fsprogs $E2VER ..."
    curl -fsSL "https://mirrors.edge.kernel.org/pub/linux/kernel/people/tytso/e2fsprogs/v$E2VER/e2fsprogs-$E2VER.tar.gz" -o "e2fsprogs-$E2VER.tar.gz"
fi

rm -rf "e2fsprogs-$E2VER"
tar -xzf "e2fsprogs-$E2VER.tar.gz"
cd "e2fsprogs-$E2VER"

echo "==> Applying PiWinShrink ?offset= safety patches (resize/main.c & e2fsck/journal.c) ..."
awk '/if \(!S_ISREG\(st_buf\.st_mode ?\)\)/ { print "\tif ((io_options && strstr(io_options, \"offset=\")) || !S_ISREG(st_buf.st_mode)) {"; next } { print }' resize/main.c > resize/main.c.p && mv resize/main.c.p resize/main.c
awk '/retval = ext2fs_open\(ctx->filesystem_name, ctx->openfs_flags,/ { print "\tretval = ext2fs_open2(ctx->filesystem_name, ctx->io_options, ctx->openfs_flags,"; next } { print }' e2fsck/journal.c > e2fsck/journal.c.p && mv e2fsck/journal.c.p e2fsck/journal.c

mkdir -p build && cd build
../configure \
    --enable-libuuid \
    --enable-libblkid \
    --disable-elf-shlibs \
    --disable-bsd-shlibs \
    --disable-nls \
    --disable-uuidd \
    --disable-fuse2fs \
    --disable-defrag \
    CFLAGS="-O2"

CORES="$(getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)"
make -j"$CORES" libs
make -j"$CORES" -C e2fsck e2fsck
make -j"$CORES" -C resize resize2fs
make -j"$CORES" -C debugfs debugfs
make -j"$CORES" -C misc tune2fs mke2fs

cc -O2 -I./lib -I../lib "$SCRIPT_DIR/zerofree.c" ./lib/libext2fs.a ./lib/libcom_err.a -lpthread -o zerofree

for bin in e2fsck/e2fsck resize/resize2fs debugfs/debugfs misc/tune2fs misc/mke2fs zerofree; do
    strip "$bin" 2>/dev/null || true
    cp -f "$bin" "$BUNDLE_DIR/"
done
cp -f ./misc/mke2fs.conf "$BUNDLE_DIR/mke2fs.conf" 2>/dev/null || cp -f ../misc/mke2fs.conf.in "$BUNDLE_DIR/mke2fs.conf"

if command -v xz >/dev/null 2>&1; then
    cp -f "$(command -v xz)" "$BUNDLE_DIR/xz"
fi

cd "$REPO_ROOT"
go run ./scripts/pack_bundle.go unix
echo "==> Standalone Unix e2fsprogs bundle created successfully!"
