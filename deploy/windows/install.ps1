# Install ACTIVATE Studio for this user from the folder this script is in (the
# "ACTIVATE Studio" folder of activate-studio-windows-x64.zip), with no
# administrator rights: the folder is copied to
# %LOCALAPPDATA%\Programs\ACTIVATE Studio, with a Start menu shortcut and an
# entry in Settings, Apps, Installed apps that removes it (uninstall.ps1). A
# copy already there is replaced; the documents, index and settings, which live
# elsewhere (%LOCALAPPDATA%\ACTIVATE Studio), are kept. Then the app opens.
# One install per user: installing to another -Dest moves the shortcut and the
# Settings entry to that copy, and leaves the first one's folder in place.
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

# A running copy holds its files: the window, and the server or semantic map
# started from the folder by hand. Every process is asked, since only its
# path says where it was started from. The path is read in a try: reading it
# from another user's throws in Windows PowerShell, and this script stops on
# any error. A path that cannot be read is another user's, not this copy. The
# window also counts by its name, as the app's own program.
$running = Get-Process -ErrorAction SilentlyContinue | Where-Object {
  $path = $null
  try { $path = $_.Path } catch { $path = $null }
  $path -and ($_.ProcessName -eq $Name -or $path.StartsWith($Dest + '\', [StringComparison]::OrdinalIgnoreCase))
}
if ($running) {
  throw "$Name is running. Close it, then run install.ps1 again."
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

# What the app needs from Windows. The window offers to install WebView2 when
# it is missing; search by meaning needs the Visual C++ runtime.
$webview = '{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
$hasWebView = @("HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\$webview",
  "HKCU:\Software\Microsoft\EdgeUpdate\Clients\$webview") | Where-Object { Test-Path $_ }
if (-not $hasWebView) {
  Write-Warning "The Microsoft Edge WebView2 Runtime was not found; $Name offers to install it when it opens."
}
$sys = [Environment]::SystemDirectory
$noVC = @('msvcp140.dll', 'msvcp140_1.dll', 'vcruntime140.dll', 'vcruntime140_1.dll') | Where-Object { -not (Test-Path (Join-Path $sys $_)) }
if ($noVC) {
  Write-Warning ("Search by meaning needs the Microsoft Visual C++ runtime, which this computer lacks ($($noVC -join ', ')). " +
    'Install it from https://aka.ms/vs/17/release/vc_redist.x64.exe')
}

Write-Host "Installed: $Exe"
if (-not $NoLaunch) { Start-Process -FilePath $Exe -WorkingDirectory $Dest }
