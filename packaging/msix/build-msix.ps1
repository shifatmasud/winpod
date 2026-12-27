# Build a Microsoft Store MSIX package for WinPod (x64 or arm64).
#
# The Store re-signs MSIX packages after certification, so no purchased
# code-signing certificate is needed. The submission package is signed with
# a throwaway self-signed cert whose subject equals the Partner Center
# Publisher (CN=...) value; Microsoft replaces that signature.
#
# Required environment (from Partner Center > Product identity):
#   WINPOD_MSIX_IDENTITY_NAME   e.g. 12345ShifatMasud.WinPod
#   WINPOD_MSIX_PUBLISHER       e.g. CN=12345678-1234-1234-1234-123456789012
#   WINPOD_MSIX_PUBLISHER_DISPLAY  e.g. Shifat Masud
# Usage: .\build-msix.ps1 -Version 0.2.0 -Arch x64 [-ExePath .\winpod.exe]
param(
  [Parameter(Mandatory = $true)][string]$Version,
  [ValidateSet('x64', 'arm64')][string]$Arch = 'x64',
  [string]$ExePath = '.\winpod.exe',
  [string]$OutDir = '.\dist-msix'
)
$ErrorActionPreference = 'Stop'

foreach ($name in 'WINPOD_MSIX_IDENTITY_NAME', 'WINPOD_MSIX_PUBLISHER', 'WINPOD_MSIX_PUBLISHER_DISPLAY') {
  if (-not [Environment]::GetEnvironmentVariable($name)) {
    throw "$name is not set. Copy it from Partner Center > WinPod > Product management > Product identity."
  }
}
if (-not (Test-Path $ExePath)) { throw "ExePath not found: $ExePath" }

# Store versions are four-part and the fourth part must be 0.
$parts = $Version.TrimStart('v').Split('.')
while ($parts.Count -lt 3) { $parts += '0' }
$msixVersion = "$($parts[0]).$($parts[1]).$($parts[2]).0"

$stage = Join-Path $OutDir "stage-$Arch"
if (Test-Path $stage) { Remove-Item $stage -Recurse -Force }
New-Item -ItemType Directory -Force -Path $stage, (Join-Path $stage 'Assets') | Out-Null
Copy-Item $ExePath (Join-Path $stage 'winpod.exe')
Copy-Item (Join-Path $PSScriptRoot 'Assets\*.png') (Join-Path $stage 'Assets')

$manifest = Get-Content (Join-Path $PSScriptRoot 'AppxManifest.xml.in') -Raw
$manifest = $manifest.Replace('__IDENTITY_NAME__', $env:WINPOD_MSIX_IDENTITY_NAME)
$manifest = $manifest.Replace('__PUBLISHER__', $env:WINPOD_MSIX_PUBLISHER)
$manifest = $manifest.Replace('__PUBLISHER_DISPLAY__', $env:WINPOD_MSIX_PUBLISHER_DISPLAY)
$manifest = $manifest.Replace('__VERSION__', $msixVersion)
$manifest = $manifest.Replace('__ARCH__', $Arch)
Set-Content (Join-Path $stage 'AppxManifest.xml') $manifest -Encoding UTF8

# Locate makeappx/signtool from the Windows SDK (present on GitHub windows runners).
$sdkBin = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\10.*\x64' -Directory -ErrorAction SilentlyContinue |
  Sort-Object Name -Descending | Select-Object -First 1
if (-not $sdkBin) { throw 'Windows 10/11 SDK not found (makeappx.exe). Install the Windows SDK.' }
$makeappx = Join-Path $sdkBin.FullName 'makeappx.exe'
$signtool = Join-Path $sdkBin.FullName 'signtool.exe'

$msix = Join-Path $OutDir "WinPod-$msixVersion-$Arch.msix"
& $makeappx pack /d $stage /p $msix /o
if ($LASTEXITCODE -ne 0) { throw "makeappx failed ($LASTEXITCODE)" }

# Throwaway cert matching the Publisher subject; Store re-signs on publish.
$cert = New-SelfSignedCertificate -Type Custom -Subject $env:WINPOD_MSIX_PUBLISHER `
  -KeyUsage DigitalSignature -FriendlyName 'WinPod Store submission (throwaway)' `
  -CertStoreLocation 'Cert:\CurrentUser\My' `
  -TextExtension @('2.5.29.37={text}1.3.6.1.5.5.7.3.3', '2.5.29.19={text}')
$pfx = Join-Path $OutDir 'throwaway.pfx'
$pw = ConvertTo-SecureString ([guid]::NewGuid().ToString()) -AsPlainText -Force
Export-PfxCertificate -Cert $cert -FilePath $pfx -Password $pw | Out-Null
& $signtool sign /fd SHA256 /f $pfx /p ([Runtime.InteropServices.Marshal]::PtrToStringAuto(
    [Runtime.InteropServices.Marshal]::SecureStringToBSTR($pw))) $msix
if ($LASTEXITCODE -ne 0) { throw "signtool failed ($LASTEXITCODE)" }
Remove-Item $pfx -Force
Remove-Item "Cert:\CurrentUser\My\$($cert.Thumbprint)" -Force

Write-Host "Built $msix"
Write-Host 'Upload this .msix in Partner Center. Microsoft re-signs it after certification.'
