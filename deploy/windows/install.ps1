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

# The WebView2 runtime, fixed version, ships in the folder: unpacked beside
# the executable, the window needs neither a system runtime nor a network
# connection, which a fresh Windows Server image has neither of. The shell
# uses this copy before the system's.
$sys = [Environment]::SystemDirectory
$cab = Join-Path $Dest 'webview2.cab'
$wv = Join-Path $Dest 'webview2'
if (Test-Path -LiteralPath $cab) {
  Write-Host 'Unpacking the Microsoft Edge WebView2 runtime...'
  New-Item -ItemType Directory -Path $wv -Force | Out-Null
  & (Join-Path $sys 'expand.exe') $cab '-F:*' $wv | Out-Null
  # Windows 10 with fixed version 120 and later runs the renderer in an app
  # container, which needs these two groups to read the runtime folder.
  & (Join-Path $sys 'icacls.exe') $wv /grant '*S-1-15-2-1:(OI)(CI)(RX)' /T /Q | Out-Null
  & (Join-Path $sys 'icacls.exe') $wv /grant '*S-1-15-2-2:(OI)(CI)(RX)' /T /Q | Out-Null
  Remove-Item -LiteralPath $cab -Force
}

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

# What the app needs from Windows: the WebView2 runtime in the app folder
# (unpacked above), and search by meaning needs the Visual C++ runtime.
$webview = '{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
$hasWebView = (Get-ChildItem -LiteralPath $wv -Recurse -Filter 'msedgewebview2.exe' -ErrorAction SilentlyContinue | Select-Object -First 1) -or
  (@("HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\$webview",
    "HKCU:\Software\Microsoft\EdgeUpdate\Clients\$webview") | Where-Object { Test-Path $_ })
if (-not $hasWebView) {
  Write-Warning "No Microsoft Edge WebView2 runtime was found in $Dest or on this computer; the window will not open."
}
$noVC = @('msvcp140.dll', 'msvcp140_1.dll', 'vcruntime140.dll', 'vcruntime140_1.dll') | Where-Object { -not (Test-Path (Join-Path $sys $_)) }
if ($noVC) {
  Write-Warning ("Search by meaning needs the Microsoft Visual C++ runtime, which this computer lacks ($($noVC -join ', ')). " +
    'Install it from https://aka.ms/vs/17/release/vc_redist.x64.exe')
}

Write-Host "Installed: $Exe"
if (-not $NoLaunch) { Start-Process -FilePath $Exe -WorkingDirectory $Dest }
