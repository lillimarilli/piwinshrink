$ErrorActionPreference = "Stop"

$RepoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $RepoRoot

$DistDir = Join-Path $RepoRoot "dist"
New-Item -ItemType Directory -Force -Path $DistDir | Out-Null

$Targets = @(
    @{ GOOS = "windows"; GOARCH = "amd64"; Out = "piwinshrink-cli-windows-amd64.exe" },
    @{ GOOS = "linux";   GOARCH = "amd64"; Out = "piwinshrink-cli-linux-amd64" },
    @{ GOOS = "linux";   GOARCH = "arm64"; Out = "piwinshrink-cli-linux-arm64" },
    @{ GOOS = "darwin";  GOARCH = "amd64"; Out = "piwinshrink-cli-darwin-amd64" },
    @{ GOOS = "darwin";  GOARCH = "arm64"; Out = "piwinshrink-cli-darwin-arm64" }
)

foreach ($t in $Targets) {
    $env:CGO_ENABLED = "0"
    $env:GOOS = $t.GOOS
    $env:GOARCH = $t.GOARCH
    $outPath = Join-Path $DistDir $t.Out
    Write-Host "==> Cross-Compile $($t.GOOS)/$($t.GOARCH) -> $($t.Out) ..."
    go build -trimpath -ldflags "-s -w" -o $outPath .\cmd\piwinshrink-cli
    if ($LASTEXITCODE -ne 0) {
        throw "Cross-Compile fehlgeschlagen fuer $($t.GOOS)/$($t.GOARCH)"
    }
}

Remove-Item Env:\GOOS -ErrorAction SilentlyContinue
Remove-Item Env:\GOARCH -ErrorAction SilentlyContinue

Get-ChildItem $DistDir -Filter "piwinshrink-cli-*" | Select-Object Name, @{Name="SizeMB";Expression={[math]::Round($_.Length / 1MB, 2)}}
Write-Host "==> Alle 5 Plattform-CLIs erfolgreich in $DistDir erstellt!"
