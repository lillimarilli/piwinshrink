<div align="center">
  <img src="docs/logo.png" alt="PiWinShrink Logo" width="96" height="96" />
  <h1>PiWinShrink</h1>
  <p><strong>Raspberry Pi Imager &bull; PiShrink (ohne WSL) &bull; SD-Karten-Backup &bull; OS-Customisation &bull; SSH-Terminal</strong></p>
  <p>Plattformübergreifende Standalone-Suite für <strong>Windows</strong>, <strong>Linux (amd64 / arm64)</strong> und <strong>macOS (Apple Silicon / Intel)</strong></p>
  <p>
    <a href="README.md">🇬🇧 English Documentation</a> &nbsp;|&nbsp; <strong>🇩🇪 Deutsch</strong>
  </p>
</div>

---

## Downloads (Vorkompilierte Versionen)

Bei jedem Push oder Release-Tag auf GitHub baut GitHub Actions ([`.github/workflows/build.yml`](.github/workflows/build.yml)) automatisch alle Binaries und veröffentlicht sie unter **[GitHub Releases (Latest)](https://github.com/lillimarilli/piwinshrink/releases/latest)**:

| Betriebssystem | Architektur | Variante | Direkter Download-Link |
| :--- | :--- | :--- | :--- |
| **Windows 10 / 11** | `x86_64` (`amd64`) | **Desktop-GUI + Dual-CLI** *(100 % Standalone inkl. `e2fsprogs`, `zerofree`, `xz`)* | [**PiWinShrink-Windows-amd64.exe**](https://github.com/lillimarilli/piwinshrink/releases/latest/download/PiWinShrink-Windows-amd64.exe) |
| **Windows 10 / 11** | `x86_64` (`amd64`) | Kommandozeile (CLI) | [`piwinshrink-cli-windows-amd64.exe`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-windows-amd64.exe) |
| **Linux** | `x86_64` (`amd64`) | **Desktop-GUI** *(GTK3 / WebKit2GTK + eingebettetes `e2fsprogs`)* | [**PiWinShrink-Linux-amd64**](https://github.com/lillimarilli/piwinshrink/releases/latest/download/PiWinShrink-Linux-amd64) |
| **Linux** | `x86_64` (`amd64`) | Kommandozeile (CLI) | [`piwinshrink-cli-linux-amd64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-linux-amd64) |
| **Linux (Raspberry Pi / ARM)** | `ARM64` (`aarch64`) | Kommandozeile (CLI) | [`piwinshrink-cli-linux-arm64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-linux-arm64) |
| **macOS (Apple Silicon M1–M4)** | `arm64` | **Desktop-App (`PiWinShrink.app`)** | [**PiWinShrink-macOS-arm64.zip**](https://github.com/lillimarilli/piwinshrink/releases/latest/download/PiWinShrink-macOS-arm64.zip) |
| **macOS (Apple Silicon M1–M4)** | `arm64` | Kommandozeile (CLI) | [`piwinshrink-cli-darwin-arm64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-darwin-arm64) |
| **macOS (Intel)** | `x86_64` (`amd64`) | Kommandozeile (CLI) | [`piwinshrink-cli-darwin-amd64`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/piwinshrink-cli-darwin-amd64) |
| **Prüfsummen** | Alle Plattformen | SHA-256 Hashes aller Dateien | [`SHA256SUMS.txt`](https://github.com/lillimarilli/piwinshrink/releases/latest/download/SHA256SUMS.txt) |

---

## Screenshots

### 1. Image schreiben (Offizieller Raspberry Pi OS Katalog & SD-Schutz, `DE | EN` umschaltbar)
Live-Abruf des offiziellen Raspberry-Pi-OS-Katalogs (`os_list_imagingutility_v4.json`), lokaler Image-Flash (`.img`, `.zst`, `.xz`, `.gz`), Kapazitätsprüfung für Download-Laufwerk & SD-Karte sowie SHA-256-Verifikation:

![1. Image schreiben](docs/screenshots/01-image-schreiben.jpg)

### 2. Image verkleinern (PiShrink ohne WSL / Linux-VM)
Verkleinert Raspberry Pi Images (Bookworm, Trixie, Ubuntu – MBR & GPT) inkl. Journal-Recovery, `PARTUUID`-Erhalt, Auto-Expand beim ersten Booten, `zerofree` und Multi-Core-Komprimierung (`Zstd`, `XZ`, `Gzip`):

![2. Image verkleinern](docs/screenshots/02-image-verkleinern.png)

### 3. SD-Karte sichern & sofort verkleinern (Smart-Read Backup)
Liest eine physische SD-Karte per *Smart-Read* nur bis zum Ende der letzten Partition aus, prüft vorab den freien Festplattenspeicher und schrumpft + komprimiert das Backup in einem Durchgang:

![3. SD-Karte sichern](docs/screenshots/03-sd-karte-sichern.png)

### 4. OS Customisation & integrierter Ed25519 SSH-Key-Generator
Voreinstellung von Hostname, Benutzer & `$5$`-SHA-256-Passwort, WLAN (SSID/WPA/RegDom), Zeitzone, Tastaturlayout, Schnittstellen (`I2C`, `SPI`, `1-Wire`, `Serial`) sowie 1-Klick-SSH-Key-Generierung – kompatibel mit **Debian Trixie (`cloudinit-rpi`)**, **Ubuntu (`cloudinit`)** und **Debian Bookworm (`firstrun.sh`)**:

![4. OS Customisation](docs/screenshots/04-os-customisation.jpg)

### 5. Integriertes SSH-Terminal (`xterm-256color`) & portable Zugangsverwaltung
Direkter SSH-Login zum Raspberry Pi per Passwort oder Ed25519-Key inkl. Vollbild-PTY-Unterstützung (`raspi-config`, `htop`, `nano`). Zugänge werden portabel in `piwinshrink-hosts.json` im Programmverzeichnis gespeichert und können jederzeit editiert oder gelöscht werden:

![5. SSH Terminal](docs/screenshots/05-ssh-terminal.png)

---

## Highlights & Sicherheitsarchitektur

- **100 % Standalone unter Windows (kein WSL2, kein Docker, kein Cygwin nötig):** Gepatchtes `e2fsprogs 1.47.2` (inkl. `?offset=`-Truncate-Schutz und Journal-Reopen-Fix), `zerofree` und `xz` sind direkt in die `.exe` eingebettet.
- **Zweisprachige Oberfläche (`DE | EN`):** Automatische Erkennung der Systemsprache beim ersten Start plus direkter `DE | EN`-Umschalter oben rechts in der App-Kopfzeile.
- **Strikte 4-Stufen-SD-Karten-Sicherung (Festplattenschutz):** Interne Systemlaufwerke (NVMe/SATA) sowie externe USB-/Thunderbolt-Festplatten und SSDs werden auf Kernel-/Hardware-Ebene blockiert (`RemovableMedia`-Prüfung + Ausschluss von `Fixed Disk`/`HDD`/`SSD` + `<= 2 TiB` SDXC-Obergrenze).
- **Vorab-Speicherplatzprüfung in allen Modi:** Prüft vorab freien Speicher beim OS-Download, beim Auslesen von SD-Karten (*Smart-Read*) sowie beim Verkleinern/Entpacken von Images (inkl. Hinweis auf den platzsparenden *In-Place*-Modus).
- **Helles Flat-Design ohne Scroll-Chaos:** Klare, randlose Kachel-Oberfläche mit festem `100vh`-Fensterlayout – gescrollt wird ausschließlich innerhalb variabler Listen-Kacheln.

---

## Kommandozeile (PiShrink-kompatibles CLI)

```bash
# Image auf minimale Größe schrumpfen und mit Multi-Core Zstd komprimieren:
piwinshrink-cli -Z -p -a backup.img backup-shrunk.img

# Direkt In-Place verkleinern (benötigt kaum zusätzlichen Festplattenspeicher):
piwinshrink-cli -p backup.img

# Komprimiertes Image (.img.xz / .img.gz / .img.zst) einlesen, schrumpfen und als .xz speichern:
piwinshrink-cli -z -p raspios-bookworm.img.xz raspios-mini.img
```

---

## Selbst kompilieren

### 1. Windows (Desktop-GUI + CLI inkl. eingebettetem `e2fsprogs`)
```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

### 2. Cross-Compile aller 5 Plattform-CLIs unter Windows
```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build-cross-cli.ps1
```

### 3. Nativ unter Linux oder macOS (Desktop-GUI + CLI)
```bash
# Ubuntu / Debian Voraussetzungen:
sudo apt update && sudo apt install -y build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev e2fsprogs xz-utils

# macOS Voraussetzungen:
xcode-select --install && brew install e2fsprogs xz

# Optional: Gepatchtes e2fsprogs 1.47.2 als Standalone-Bundle einbetten:
./scripts/build-e2fsprogs.sh

# CLI + Wails Desktop-GUI (inkl. PiWinShrink.app unter macOS) bauen:
./scripts/build.sh
```

---

## Lizenz & Drittanbieter-Hinweise

Siehe [`THIRD_PARTY_NOTICES.txt`](THIRD_PARTY_NOTICES.txt) für Lizenzhinweise zu `e2fsprogs` (GPLv2), `XZ Utils` (0BSD), `Wails v2` (MIT) und `xterm.js` (MIT).
