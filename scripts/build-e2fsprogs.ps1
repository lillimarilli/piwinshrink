$ErrorActionPreference = "Stop"

$RepoRoot = Split-Path -Parent $PSScriptRoot
$BuildRoot = Join-Path $RepoRoot ".build\cygwin-toolchain"
$SrcRoot = Join-Path $RepoRoot ".build\src"
$BundleDir = Join-Path $RepoRoot "internal\tools\bundle\win64"

New-Item -ItemType Directory -Force -Path $BuildRoot, $SrcRoot, $BundleDir | Out-Null

$SetupExe = Join-Path $BuildRoot "setup-x86_64.exe"
if (-not (Test-Path $SetupExe)) {
    Write-Host "==> Lade offiziellen Cygwin Portable Installer herunter..."
    Invoke-WebRequest -Uri "https://cygwin.com/setup-x86_64.exe" -OutFile $SetupExe -UseBasicParsing
}

$CygwinRoot = Join-Path $BuildRoot "root"
$CygwinPkgCache = Join-Path $BuildRoot "pkgcache"
New-Item -ItemType Directory -Force -Path $CygwinRoot, $CygwinPkgCache | Out-Null

$GccExe = Join-Path $CygwinRoot "bin\gcc.exe"
if (-not (Test-Path $GccExe)) {
    Write-Host "==> Installiere isolierte Cygwin Build-Toolchain (ohne Admin-Rechte)..."
    $Packages = "gcc-core,make,patch,pkg-config,diffutils,binutils,xz,tar,gzip,autoconf,automake"
    $ArgList = @(
        "-q", "-B", "-n", "-N", "-d", "-O", "--no-write-registry",
        "-R", $CygwinRoot,
        "-l", $CygwinPkgCache,
        "-s", "https://mirrors.kernel.org/sourceware/cygwin/",
        "-P", $Packages
    )
    $proc = Start-Process -FilePath $SetupExe -ArgumentList $ArgList -Wait -PassThru -NoNewWindow
    if ($proc.ExitCode -ne 0) {
        throw "Cygwin setup fehlgeschlagen mit Exit-Code $($proc.ExitCode)"
    }
}

$E2Ver = "1.47.2"
$Tarball = Join-Path $SrcRoot "e2fsprogs-$E2Ver.tar.gz"
if (-not (Test-Path $Tarball)) {
    Write-Host "==> Lade e2fsprogs $E2Ver Quellcode herunter..."
    Invoke-WebRequest -Uri "https://mirrors.edge.kernel.org/pub/linux/kernel/people/tytso/e2fsprogs/v$E2Ver/e2fsprogs-$E2Ver.tar.gz" -OutFile $Tarball -UseBasicParsing
}

$BashExe = Join-Path $CygwinRoot "bin\bash.exe"
$ZerofreeSrcWin = Join-Path $PSScriptRoot "zerofree.c"

$BuildSh = @'
set -euo pipefail
export PATH="/usr/bin:/bin:/usr/sbin:/sbin"
export LC_ALL=C

SRC_ROOT="$1"
BUNDLE_DIR="$2"
ZEROFREE_SRC="$3"
E2VER="$4"

cd "$SRC_ROOT"
rm -rf "e2fsprogs-$E2VER"
tar -xzf "e2fsprogs-$E2VER.tar.gz"
cd "e2fsprogs-$E2VER"

echo "==> Patche resize/main.c gegen vorzeitiges ftruncate bei ?offset= ..."
python3 - <<'PY' || true
PY

# Sauberer C-Patch direkt in resize/main.c:
# Wenn io_options "offset=" enthaelt, darf resize2fs niemals die Container-Datei auf new_size*blocksize kuerzen!
awk '
/if \(!S_ISREG\(st_buf\.st_mode ?\)\)/ {
    print "	if ((io_options && strstr(io_options, \"offset=\")) || !S_ISREG(st_buf.st_mode)) {"
    next
}
{ print }
' resize/main.c > resize/main.c.patched
mv resize/main.c.patched resize/main.c

grep -n 'strstr(io_options, "offset=")' resize/main.c

