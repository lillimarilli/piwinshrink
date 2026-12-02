#!/usr/bin/env bash
set -euo pipefail

# Native build script for Linux (amd64/arm64) and macOS (Intel/Apple Silicon):
# Builds both `dist/piwinshrink-cli` and the native Wails v2 Desktop GUI `dist/piwinshrink`!
#
# Prerequisites for Desktop GUI:
#   Ubuntu/Debian : sudo apt install -y build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev e2fsprogs xz-utils
#   macOS         : xcode-select --install && brew install e2fsprogs xz

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
DIST_DIR="$REPO_ROOT/dist"

cd "$REPO_ROOT"
mkdir -p "$DIST_DIR"

OS_NAME="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH_NAME="$(uname -m)"

echo "==> Building CLI ($OS_NAME/$ARCH_NAME) ..."
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$DIST_DIR/piwinshrink-cli" ./cmd/piwinshrink-cli

echo "==> Building Wails v2 Desktop GUI ($OS_NAME/$ARCH_NAME) ..."
GUI_TAGS="desktop,production"
if [ "$OS_NAME" = "linux" ] && pkg-config --exists webkit2gtk-4.1 2>/dev/null; then
    GUI_TAGS="desktop,production,webkit2_41"
fi

if [ "$OS_NAME" = "darwin" ]; then
    export CGO_CFLAGS="${CGO_CFLAGS:-} -mmacosx-version-min=11.0"
    export CGO_LDFLAGS="${CGO_LDFLAGS:-} -framework UniformTypeIdentifiers -mmacosx-version-min=11.0"
fi

CGO_ENABLED=1 go build -tags "$GUI_TAGS" -trimpath -ldflags "-s -w" -o "$DIST_DIR/piwinshrink" .

if [ "$OS_NAME" = "darwin" ]; then
    echo "==> Packaging macOS .app Bundle (PiWinShrink.app) ..."
    APP_DIR="$DIST_DIR/PiWinShrink.app/Contents"
    mkdir -p "$APP_DIR/MacOS" "$APP_DIR/Resources"
    cp -f "$DIST_DIR/piwinshrink" "$APP_DIR/MacOS/PiWinShrink"
    cp -f "$REPO_ROOT/build/windows/appicon.png" "$APP_DIR/Resources/icon.png" 2>/dev/null || true
    cat > "$APP_DIR/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleExecutable</key>
    <string>PiWinShrink</string>
    <key>CFBundleIdentifier</key>
    <string>com.piwinshrink.app</string>
    <key>CFBundleName</key>
    <string>PiWinShrink</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>CFBundleShortVersionString</key>
    <string>2.1.0</string>
    <key>NSHighResolutionCapable</key>
    <true/>
</dict>
</plist>
PLIST
    codesign --force --deep --sign - "$DIST_DIR/PiWinShrink.app" 2>/dev/null || true
    codesign --force --sign - "$DIST_DIR/piwinshrink-cli" 2>/dev/null || true
fi

ls -lh "$DIST_DIR"
echo "==> Build finished successfully!"
