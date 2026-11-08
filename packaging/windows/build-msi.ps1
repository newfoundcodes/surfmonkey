<#
.SYNOPSIS
  Builds the Surfmonkey MSI with the WiX toolset (v5).
.PARAMETER Version
  Numeric version (x.y.z). Pre-release suffixes are stripped automatically.
.PARAMETER Arch
  x64 or arm64.
.PARAMETER BinDir
  Directory containing surfmonkey.exe.
.PARAMETER Output
  Output .msi path.
#>
param(
  [string]$Version = "0.0.0",
  [string]$Arch = "x64",
  [string]$BinDir = "dist\surfmonkey-windows-amd64",
  [string]$Output = "dist\Surfmonkey.msi"
)
$ErrorActionPreference = "Stop"
$numeric = ($Version -replace '^v', '') -replace '[-+].*$', ''
if ($numeric -notmatch '^\d+\.\d+\.\d+$') { $numeric = "0.0.0" }
if (-not (Get-Command wix -ErrorAction SilentlyContinue)) {
  dotnet tool install --global wix --version 5.0.2
  $env:PATH = "$env:PATH;$env:USERPROFILE\.dotnet\tools"
}
wix extension add --global WixToolset.Util.wixext/5.0.2
$configDir = Join-Path $PSScriptRoot "."
wix build -arch $Arch -ext WixToolset.Util.wixext -d "Version=$numeric" -d "BinDir=$BinDir" -d "ConfigDir=$configDir" -o $Output (Join-Path $PSScriptRoot "surfmonkey.wxs")
Write-Host "built $Output (version $numeric, $Arch)"
