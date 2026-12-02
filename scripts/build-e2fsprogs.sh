#!/usr/bin/env bash
set -euo pipefail

# Standalone builder for Linux & macOS (including macOS Tahoe / Apple Silicon):
# Compiles offset-patched e2fsprogs 1.47.4 + zerofree into internal/tools/bundle/tools_unix.tar.zst
# so the resulting binary runs 100% standalone without requiring external e2fsprogs!

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SRC_ROOT="$REPO_ROOT/.build/unix-src"
BUNDLE_DIR="$REPO_ROOT/internal/tools/bundle/unix"
E2VER="1.47.4"
OS_NAME="$(uname -s)"

rm -rf "$BUNDLE_DIR"
mkdir -p "$SRC_ROOT" "$BUNDLE_DIR"
cd "$SRC_ROOT"

if [ ! -f "e2fsprogs-$E2VER.tar.gz" ]; then
    echo "==> Downloading e2fsprogs $E2VER ..."
    curl -fsSL "https://mirrors.edge.kernel.org/pub/linux/kernel/people/tytso/e2fsprogs/v$E2VER/e2fsprogs-$E2VER.tar.gz" -o "e2fsprogs-$E2VER.tar.gz" \
        || curl -fsSL -L "https://downloads.sourceforge.net/project/e2fsprogs/e2fsprogs/v$E2VER/e2fsprogs-$E2VER.tar.gz" -o "e2fsprogs-$E2VER.tar.gz"
fi

rm -rf "e2fsprogs-$E2VER"
tar -xzf "e2fsprogs-$E2VER.tar.gz"
cd "e2fsprogs-$E2VER"

echo "==> Applying PiWinShrink ?offset= safety patches (resize/main.c & e2fsck/journal.c) ..."
python3 - <<'PY'
from pathlib import Path

p_resize = Path("resize/main.c")
src_r = p_resize.read_text(encoding="utf-8")
old_r = "if (!S_ISREG(st_buf.st_mode )) {"
old_r2 = "if (!S_ISREG(st_buf.st_mode)) {"
new_r = 'if ((io_options && strstr(io_options, "offset=")) || !S_ISREG(st_buf.st_mode)) {'
if old_r in src_r:
    src_r = src_r.replace(old_r, new_r, 1)
elif old_r2 in src_r:
    src_r = src_r.replace(old_r2, new_r, 1)
else:
    raise SystemExit("ERROR: Could not locate S_ISREG target in resize/main.c")
p_resize.write_text(src_r, encoding="utf-8")

p_journal = Path("e2fsck/journal.c")
src_j = p_journal.read_text(encoding="utf-8")
old_j = "retval = ext2fs_open(ctx->filesystem_name, ctx->openfs_flags,"
new_j = "retval = ext2fs_open2(ctx->filesystem_name, ctx->io_options, ctx->openfs_flags,"
if old_j not in src_j:
    raise SystemExit("ERROR: Could not locate ext2fs_open target in e2fsck/journal.c")
p_journal.write_text(src_j.replace(old_j, new_j, 1), encoding="utf-8")
print("Verified patches applied to resize/main.c and e2fsck/journal.c")
PY

mkdir -p build && cd build

EXTRA_CFLAGS="-O2"
if [ "$OS_NAME" = "Darwin" ]; then
    EXTRA_CFLAGS="-O2 -D_DARWIN_C_SOURCE -Wno-deprecated-declarations"
fi

../configure \
    "MKDIR_P=mkdir -p" \
    --enable-libuuid \
    --enable-libblkid \
    --disable-elf-shlibs \
    --disable-bsd-shlibs \
    --disable-nls \
    --disable-uuidd \
    --disable-fsck \
    --disable-e2initrd-helper \
    --disable-fuse2fs \
    --disable-defrag \
    --disable-tls \
    --without-libarchive \
    --without-crond-dir \
    --without-systemd-unit-dir \
    --without-udev-rules-dir \
    CFLAGS="$EXTRA_CFLAGS"

CORES="$(getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)"

# Build generated headers/error tables sequentially first to avoid parallel make races
make subs
make -j"$CORES" libs
make -j"$CORES" -C e2fsck e2fsck
make -j"$CORES" -C resize resize2fs
make -j"$CORES" -C debugfs debugfs
make -j"$CORES" -C misc tune2fs mke2fs

echo "==> Compiling standalone zerofree against static libext2fs ..."
cc $EXTRA_CFLAGS -I./lib -I../lib "$SCRIPT_DIR/zerofree.c" \
    ./lib/libsupport.a ./lib/libext2fs.a ./lib/libe2p.a ./lib/libblkid.a ./lib/libuuid.a ./lib/libcom_err.a -lpthread \
    -o zerofree

for bin in e2fsck/e2fsck resize/resize2fs debugfs/debugfs misc/tune2fs misc/mke2fs zerofree; do
    name="$(basename "$bin")"
    cp -f "$bin" "$BUNDLE_DIR/$name"
    if [ "$OS_NAME" = "Darwin" ]; then
        strip -x "$BUNDLE_DIR/$name" 2>/dev/null || true
        codesign --force --sign - "$BUNDLE_DIR/$name" 2>/dev/null || true
    else
        strip "$BUNDLE_DIR/$name" 2>/dev/null || true
    fi
done

cp -f ./misc/mke2fs.conf "$BUNDLE_DIR/mke2fs.conf" 2>/dev/null || cp -f ../misc/mke2fs.conf.in "$BUNDLE_DIR/mke2fs.conf"

# Bundle system xz on Linux; on macOS avoid copying Homebrew xz with external dylib paths
if [ "$OS_NAME" != "Darwin" ] && command -v xz >/dev/null 2>&1; then
    cp -f "$(command -v xz)" "$BUNDLE_DIR/xz"
fi

cd "$REPO_ROOT"
go run ./scripts/pack_bundle.go unix
echo "==> Standalone Unix e2fsprogs $E2VER bundle created successfully!"
