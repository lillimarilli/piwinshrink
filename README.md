<div align="center">
  <img src="docs/logo.png" alt="PiWinShrink Logo" width="96" height="96" />
  <h1>PiWinShrink</h1>
  <p><strong>Raspberry Pi Imager &bull; Native PiShrink (No WSL Needed) &bull; SD Card Backup &bull; OS Customisation &bull; Built-in SSH Terminal</strong></p>
  <p>Cross-platform standalone desktop &amp; CLI suite for <strong>Windows</strong>, <strong>Linux (amd64 / arm64)</strong>, and <strong>macOS (Apple Silicon / Intel)</strong></p>
  <p>
    <strong>🇬🇧 English</strong> &nbsp;|&nbsp; <a href="README.de.md">🇩🇪 Deutsch (German Documentation)</a>
  </p>
</div>

---

## Prebuilt Downloads (GitHub Releases)

Every push or release tag automatically compiles and publishes ready-to-run binaries via GitHub Actions under **[Latest Releases](https://github.com/lillimarilli/piwinshrink/releases/latest)**:

| Operating System | Architecture | Edition | Direct Download |
| :--- | :--- | :--- | :--- |
| **Windows 10 / 11** | `x86_64` (`amd64`) | **Desktop GUI + Dual CLI** *(100% Standalone with embedded `e2fsprogs`, `zerofree`, `xz`)* | [**PiWinShrink-Windows-amd64.exe**](https://github.com/lillimarilli/piwinshrink/releases/latest/download/PiWinShrink-Windows-amd64.exe) |
| **Windows 10 / 11** | `x86_64` (`amd64`) | Command Line (CLI) | [`piwinshrink-cli-windows-amd64.exe`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-windows-amd64.exe) |
| **Linux** | `x86_64` (`amd64`) | **Desktop GUI** *(GTK3 / WebKit2GTK + embedded `e2fsprogs`)* | [**PiWinShrink-Linux-amd64**](https://github.com/lillimarilli/piwinshrink/releases/latest/download/PiWinShrink-Linux-amd64) |
| **Linux** | `x86_64` (`amd64`) | Command Line (CLI) | [`piwinshrink-cli-linux-amd64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-linux-amd64) |
| **Linux (Raspberry Pi / ARM)** | `ARM64` (`aarch64`) | Command Line (CLI) | [`piwinshrink-cli-linux-arm64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-linux-arm64) |
| **macOS (Apple Silicon M1–M4)** | `arm64` | **Desktop App (`PiWinShrink.app`)** | [**PiWinShrink-macOS-arm64.zip**](https://github.com/lillimarilli/piwinshrink/releases/latest/download/PiWinShrink-macOS-arm64.zip) |
| **macOS (Apple Silicon M1–M4)** | `arm64` | Command Line (CLI) | [`piwinshrink-cli-darwin-arm64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-darwin-arm64) |
| **macOS (Intel)** | `x86_64` (`amd64`) | Command Line (CLI) | [`piwinshrink-cli-darwin-amd64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-darwin-amd64) |
| **Checksums** | All Platforms | SHA-256 hashes of all release binaries | [`SHA256SUMS.txt`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/SHA256SUMS.txt) |

---

## Key Features

- **100% Standalone on Windows (Zero WSL2 / Docker / Cygwin required):** Ships with an embedded, offset-patched `e2fsprogs 1.47.2` (`e2fsck`, `resize2fs`, `debugfs`), `zerofree`, and `xz` inside a single `.exe`.
- **Bilingual Flat UI (`EN | DE`):** Clean, borderless Light Flat square-tile interface with a fixed `100vh` viewport (no outer window scrollbars) and instant 1-click **English / German** switching.
- **4-Layer Hardware SD Card Safety Guard:** Blocks internal NVMe/SATA system drives as well as external USB/Thunderbolt HDDs & SSDs across Windows, Linux, and macOS (`RemovableMedia` verification + media-type filtering + `<= 2 TiB` SDXC ceiling).
- **Official Raspberry Pi OS Live Catalog & Headless Customisation:** Fetches `os_list_imagingutility_v4.json`, caches downloads with SHA-256 verification, and preconfigures Hostname, User (`$5$` SHA-256 crypt), Wi-Fi, Locale, Interfaces (`I2C`/`SPI`/`1-Wire`/`UART`), and SSH keys for **Debian Trixie (`cloudinit-rpi`)**, **Ubuntu (`cloudinit`)**, and **Debian Bookworm (`firstrun.sh`)**.
- **Built-in Ed25519 SSH Key Generator & `xterm-256color` Terminal:** Generate SSH keys with one click and connect directly to your Raspberry Pi (`raspi-config`, `htop`, `nano`) with editable portable profiles stored in `piwinshrink-hosts.json` next to the executable.
- **Pre-Flight Disk Space Estimation:** Automatically verifies free host disk space and SD capacity before downloading, reading SD backups (*Smart-Read*), or shrinking/decompressing images.

---

## Screenshots

### Bilingual Desktop UI (`EN | DE` Switcher) — Write Image & Official OS Catalog
![English UI Overview](docs/screenshots/00-en-imager-overview.png)

### Shrink Image (Native PiShrink without WSL + Multi-Core Zstd / XZ / Gzip)
![Shrink Image Preview](docs/screenshots/02-image-verkleinern.png)

### Read-Only SD Card Backup (*Smart-Read* + Instant Shrink)
![SD Card Backup](docs/screenshots/03-sd-karte-sichern.png)

### Headless OS Customisation & 1-Click Ed25519 SSH Key Generator
![OS Customisation](docs/screenshots/04-os-customisation.jpg)

### Integrated `xterm-256color` SSH Terminal & Portable Connection Manager
![Built-in SSH Terminal](docs/screenshots/05-ssh-terminal.png)

---

## Command-Line Usage (PiShrink-Compatible CLI)

```bash
# Shrink an image to minimum size, clean logs/APT cache, and compress with multi-core Zstd:
piwinshrink-cli -Z -p backup.img backup-shrunk.img

# Shrink directly In-Place (requires almost zero extra disk space):
piwinshrink-cli -p backup.img

# Decompress a .img.xz / .img.gz / .img.zst archive, shrink it, and recompress as .xz:
piwinshrink-cli -z -p raspios-trixie.img.xz raspios-mini.img
```

Supported flags:
- `-s` : Skip auto-expanding root filesystem on first boot
- `-p` : Purge logs, APT package caches, and `/tmp`
- `-a` : Anonymize image (clear shell history & regenerate SSH host keys)
- `-n` : Skip `zerofree` pass
- `-r` : Force advanced `e2fsck` filesystem repair
- `-Z` / `-z` / `-g` : Compress shrunk image with **Zstd** (`-Z`), **XZ** (`-z`), or **Gzip** (`-g`)

---

## Building from Source

### 1. Windows (Desktop GUI + CLI with embedded `e2fsprogs`)
```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

### 2. Cross-Compile All 5 Platform CLIs from Windows
Builds standalone CLI binaries for Windows, Linux (`amd64` & `arm64`), and macOS (`amd64` & `arm64`) into `dist\`:
```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build-cross-cli.ps1
```

### 3. Native Linux & macOS Build (Desktop GUI + CLI)
```bash
# Ubuntu / Debian prerequisites:
sudo apt update && sudo apt install -y build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev e2fsprogs xz-utils

# macOS prerequisites:
xcode-select --install && brew install e2fsprogs xz

# Optional: Build and embed patched standalone e2fsprogs 1.47.2 bundle:
./scripts/build-e2fsprogs.sh

# Build CLI + Wails Desktop GUI (creates PiWinShrink.app on macOS):
./scripts/build.sh
```

---

## License & Third-Party Notices

See [`THIRD_PARTY_NOTICES.txt`](THIRD_PARTY_NOTICES.txt) for license details covering bundled `e2fsprogs` (GPLv2), `XZ Utils` (0BSD), `Wails v2` (MIT), and `xterm.js` (MIT).
