$ErrorActionPreference = "Stop"

$RepoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $RepoRoot

$Win64BundleDir = Join-Path $RepoRoot "internal\tools\bundle\win64"
if (-not (Test-Path (Join-Path $Win64BundleDir "resize2fs.exe"))) {
    Write-Host "==> Kompiliere zuerst eingebettetes e2fsprogs 1.47.2 Toolkit..."
    & (Join-Path $PSScriptRoot "build-e2fsprogs.ps1")
}

Write-Host "==> Packe eingebettetes Userspace-Toolkit (tools_win64.tar.zst)..."
go run .\scripts\pack_bundle.go
if ($LASTEXITCODE -ne 0) { throw "pack_bundle.go fehlgeschlagen" }

$IconFile = Join-Path $RepoRoot "build\windows\icon.ico"
$ManifestFile = Join-Path $RepoRoot "build\windows\wails.exe.manifest"
if ((Test-Path $IconFile) -and (Test-Path $ManifestFile)) {
    Write-Host "==> Kompiliere Windows PE-Ressourcen (Manifest ID 1 + App-Icon ID 3)..."
    go run .\scripts\gen_syso.go $ManifestFile $IconFile (Join-Path $RepoRoot "rsrc_windows_amd64.syso")
    if ($LASTEXITCODE -ne 0) { throw "gen_syso.go fehlgeschlagen" }
    Copy-Item -Force (Join-Path $RepoRoot "rsrc_windows_amd64.syso") (Join-Path $RepoRoot "cmd\piwinshrink-cli\rsrc_windows_amd64.syso")
}

$DistDir = Join-Path $RepoRoot "dist"
New-Item -ItemType Directory -Force -Path $DistDir | Out-Null

# Falls die alte .exe gerade geoeffnet ist, erlaubt Windows/NTFS ein Umbenennen nach .old!
$GuiExe = Join-Path $DistDir "piwinshrink.exe"
$OldExe = Join-Path $DistDir "piwinshrink.old.exe"
if (Test-Path $OldExe) { Remove-Item -Force $OldExe -ErrorAction SilentlyContinue }
if (Test-Path $GuiExe) {
    try {
        Remove-Item -Force $GuiExe -ErrorAction Stop
    } catch {
        Move-Item -Force $GuiExe $OldExe
    }
}

$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"

Write-Host "==> Kompiliere dist\piwinshrink-cli.exe (Konsolen-Version)..."
go build -trimpath -ldflags "-s -w" -o (Join-Path $DistDir "piwinshrink-cli.exe") .\cmd\piwinshrink-cli
if ($LASTEXITCODE -ne 0) { throw "Build von piwinshrink-cli.exe fehlgeschlagen" }

Write-Host "==> Kompiliere dist\piwinshrink.exe (Wails v2 Desktop-GUI + Dual-CLI)..."
go build -tags "desktop,production" -trimpath -ldflags "-s -w -H windowsgui" -o (Join-Path $DistDir "piwinshrink.exe") .
if ($LASTEXITCODE -ne 0) { throw "Build von piwinshrink.exe fehlgeschlagen" }

Copy-Item -Force (Join-Path $RepoRoot "THIRD_PARTY_NOTICES.txt") (Join-Path $DistDir "THIRD_PARTY_NOTICES.txt")

# Aktualisiere Windows Explorer Icon-Cache sofort ohne Neustart
Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public class IconCache {
    [DllImport("shell32.dll")]
    public static extern void SHChangeNotify(int wEventId, uint uFlags, IntPtr dwItem1, IntPtr dwItem2);
}
"@ -ErrorAction SilentlyContinue
[IconCache]::SHChangeNotify(0x08000000, 0, [IntPtr]::Zero, [IntPtr]::Zero)

Get-ChildItem $DistDir | Select-Object Name, @{Name="SizeMB";Expression={[math]::Round($_.Length / 1MB, 2)}}
Write-Host "==> Build erfolgreich abgeschlossen!"
