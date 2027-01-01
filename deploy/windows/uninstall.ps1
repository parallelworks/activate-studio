# Remove ACTIVATE Studio as install.ps1 installed it: the app's folder (the one
# this script is in), its Start menu shortcut, its entry in Settings, Apps and
# its background server, stopped and no longer started at login.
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

# A program running from the folder holds its files: the window, the
# background server, and the server or semantic map started from it by hand.
# Only those are asked, by their path, since a window running from another
# -Dest's folder does not hold this one's. CIM gives another user's program
# no path (to an administrator, the path of their own copy, in their
# profile), where reading it from Get-Process stops with "Access is denied".
$Exe = Join-Path $Dir "$Name.exe"
function FromFolder {
  @(Get-CimInstance Win32_Process -ErrorAction SilentlyContinue | Where-Object {
      $_.ExecutablePath -and $_.ExecutablePath.StartsWith($Dir + '\', [StringComparison]::OrdinalIgnoreCase)
    })
}
function IsBackground($P) { $P.Name -eq "$Name.exe" -and $P.CommandLine -match '--background' }
# An open window is the person's to close.
if (@(FromFolder | Where-Object { $_.Name -eq "$Name.exe" -and -not (IsBackground $_) }).Count -gt 0) {
  throw "$Name is open from $Dir. Close it, then uninstall again."
}
if (-not $Quiet) {
  $what = "This removes $Name from`n  $Dir"
  if ($Purge) { $what += "`nand its index, settings and logs in`n  $Data" } else { $what += "`nand keeps its index, settings and logs in`n  $Data" }
  $answer = Read-Host "$what`nYour documents are not touched. Continue? [y/N]"
  if ($answer -notmatch '^(y|yes)$') { Write-Host 'Nothing removed.'; exit 0 }
}
# The background server stops (--stop waits for it to end), and any other copy
# of it from this folder, for another data folder, ends with its server.
if (@(FromFolder | Where-Object { IsBackground $_ }).Count -gt 0) {
  Start-Process -FilePath $Exe -ArgumentList '--stop' -Wait -WindowStyle Hidden
  foreach ($p in @(FromFolder | Where-Object { IsBackground $_ })) { Stop-Process -Id $p.ProcessId -Force -ErrorAction SilentlyContinue }
}
for ($i = 0; $i -lt 40 -and @(FromFolder | Where-Object { $_.Name -eq 'studio-server.exe' }).Count -gt 0; $i++) { Start-Sleep -Milliseconds 250 }
$running = FromFolder
if ($running) {
  throw "A program from $Dir is running ($(($running | ForEach-Object { $_.Name }) -join ', ')). Close it, then uninstall again."
}

$lnk = Join-Path ([Environment]::GetFolderPath('Programs')) "$Name.lnk"
if (Test-Path -LiteralPath $lnk) { Remove-Item -LiteralPath $lnk -Force }
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\ActivateStudio'
if (Test-Path $key) { Remove-Item -Path $key -Recurse -Force }
# Started at login no more: the Run key's entry, when it is this copy's.
$run = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$atLogin = (Get-ItemProperty -Path $run -Name $Name -ErrorAction SilentlyContinue).$Name
if ($atLogin -and $atLogin.IndexOf($Exe, [StringComparison]::OrdinalIgnoreCase) -ge 0) { Remove-ItemProperty -Path $run -Name $Name -Force }
# Out of the folder before it goes.
Set-Location -LiteralPath $env:TEMP
Remove-Item -LiteralPath $Dir -Recurse -Force
if ($Purge -and (Test-Path -LiteralPath $Data)) { Remove-Item -LiteralPath $Data -Recurse -Force }
Write-Host "$Name is removed."
