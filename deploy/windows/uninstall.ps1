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
# The folder goes as a whole: only when it is the app's.
$manifest = $null
try { $manifest = Get-Content -Raw -LiteralPath (Join-Path $Dir 'manifest.json') | ConvertFrom-Json } catch { $manifest = $null }
if (-not (Test-Path -LiteralPath (Join-Path $Dir "$Name.exe")) -or -not $manifest -or $manifest.name -ne $Name) {
  throw "$Dir is not an installed $Name (no $Name.exe and manifest.json): nothing removed."
}

# A program running from the folder holds its files: the window, and the
# server or semantic map started from it by hand. Only those are asked, by
# their path, since a window running from another -Dest's folder does not hold
# this one's. The path is read in a try: reading it from another user's throws
# in Windows PowerShell, and this script stops on any error. A path that
# cannot be read is another user's, not this copy.
$running = Get-Process -ErrorAction SilentlyContinue | Where-Object {
  try { $_.Path -and $_.Path.StartsWith($Dir + '\', [StringComparison]::OrdinalIgnoreCase) } catch { $false }
}
if ($running) {
  throw "A program from $Dir is running. Close it, then uninstall again."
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