echo "==> Patche e2fsck/journal.c (ext2fs_open2 mit ctx->io_options beim Re-Open nach Journal-Recovery) ..."
awk '
/retval = ext2fs_open\(ctx->filesystem_name, ctx->openfs_flags,/ {
    print "	retval = ext2fs_open2(ctx->filesystem_name, ctx->io_options, ctx->openfs_flags,"
    next
}
{ print }
' e2fsck/journal.c > e2fsck/journal.c.patched
mv e2fsck/journal.c.patched e2fsck/journal.c

grep -n 'ext2fs_open2(ctx->filesystem_name, ctx->io_options' e2fsck/journal.c

echo "==> Patche lib/ext2fs/getsize.c (#include <io.h> fuer 64-bit _get_osfhandle unter GCC 14) ..."
awk '
/#include "winioctl\.h"/ {
    print
    print "#include <io.h>"
    next
}
{ print }
' lib/ext2fs/getsize.c > lib/ext2fs/getsize.c.patched
mv lib/ext2fs/getsize.c.patched lib/ext2fs/getsize.c

echo "==> Konfiguriere e2fsprogs $E2VER (statische interne Libs)..."
mkdir -p build
cd build
../configure \
    --enable-libuuid \
    --enable-libblkid \
    --disable-elf-shlibs \
    --disable-bsd-shlibs \
    --disable-nls \
    --disable-uuidd \
    --disable-fuse2fs \
    --disable-defrag \
    --disable-tls \
    CFLAGS="-O2"

echo "==> Kompiliere e2fsprogs $E2VER ..."
make -j$(nproc) libs
make -j$(nproc) -C e2fsck e2fsck
make -j$(nproc) -C resize resize2fs
make -j$(nproc) -C debugfs debugfs
make -j$(nproc) -C misc tune2fs mke2fs dumpe2fs

echo "==> Kompiliere zerofree.exe gegen statische libext2fs ..."
gcc -O2 -I./lib -I../lib "$ZEROFREE_SRC" \
    ./lib/libext2fs.a ./lib/libcom_err.a \
    -o zerofree.exe

echo "==> Strippe und kopiere Binaries ins Bundle-Verzeichnis ..."
for bin in e2fsck/e2fsck.exe resize/resize2fs.exe debugfs/debugfs.exe misc/tune2fs.exe misc/mke2fs.exe zerofree.exe; do
    strip -s "$bin"
    cp -f "$bin" "$BUNDLE_DIR/"
done

cp -f ../misc/mke2fs.conf.in "$BUNDLE_DIR/mke2fs.conf" || cp -f ./misc/mke2fs.conf "$BUNDLE_DIR/mke2fs.conf"
cp -f /bin/xz.exe "$BUNDLE_DIR/xz.exe"
cp -f /bin/cygwin1.dll "$BUNDLE_DIR/cygwin1.dll"

# Kopiere alle von den .exe benoetigten cyg*.dll automatisch mit
for exe in "$BUNDLE_DIR"/*.exe; do
    cygcheck "$exe" | tr -d '\r' | grep -i '\\bin\\cyg' | awk '{print $1}' | while read -r winpath; do
        posixpath=$(cygpath -u "$winpath")
        cp -uf "$posixpath" "$BUNDLE_DIR/"
    done
done

ls -lh "$BUNDLE_DIR"
'@

$BuildShFile = Join-Path $SrcRoot "do_build.sh"
[System.IO.File]::WriteAllText($BuildShFile, ($BuildSh -replace "`r`n", "`n"))

& $BashExe -lc "bash `"$(& (Join-Path $CygwinRoot 'bin\cygpath.exe') -u $BuildShFile)`" `"$(& (Join-Path $CygwinRoot 'bin\cygpath.exe') -u $SrcRoot)`" `"$(& (Join-Path $CygwinRoot 'bin\cygpath.exe') -u $BundleDir)`" `"$(& (Join-Path $CygwinRoot 'bin\cygpath.exe') -u $ZerofreeSrcWin)`" `"$E2Ver`""
if ($LASTEXITCODE -ne 0) {
    throw "Kompilierung von e2fsprogs $E2Ver fehlgeschlagen mit Exit-Code $LASTEXITCODE"
}

Write-Host "==> e2fsprogs $E2Ver erfolgreich gebaut nach $BundleDir!"
