# Remove ACTIVATE Studio as install.ps1 installed it: the app's folder (the one
# this script is in), its Start menu shortcut and its entry in Settings, Apps.
# The documents folder is never removed. The index, settings, logs and the
# window's own data (%LOCALAPPDATA%\ACTIVATE Studio) stay, unless -Purge.
#
#   powershell -ExecutionPolicy Bypass -File uninstall.ps1 [-Purge] [-Quiet]
param([switch]$Purge, [switch]$Quiet)
$ErrorActionPreference = 'Stop'
$Name = 'ACTIVATE Studio'
$Dir = $PSScriptRoot
$Data = Join-Path $env:LOCALAPPDATA $Name

$running = Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.Path -and $_.Path.StartsWith($Dir + '\', [StringComparison]::OrdinalIgnoreCase) }
if ($running) {
  throw "$Name is running. Close its window, then uninstall again."
}
if (-not $Quiet) {
  $what = "This removes $Name from`n  $Dir"
  if ($Purge) { $what += "`nand its index, settings and logs in`n  $Data" } else { $what += "`nand keeps its index, settings and logs in`n  $Data" }
  $answer = Read-Host "$what`nYour documents are not touched. Continue? [y/N]"
  if ($answer -notmatch '^(y|yes)$') { Write-Host 'Nothing removed.'; exit 0 }
}

$lnk = Join-Path ([Environment]::GetFolderPath('Programs')) "$Name.lnk"
if (Test-Path -LiteralPath $lnk) { Remove-Item -LiteralPath $lnk -Force }
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\ActivateStudio'
if (Test-Path $key) { Remove-Item -Path $key -Recurse -Force }
# Out of the folder before it goes.
Set-Location -LiteralPath $env:TEMP
Remove-Item -LiteralPath $Dir -Recurse -Force
if ($Purge -and (Test-Path -LiteralPath $Data)) { Remove-Item -LiteralPath $Data -Recurse -Force }
Write-Host "$Name is removed."
