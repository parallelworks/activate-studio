# Install ACTIVATE Studio for this user from the folder this script is in (the
# "ACTIVATE Studio" folder of activate-studio-windows-x64.zip), with no
# administrator rights: the folder is copied to
# %LOCALAPPDATA%\Programs\ACTIVATE Studio, with a Start menu shortcut and an
# entry in Settings, Apps, Installed apps that removes it (uninstall.ps1). A
# copy already there is replaced; the documents, index and settings, which live
# elsewhere (%LOCALAPPDATA%\ACTIVATE Studio), are kept. Then the app opens.
# One install per user: installing to another -Dest moves the shortcut and the
# Settings entry to that copy, and leaves the first one's folder in place. A
# window running from that first folder does not stop it, since only a program
# running from the folder being installed to holds its files.
#
#   powershell -ExecutionPolicy Bypass -File install.ps1 [-Dest FOLDER] [-NoLaunch]
param(
  [string]$Dest = (Join-Path $env:LOCALAPPDATA 'Programs\ACTIVATE Studio'),
  [switch]$NoLaunch
)
$ErrorActionPreference = 'Stop'
$Name = 'ACTIVATE Studio'
$Src = $PSScriptRoot
if (-not (Test-Path -LiteralPath (Join-Path $Src "$Name.exe"))) {
  throw "$Src holds no $Name.exe: run install.ps1 from the app's folder."
}
# A relative -Dest is taken from PowerShell's current folder, which .NET's
# GetFullPath alone would not use.
$Dest = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Dest).TrimEnd('\')
$Exe = Join-Path $Dest "$Name.exe"

# A program running from the folder holds its files: the window, and the
# server or semantic map started from it by hand. Only those are asked, by
# their path, since a window running from another -Dest's folder does not hold
# this one's. The path is read in a try: reading it from another user's throws
# in Windows PowerShell, and this script stops on any error. A path that
# cannot be read is another user's, not this copy.
$running = Get-Process -ErrorAction SilentlyContinue | Where-Object {
  try { $_.Path -and $_.Path.StartsWith($Dest + '\', [StringComparison]::OrdinalIgnoreCase) } catch { $false }
}
if ($running) {
  throw "A program from $Dest is running. Close it, then run install.ps1 again."
}

if ([IO.Path]::GetFullPath($Src).TrimEnd('\') -ne $Dest.TrimEnd('\')) {
  Write-Host "Installing $Name in $Dest..."
  if (Test-Path -LiteralPath $Dest) {
    # Replaced as a whole: only an earlier copy of the app, or an empty folder.
    $manifest = $null
    try { $manifest = Get-Content -Raw -LiteralPath (Join-Path $Dest 'manifest.json') | ConvertFrom-Json } catch { $manifest = $null }
    $earlier = (Test-Path -LiteralPath $Exe) -and $manifest -and $manifest.name -eq $Name
    if (-not $earlier -and (Get-ChildItem -LiteralPath $Dest -Force | Select-Object -First 1)) {
      throw "$Dest holds something other than $Name. Choose an empty or new folder with -Dest."
    }
    Remove-Item -LiteralPath $Dest -Recurse -Force
  }
  New-Item -ItemType Directory -Path $Dest -Force | Out-Null
  Copy-Item -Path (Join-Path $Src '*') -Destination $Dest -Recurse -Force
}
# Files from a downloaded zip carry the mark of the web, and Windows asks
# before running each program that has it.
Get-ChildItem -LiteralPath $Dest -Recurse -File | Unblock-File

$sys = [Environment]::SystemDirectory

# The Start menu shortcut.
$lnk = Join-Path ([Environment]::GetFolderPath('Programs')) "$Name.lnk"
$shell = New-Object -ComObject WScript.Shell
$s = $shell.CreateShortcut($lnk)
$s.TargetPath = $Exe
$s.WorkingDirectory = $Dest
$s.IconLocation = "$Exe,0"
$s.Description = $Name
$s.Save()

# The entry in Settings, Apps, Installed apps.
$version = ''
try { $version = (Get-Content -Raw -LiteralPath (Join-Path $Dest 'manifest.json') | ConvertFrom-Json).version } catch { $version = '' }
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\ActivateStudio'
New-Item -Path $key -Force | Out-Null
$uninstall = 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File "' + (Join-Path $Dest 'uninstall.ps1') + '"'
$values = @{
  DisplayName = $Name; DisplayVersion = "$version"; Publisher = 'Parallel Works'; InstallLocation = $Dest
  DisplayIcon = $Exe; UninstallString = $uninstall; QuietUninstallString = "$uninstall -Quiet"
}
foreach ($k in $values.Keys) { Set-ItemProperty -Path $key -Name $k -Value $values[$k] }
Set-ItemProperty -Path $key -Name NoModify -Value 1 -Type DWord
Set-ItemProperty -Path $key -Name NoRepair -Value 1 -Type DWord

# What the app needs from Windows: the window renders in the WebView2 runtime,
# which Windows 11 ships and Edge installs on Windows 10; on a machine without
# it the shell builds its own runtime folder from Microsoft Edge's own files,
# so Edge has to be installed. A ClientState key alone does not mean the
# runtime is there (an uninstall can leave one behind), so the files are
# checked. Search by meaning needs the Visual C++ runtime.
$runtime = @('{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}', '{2CD8A007-E189-409D-A2C8-9AF4EF3C72AA}',
  '{0D50BFEC-CD6A-4F9A-964C-C7416E3ACB10}', '{65C35B14-6C1D-4122-AC46-7148CC9D6497}')
$runtimeArch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
function Test-WebView2Payload([string]$Dir) {
  Test-Path (Join-Path $Dir "EBWebView\$runtimeArch\EmbeddedBrowserWebView.dll")
}
$runtimeBases = @("$env:LOCALAPPDATA\Microsoft\EdgeWebView\Application",
  "${env:ProgramFiles(x86)}\Microsoft\EdgeWebView\Application", "$env:ProgramFiles\Microsoft\EdgeWebView\Application")
$hasRuntime = $false
foreach ($id in $runtime) {
  foreach ($root in 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\ClientState', 'HKCU:\Software\Microsoft\EdgeUpdate\ClientState') {
    $key = Join-Path $root $id
    if (-not (Test-Path $key)) { continue }
    $props = Get-ItemProperty $key -ErrorAction SilentlyContinue
    if (-not $props.pv) { continue }
    $candidates = @()
    if ($props.location) { $candidates += (Join-Path $props.location $props.pv) }
    foreach ($base in $runtimeBases) { $candidates += (Join-Path $base $props.pv) }
    foreach ($dir in $candidates) { if (Test-WebView2Payload $dir) { $hasRuntime = $true } }
  }
}
$hasEdge = (Test-Path 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{56EB18F8-B008-4CBD-B6D2-8C97FE7E9062}') -or
  (Test-Path 'HKCU:\Software\Microsoft\EdgeUpdate\Clients\{56EB18F8-B008-4CBD-B6D2-8C97FE7E9062}')
if (-not $hasRuntime -and -not $hasEdge) {
  Write-Warning 'No WebView2 runtime and no Microsoft Edge were found on this computer; the window will not open.'
}
# The Visual C++ runtime the app carries (vcdlls, deploy/windows/build_vc.ps1):
# beside the programs that load it, which Windows looks in first, so the app
# does not depend on the redistributable being installed. Both places: the
# window's program is in the app's folder, the server in app\bin.
$vcDir = Join-Path $Dest 'vcdlls'
if (Test-Path -LiteralPath $vcDir) {
  foreach ($f in @(Get-ChildItem -LiteralPath $vcDir -Filter '*.dll' -File)) {
    Copy-Item -LiteralPath $f.FullName -Destination (Join-Path $Dest $f.Name) -Force
    Copy-Item -LiteralPath $f.FullName -Destination (Join-Path (Join-Path $Dest 'app\bin') $f.Name) -Force
  }
}
# VCRUNTIME140_1.dll is the x64 programs' exception-handling runtime; the
# ARM64 ones import it from VCRUNTIME140.dll.
$needVC = @('msvcp140.dll', 'msvcp140_1.dll', 'vcruntime140.dll')
if ($runtimeArch -eq 'x64') { $needVC += 'vcruntime140_1.dll' }
$noVC = @($needVC | Where-Object { -not (Test-Path (Join-Path $sys $_)) -and -not (Test-Path (Join-Path $Dest $_)) })
if ($noVC) {
  $vcRedist = if ($runtimeArch -eq 'arm64') { 'vc_redist.arm64.exe' } else { 'vc_redist.x64.exe' }
  Write-Warning ("Search by meaning needs the Microsoft Visual C++ runtime, which this copy does not carry and this computer lacks ($($noVC -join ', ')). " +
    "Install it from https://aka.ms/vs/17/release/$vcRedist")
}

Write-Host "Installed: $Exe"
if (-not $NoLaunch) { Start-Process -FilePath $Exe -WorkingDirectory $Dest }
