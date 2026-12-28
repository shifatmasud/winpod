# WinPod one-line installer (no admin, no Mark-of-the-Web).
# Usage: irm https://winpod.starfall.page/install.ps1 | iex
# Downloads the pinned release, verifies SHA-256, installs to
# %LOCALAPPDATA%\WinPod and adds it to the user PATH.
$ErrorActionPreference = 'Stop'

$version = '0.2.0'
$isArm64 = $env:PROCESSOR_ARCHITECTURE -eq 'ARM64' -or $env:PROCESSOR_ARCHITEW6432 -eq 'ARM64'

if ($isArm64) {
  $asset    = 'winpod-windows-arm64.exe'
  $expected = 'e705669f1ea896065362b4a05083b1967dd6ab5887569842f94517a9c4ebe663'
} else {
  $asset    = 'winpod-windows-amd64.exe'
  $expected = 'e7dd65f14e1674ca5a29adf5b813badf8a4b2536f5409ac9856651e0ea08b605'
}

$url        = "https://github.com/shifatmasud/winpod/releases/download/v$version/$asset"
$installDir = Join-Path $env:LOCALAPPDATA 'WinPod'
$target     = Join-Path $installDir 'winpod.exe'
$tmp        = Join-Path ([IO.Path]::GetTempPath()) "winpod-$version.exe"

Write-Host "Downloading WinPod v$version ($asset)..."
Invoke-WebRequest -Uri $url -OutFile $tmp -UseBasicParsing

$actual = (Get-FileHash $tmp -Algorithm SHA256).Hash.ToLowerInvariant()
if ($actual -ne $expected) {
  Remove-Item $tmp -Force -ErrorAction SilentlyContinue
  throw "Checksum mismatch. Expected $expected, got $actual. Aborting."
}

New-Item -ItemType Directory -Force -Path $installDir | Out-Null
Move-Item $tmp $target -Force

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($userPath -split ';') -notcontains $installDir) {
  [Environment]::SetEnvironmentVariable('Path', "$userPath;$installDir", 'User')
  $env:Path = "$env:Path;$installDir"
}

Write-Host "WinPod v$version installed to $target"
Write-Host "Run 'winpod' to pair this PC (open a new terminal if PATH is stale)."
