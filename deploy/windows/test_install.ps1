# Install ACTIVATE Studio the way a person does, use it, and uninstall it, on
# Windows 10 or 11 (or Windows Server 2022 or 2025), as this user and with no
# administrator rights. The Windows counterpart of desktop/linux/test_install.sh
# (Linux, in a container) and deploy/mac/check_app.sh --launch (macOS). The
# windows-app workflow runs it on a runner, from the zip a build made and again
# from the setup exe build_installer.ps1 made; by hand it runs the same way:
#
#   powershell -ExecutionPolicy Bypass -File test_install.ps1 [-Zip FILE | -Setup FILE] [-Part all|use|update] [-Out FOLDER] [-DataDir FOLDER] [-Keep]
#
#   -Zip      activate-studio-windows-x64.zip (default: the one beside this
#             script, else in Downloads); the .sha256 beside it is checked
#   -Setup    ACTIVATE-Studio-Setup.exe (instead of -Zip): run silently, as
#             Settings, Apps or a script can; the .sha256 beside it is checked
#   -Out      where test.log, the screenshots and the window's reports go
#             (default: activate-studio-test in the current folder)
#   -DataDir  a new folder for the app's data, on a computer where
#             %LOCALAPPDATA%\ACTIVATE Studio already holds someone's
#   -Part     all (the default) runs every step below. use and update split
#             them in two for runners side by side: both install, run the
#             window's self test and uninstall; use runs every other step,
#             update only the check for updates
#   -Keep     leave the data and documents the test made
#
# Each step is reported as ok, FAIL or note, as on the other systems:
#   - the zip, marked as downloaded from the internet, is unpacked into a
#     folder with a space in its name and its programs marked as Explorer's
#     Extract All marks them; with -Setup the setup exe, marked the same way,
#     is run silently and its wizard is captured first for the screenshots;
#   - install.ps1 runs as the install note says (with -Setup, the installer
#     does the install); the app it opens runs its
#     self test (desktop/wails/selftest.go): the Studio draws in WebView2, the
#     folder chooser's bridge answers, an index build finds a word and a
#     search returns it, a relaunch restarts the server, a port changed in
#     Settings moves the server and the window follows; the window closes;
#   - opened from its Start menu shortcut and held open: the server is the
#     window's child, in its job object, on 127.0.0.1 only; through the
#     window's page, search by meaning (the ONNX runtime), text read by OCR,
#     a library added and searched, a Query across both; the View menu's
#     zoom (WebView2's zoom factor); a second launch brings the minimized
#     window back; closing the window ends the server and frees its port; the
#     next launch opens at the zoom it closed with; killed outright, the
#     window takes the server with it;
#   - the Visual C++ runtime check: what it finds here, and its offer when a
#     DLL it looks for is missing, declined and remembered;
#   - the Help page's guide, as the app ships it: the Windows app is downloaded
#     and installed from the Windows release;
#   - Documents moved to OneDrive (the known folder, as OneDrive's backup
#     leaves it): a launch offers its library there;
#   - another user's copy, with a program of theirs holding a file in it open:
#     uninstalling here leaves their folder and their program alone;
#   - uninstall as Settings, Apps runs it: the app, its shortcut and its entry
#     go; the index, settings, logs and documents stay.
#
# It refuses to run where ACTIVATE Studio is installed for this user or is
# running, and where the data folder it would use already exists.
param(
  [string]$Zip = '',
  [string]$Setup = '',
  [ValidateSet('all', 'use', 'update')][string]$Part = 'all',
  [string]$Out = '',
  [string]$DataDir = '',
  [switch]$Keep
)
$ErrorActionPreference = 'Continue'
$ProgressPreference = 'SilentlyContinue'
$Name = 'ACTIVATE Studio'
$Utf8 = New-Object Text.UTF8Encoding $false
# The machine the programs are for: the runner's own (windows-11-arm's is ARM64).
$WantMachine = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 0xAA64 } else { 0x8664 }
$Platform = if ($WantMachine -eq 0xAA64) { 'windows-arm64' } else { 'windows-x64' }

if (-not $Out) { $Out = Join-Path (Get-Location).ProviderPath 'activate-studio-test' }
$Out = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Out)
New-Item -ItemType Directory -Force -Path $Out | Out-Null
$Log = Join-Path $Out 'test.log'
[IO.File]::WriteAllText($Log, '', $Utf8)

$script:failures = 0
function Say([string]$Line) { Write-Host $Line; [IO.File]::AppendAllText($Log, $Line + "`r`n", $Utf8) }
function Ok([string]$What) { Say "  ok    $What" }
function Bad([string]$What) { Say "  FAIL  $What"; $script:failures++ }
function Note([string]$What) { Say "  note  $What" }
function Section([string]$Title) { Say ''; Say $Title }
function Indent($Lines) { foreach ($l in @($Lines)) { if ($null -ne $l) { Say "        $l" } } }
# Check WHAT { TEST }: ok when TEST gives $true, FAIL otherwise (or if it
# throws). TEST runs in this function's scope, so its own variables have names
# no test uses.
function Check([string]$What, [scriptblock]$Test) {
  $checkPassed = $false
  try { $checkPassed = [bool](& $Test) } catch { $checkPassed = $false }
  if ($checkPassed) { Ok $What } else { Bad $What }
}
function Wait-Until([double]$Seconds, [scriptblock]$Condition) {
  $waitClock = [Diagnostics.Stopwatch]::StartNew()
  do {
    $waitMet = $false
    try { $waitMet = [bool](& $Condition) } catch { $waitMet = $false }
    if ($waitMet) { return $true }
    Start-Sleep -Milliseconds 250
  } while ($waitClock.Elapsed.TotalSeconds -lt $Seconds)
  return $false
}

if (-not [Environment]::Is64BitProcess) {
  Say 'Not run: this is 32-bit PowerShell. Run the 64-bit one (powershell.exe from System32).'
  exit 2
}

# Windows' own calls: windows, menus, messages, screenshots, job objects.
Add-Type -Language CSharp -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
public static class StudioWin {
  public delegate bool EnumProc(IntPtr h, IntPtr l);
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
  [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc f, IntPtr l);
  [DllImport("user32.dll")] public static extern bool EnumChildWindows(IntPtr parent, EnumProc f, IntPtr l);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetWindowText(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetClassName(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h, uint cmd);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int cmd);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint msg, IntPtr w, IntPtr l);
  [DllImport("user32.dll")] public static extern bool EnableWindow(IntPtr h, bool enable);
  [DllImport("user32.dll")] public static extern IntPtr SendMessageTimeout(IntPtr h, uint msg, IntPtr w, IntPtr l, uint flags, uint ms, out IntPtr result);
  [DllImport("user32.dll")] public static extern IntPtr GetMenu(IntPtr h);
  [DllImport("user32.dll")] static extern int GetMenuItemCount(IntPtr m);
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetMenuString(IntPtr m, uint item, StringBuilder s, int n, uint flags);
  [DllImport("user32.dll")] static extern IntPtr GetSubMenu(IntPtr m, int pos);
  [DllImport("user32.dll")] static extern uint GetMenuItemID(IntPtr m, int pos);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr hdc, uint flags);
  [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
  [DllImport("user32.dll")] public static extern void keybd_event(byte vk, byte scan, uint flags, UIntPtr extra);
  [DllImport("kernel32.dll")] public static extern bool IsProcessInJob(IntPtr process, IntPtr job, out bool result);
  [DllImport("user32.dll")] public static extern IntPtr GetDlgItem(IntPtr dialog, int id);
  [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint flags);
  [DllImport("user32.dll")] public static extern bool IsZoomed(IntPtr h);
  // DWMWA_EXTENDED_FRAME_BOUNDS (9): the frame as drawn, without the invisible resize border.
  [DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr h, int attr, out RECT r, int size);
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [StructLayout(LayoutKind.Sequential)] public struct MENUBARINFO { public int cbSize; public RECT rcBar; public IntPtr hMenu, hwndMenu; public int flags; }
  [DllImport("user32.dll")] public static extern bool GetMenuBarInfo(IntPtr h, int idObject, int idItem, ref MENUBARINFO mbi);
  [DllImport("user32.dll")] public static extern IntPtr WindowFromPoint(POINT p);
  [DllImport("user32.dll")] public static extern IntPtr GetAncestor(IntPtr h, uint flags);

  public static string Text(IntPtr h) { var s = new StringBuilder(2048); GetWindowText(h, s, s.Capacity); return s.ToString(); }
  public static string Class(IntPtr h) { var s = new StringBuilder(256); GetClassName(h, s, s.Capacity); return s.ToString(); }
  // The shown top-level windows of a process.
  public static IntPtr[] Windows(uint pid) {
    var list = new List<IntPtr>();
    EnumWindows(delegate (IntPtr h, IntPtr l) {
      uint p; GetWindowThreadProcessId(h, out p);
      if (p == pid && IsWindowVisible(h)) list.Add(h);
      return true;
    }, IntPtr.Zero);
    return list.ToArray();
  }
  // The shown top-level windows of a class, any process's (Explorer's CabinetWClass).
  public static IntPtr[] OfClass(string cls) {
    var list = new List<IntPtr>();
    EnumWindows(delegate (IntPtr h, IntPtr l) {
      if (IsWindowVisible(h) && Class(h) == cls) list.Add(h);
      return true;
    }, IntPtr.Zero);
    return list.ToArray();
  }
  // Every shown top-level window, of every process.
  public static IntPtr[] All() {
    var list = new List<IntPtr>();
    EnumWindows(delegate (IntPtr h, IntPtr l) { if (IsWindowVisible(h)) list.Add(h); return true; }, IntPtr.Zero);
    return list.ToArray();
  }
  // The process a window belongs to.
  public static uint PidOf(IntPtr h) { uint p; GetWindowThreadProcessId(h, out p); return p; }
  // "class: text" of each window inside a window (a dialog's message and buttons).
  public static string[] Children(IntPtr parent) {
    var list = new List<string>();
    EnumChildWindows(parent, delegate (IntPtr h, IntPtr l) { list.Add(Class(h) + ": " + Text(h)); return true; }, IntPtr.Zero);
    return list.ToArray();
  }
  // "Menu|Item|command id" for each item of a window's menu bar.
  public static string[] MenuItems(IntPtr window) {
    var list = new List<string>();
    IntPtr bar = GetMenu(window);
    if (bar == IntPtr.Zero) return list.ToArray();
    for (int i = 0; i < GetMenuItemCount(bar); i++) {
      var top = new StringBuilder(256); GetMenuString(bar, (uint)i, top, top.Capacity, 0x400);
      IntPtr sub = GetSubMenu(bar, i);
      if (sub == IntPtr.Zero) { list.Add(top + "||0"); continue; }
      for (int j = 0; j < GetMenuItemCount(sub); j++) {
        var item = new StringBuilder(256); GetMenuString(sub, (uint)j, item, item.Capacity, 0x400);
        list.Add(top + "|" + item.ToString().Split('\t')[0] + "|" + GetMenuItemID(sub, j));
      }
    }
    return list.ToArray();
  }
}
'@
# Window sizes in the screen's own pixels, on a display scaled past 100% too.
[void][StudioWin]::SetProcessDPIAware()
Add-Type -AssemblyName System.Drawing, System.Windows.Forms, System.IO.Compression.FileSystem

# --- where things are --------------------------------------------------------
if ($Setup) {
  if ($Zip) { Say 'Give -Zip or -Setup, not both'; exit 2 }
  if (-not (Test-Path -LiteralPath $Setup)) { Say 'No setup exe: give -Setup path\to\ACTIVATE-Studio-Setup.exe'; exit 2 }
  $Setup = (Resolve-Path -LiteralPath $Setup).ProviderPath
} else {
  if (-not $Zip) {
    foreach ($c in @((Join-Path $PSScriptRoot "activate-studio-$Platform.zip"),
        (Join-Path ([Environment]::GetFolderPath('UserProfile')) "Downloads\activate-studio-$Platform.zip"))) {
      if (Test-Path -LiteralPath $c) { $Zip = $c; break }
    }
  }
  if (-not $Zip -or -not (Test-Path -LiteralPath $Zip)) { Say "No zip: give -Zip path\to\activate-studio-$Platform.zip"; exit 2 }
  $Zip = (Resolve-Path -LiteralPath $Zip).ProviderPath
}
$Dest = Join-Path $env:LOCALAPPDATA "Programs\$Name"
$Exe = Join-Path $Dest "$Name.exe"
$Server = Join-Path $Dest 'app\bin\studio-server.exe'
$Lnk = Join-Path ([Environment]::GetFolderPath('Programs')) "$Name.lnk"
$UninstallKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\ActivateStudio'
if ($DataDir) {
  $Data = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($DataDir)
  # Every launch below, install.ps1's too, uses it.
  $env:STUDIO_DATA_DIR = $Data
} else {
  $Data = Join-Path $env:LOCALAPPDATA $Name
}
$DefaultDocs = Join-Path ([Environment]::GetFolderPath('MyDocuments')) $Name
$DocsBefore = Test-Path -LiteralPath $DefaultDocs

$refuse = @()
if (Test-Path -LiteralPath $Dest) { $refuse += "$Name is installed for this user in $Dest" }
if (Test-Path -Path $UninstallKey) { $refuse += "Settings, Apps lists $Name for this user" }
if (Test-Path -LiteralPath $Lnk) { $refuse += "the Start menu has a $Name shortcut" }
if (Get-Process -Name $Name -ErrorAction SilentlyContinue) { $refuse += "$Name is running" }
if (Test-Path -LiteralPath $Data) { $refuse += "the data folder $Data exists (give -DataDir with a new folder)" }
if ($refuse.Count -gt 0) {
  Say "Not run: $($refuse -join '; '). Uninstall it first (Settings, Apps), or run this in another Windows account."
  exit 2
}

function WebView2Version {
  $id = '{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
  foreach ($k in @("HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\$id", "HKLM:\SOFTWARE\Microsoft\EdgeUpdate\Clients\$id",
      "HKCU:\Software\Microsoft\EdgeUpdate\Clients\$id")) {
    $v = (Get-ItemProperty -Path $k -Name pv -ErrorAction SilentlyContinue).pv
    if ($v -and $v -ne '0.0.0.0') { return $v }
  }
  return 'not installed'
}
$os = Get-CimInstance Win32_OperatingSystem
$cv = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion'
$screen = [Windows.Forms.Screen]::PrimaryScreen.Bounds
Say "Windows: $($os.Caption) $($cv.DisplayVersion) (build $($cv.CurrentBuild).$($cv.UBR)), WebView2 $(WebView2Version), PowerShell $($PSVersionTable.PSVersion), screen $($screen.Width)x$($screen.Height)"
# VCRUNTIME140_1.dll is the x64 programs' exception-handling runtime; the
# ARM64 programs import it from VCRUNTIME140.dll.
$VCDlls = @('msvcp140.dll', 'msvcp140_1.dll', 'vcruntime140.dll')
if ($Platform -eq 'windows-x64') { $VCDlls += 'vcruntime140_1.dll' }
$NoVC = @($VCDlls | Where-Object { -not (Test-Path -LiteralPath (Join-Path ([Environment]::SystemDirectory) $_)) })

# The test's own folder: the download, the documents, a second library.
$T = Join-Path ([IO.Path]::GetTempPath()) ('studio-test-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
$Corpus = Join-Path $T 'My documents'
$Second = Join-Path $T 'Second library'
$Picked = Join-Path $T 'picked'
foreach ($d in @($Corpus, (Join-Path $Corpus 'notes'), (Join-Path $Corpus 'papers'), $Second, $Picked, $Data)) {
  New-Item -ItemType Directory -Force -Path $d | Out-Null
}
[IO.File]::WriteAllText((Join-Path $Corpus 'cake.txt'), "a recipe for lemon cake`r`n", $Utf8)
[IO.File]::WriteAllText((Join-Path $Corpus 'notes\design.md'), "# Design`n`nThe index is a tree of per-directory databases.`n", $Utf8)
[IO.File]::WriteAllText((Join-Path $Corpus 'papers\drag.txt'), "Drag measurements of a cylinder in a wind tunnel.`r`n", $Utf8)
[IO.File]::WriteAllText((Join-Path $Second 'orchid notes.txt'), "Quillwort grows at the edge of shallow ponds.`r`n", $Utf8)
# A picture holding a sentence, for OCR, the same text as the Mac and Linux
# tests' ocr-sample.png: a single word would never be indexed, since OCR text
# of 20 characters or less is dropped as a fragment.
$bmp = New-Object Drawing.Bitmap 1400, 420
$g = [Drawing.Graphics]::FromImage($bmp)
$g.Clear([Drawing.Color]::White)
$g.TextRenderingHint = [Drawing.Text.TextRenderingHint]::AntiAliasGridFit
$font = New-Object Drawing.Font 'Arial', 40
$g.DrawString('Pump station inspection, March 2026', $font, [Drawing.Brushes]::Black, 40, 60)
$g.DrawString('Station Heliotrope passed every valve check.', $font, [Drawing.Brushes]::Black, 40, 160)
$g.DrawString('Pressure held at 410 kPa for one hour.', $font, [Drawing.Brushes]::Black, 40, 260)
$g.Dispose(); $font.Dispose()
$bmp.Save((Join-Path $Corpus 'ocr-sample.png'), [Drawing.Imaging.ImageFormat]::Png)
$bmp.Dispose()
# The documents folder, in studio.env as a person's choice in Setup leaves it.
[IO.File]::WriteAllText((Join-Path $Data 'studio.env'), "KB_ROOT='$Corpus'`n", $Utf8)

# --- helpers for the app --------------------------------------------------------
function Mark([string]$File) {
  Set-Content -LiteralPath $File -Stream Zone.Identifier -Value "[ZoneTransfer]`r`nZoneId=3`r`nHostUrl=https://github.com/"
}
function Marked([string]$File) { $null -ne (Get-Item -LiteralPath $File -Stream Zone.Identifier -ErrorAction SilentlyContinue) }
# powershell.exe -File SCRIPT ARGS, as a person runs install.ps1: its exit status, its output in OUT\LOGNAME.
function Invoke-Script([string]$Script, [string]$Arguments, [string]$LogName, [hashtable]$Vars = @{}) {
  foreach ($k in $Vars.Keys) { [Environment]::SetEnvironmentVariable($k, $Vars[$k], 'Process') }
  try {
    $p = Start-Process -FilePath 'powershell.exe' -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$Script`" $Arguments" `
      -WorkingDirectory $T -PassThru -RedirectStandardOutput (Join-Path $Out "$LogName.log") -RedirectStandardError (Join-Path $Out "$LogName-err.log")
  } finally {
    foreach ($k in $Vars.Keys) { [Environment]::SetEnvironmentVariable($k, $null, 'Process') }
  }
  $null = $p.Handle
  # Ten minutes: a virtual machine under TCG can take minutes to copy the app
  # or replace it, where a desktop takes seconds.
  if (-not $p.WaitForExit(600000)) {
    Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
    Note "$LogName did not finish in 10 minutes; stopped it. Its output:"
    Indent ((LogOf $LogName) -split "`r?`n" | Where-Object { $_.Trim() })
    return -1
  }
  return $p.ExitCode
}
function LogOf([string]$LogName) {
  ((Get-Content -Raw -LiteralPath (Join-Path $Out "$LogName.log") -ErrorAction SilentlyContinue) + "`n" +
    (Get-Content -Raw -LiteralPath (Join-Path $Out "$LogName-err.log") -ErrorAction SilentlyContinue))
}
function TestVars([string]$Dir, [string]$Plan, [hashtable]$More) {
  $v = @{ STUDIO_SHELL_TEST = '1'; STUDIO_SHELL_TEST_PLAN = $Plan; STUDIO_SHELL_TEST_DIR = $Dir; STUDIO_SHELL_TEST_FOLDER = $Picked }
  foreach ($k in $More.Keys) { $v[$k] = $More[$k] }
  return $v
}
# Open-Studio NAME: the installed app with its self test's hold plan (or
# -Plan), from the Start menu shortcut (-FromShortcut) or the program itself,
# whose output goes to OUT\NAME-stderr.log. -Plain: no self test, as a person
# opens it.
function Open-Studio([string]$Launch, [string]$Plan = 'hold', [hashtable]$More = @{}, [switch]$FromShortcut, [switch]$Plain) {
  $dir = Join-Path $T $Launch
  New-Item -ItemType Directory -Force -Path $dir | Out-Null
  $vars = @{}
  if (-not $Plain) { $vars = TestVars $dir $Plan $More }
  foreach ($k in $vars.Keys) { [Environment]::SetEnvironmentVariable($k, $vars[$k], 'Process') }
  $p = $null
  try {
    if ($FromShortcut) {
      $before = @(Get-Process -Name $Name -ErrorAction SilentlyContinue | ForEach-Object { $_.Id })
      Start-Process -FilePath $Lnk
      $script:started = $null
      [void](Wait-Until 30 {
          $script:started = Get-Process -Name $Name -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $Exe -and $before -notcontains $_.Id } | Select-Object -First 1
          $null -ne $script:started
        })
      $p = $script:started
    } else {
      $p = Start-Process -FilePath $Exe -WorkingDirectory $Dest -PassThru `
        -RedirectStandardError (Join-Path $Out "$Launch-stderr.log") -RedirectStandardOutput (Join-Path $Out "$Launch-stdout.log")
    }
  } finally {
    foreach ($k in $vars.Keys) { [Environment]::SetEnvironmentVariable($k, $null, 'Process') }
  }
  if ($p) { $null = $p.Handle }
  return [pscustomobject]@{ Name = $Launch; Dir = $dir; Process = $p }
}
# The self test's "ready": the Studio drew and the window waits.
function Wait-Ready($S, [int]$Seconds = 300) {
  if (-not $S.Process) { return $false }
  [void](Wait-Until $Seconds { (Test-Path -LiteralPath (Join-Path $S.Dir 'ready')) -or $S.Process.HasExited })
  return (Test-Path -LiteralPath (Join-Path $S.Dir 'ready'))
}
function Results($S) {
  $f = Join-Path $S.Dir 'results.json'
  for ($i = 0; $i -lt 20; $i++) {
    try { return (Get-Content -Raw -LiteralPath $f -ErrorAction Stop | ConvertFrom-Json) } catch { Start-Sleep -Milliseconds 250 }
  }
  return $null
}
function MainWindow($P) {
  if (-not $P -or $P.HasExited) { return [IntPtr]::Zero }
  # Not a pop-up, which has the same title and no owner either.
  foreach ($h in [StudioWin]::Windows([uint32]$P.Id)) {
    if ([StudioWin]::GetWindow($h, 4) -eq [IntPtr]::Zero -and [StudioWin]::Text($h) -eq $Name -and [StudioWin]::Class($h) -ne 'ACTIVATEStudioPopup') { return $h }
  }
  return [IntPtr]::Zero
}
# A message box the process shows (the Visual C++ offer), or zero.
function Wait-Dialog($P, [double]$Seconds) {
  $script:dialog = [IntPtr]::Zero
  [void](Wait-Until $Seconds {
      foreach ($h in [StudioWin]::Windows([uint32]$P.Id)) { if ([StudioWin]::Class($h) -eq '#32770') { $script:dialog = $h } }
      $script:dialog -ne [IntPtr]::Zero
    })
  return $script:dialog
}
# Test-Running S WHAT: ok while the app is still running; a FAIL that says
# it quit by itself otherwise, with the end of its log. Close-Studio answers
# true for an app that already ended, so a check on closing it would pass on
# an app that had crashed, and the crash show up checks later as something else.
function Test-Running($S, [string]$What) {
  if ($S.Process -and -not $S.Process.HasExited) { return $true }
  $code = if ($S.Process) { $S.Process.ExitCode } else { 'none' }
  Bad "the app quit by itself before $What (exit status $code)"
  Indent (Get-Content -LiteralPath (Join-Path $Out "$($S.Name)-stderr.log") -ErrorAction SilentlyContinue | Select-Object -Last 12)
  return $false
}
# Closes the window as its X button does (WM_CLOSE); true once the process ended.
function Close-Studio($S, [int]$Seconds = 30) {
  $h = MainWindow $S.Process
  if ($h -ne [IntPtr]::Zero) { [void][StudioWin]::PostMessage($h, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero) }
  return $S.Process.WaitForExit($Seconds * 1000)
}
# The server the window started, not a pass it runs: `studio-server.exe
# extract` reads a folder's documents as a child process of the same program
# name, and a sync may be running one.
function ServerProcesses { @(Get-CimInstance Win32_Process -Filter "Name='studio-server.exe'" -ErrorAction SilentlyContinue | Where-Object { $_.ExecutablePath -eq $Server -and $_.CommandLine -notmatch '\.exe"?\s+\S' }) }
function Listening([int]$Port) { $null -ne (Get-NetTCPConnection -State Listen -LocalPort $Port -ErrorAction SilentlyContinue) }
# Anything of the Studio's still running: the window, the server and the
# programs it starts (all from the app's folder), and WebView2's processes for
# the window's data.
function Leftovers {
  $webview = Join-Path $Data 'webview'
  @(Get-CimInstance Win32_Process -ErrorAction SilentlyContinue | Where-Object {
      ($_.ExecutablePath -and $_.ExecutablePath.StartsWith($Dest + '\', [StringComparison]::OrdinalIgnoreCase)) -or
      ($_.Name -eq 'msedgewebview2.exe' -and $_.CommandLine -and $_.CommandLine.IndexOf($webview, [StringComparison]::OrdinalIgnoreCase) -ge 0)
    })
}
function Wait-Gone { Wait-Until 20 { @(Leftovers).Count -eq 0 } }
function Show-Remaining { Indent (@(Leftovers) | ForEach-Object { "$($_.ProcessId) $($_.Name) $($_.CommandLine)" }) }
# The app's own processes: its windows, and its background server
# (ACTIVATE Studio.exe --background), which runs the Studio's server as the
# Mac's LaunchAgent does and outlives the window.
function AppProcesses { @(Get-CimInstance Win32_Process -Filter "Name='$Name.exe'" -ErrorAction SilentlyContinue | Where-Object { $_.ExecutablePath -eq $Exe }) }
# Count these as @(HostProcesses).Count: a function's one result reaches the
# caller as the bare process, and Windows PowerShell 5.1 gives no Count for it.
function HostProcesses { @(AppProcesses | Where-Object { $_.CommandLine -match '\s--background(\s|$)' }) }
function WindowProcesses { @(AppProcesses | Where-Object { $_.CommandLine -notmatch '\s--background(\s|$)' }) }
function Answers([int]$Port) {
  if ($Port -le 0) { return $false }
  try { (Invoke-WebRequest -UseBasicParsing -TimeoutSec 5 "http://127.0.0.1:$Port/api/version").StatusCode -eq 200 } catch { $false }
}
# Close-Background: the background server of a data folder stopped as the
# uninstaller stops it (ACTIVATE Studio.exe --stop), for a section that needs
# the server started afresh, as a setting it reads when it starts.
function Close-Background([string]$DataFolder = $Data) {
  if (-not (Test-Path -LiteralPath $Exe)) { return }
  $was = $env:STUDIO_DATA_DIR
  $env:STUDIO_DATA_DIR = $DataFolder
  try {
    $p = Start-Process -FilePath $Exe -ArgumentList '--stop' -PassThru -WindowStyle Hidden
    if (-not $p.WaitForExit(60000)) { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
  } finally { $env:STUDIO_DATA_DIR = $was }
  if (-not (Wait-Until 20 { @(HostProcesses).Count -eq 0 -and @(ServerProcesses).Count -eq 0 })) {
    Bad "the background server of $DataFolder did not stop (ACTIVATE Studio.exe --stop):"
    Show-Remaining
  }
}
$RunKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
function RunValue { (Get-ItemProperty -Path $RunKey -Name $Name -ErrorAction SilentlyContinue).$Name }

# --- the window's page, through the self test's hold plan ---------------------------
# Hands a script to the page (eval.js in the test folder) and waits until the
# window has run it.
function Page($S, [string]$Js) {
  $ev = Join-Path $S.Dir 'evaluated'
  Remove-Item -LiteralPath $ev -ErrorAction SilentlyContinue
  $tmp = Join-Path $S.Dir 'eval.tmp'
  [IO.File]::WriteAllText($tmp, $Js, $Utf8)
  Move-Item -LiteralPath $tmp -Destination (Join-Path $S.Dir 'eval.js') -Force
  return (Wait-Until 10 { Test-Path -LiteralPath $ev })
}
# The page's answer to ID, from the self test's log.
function Said($S, [string]$Id) {
  $f = Join-Path $S.Dir 'selftest.log'
  $text = ''
  try {
    $fs = [IO.File]::Open($f, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite)
    try { $text = (New-Object IO.StreamReader($fs)).ReadToEnd() } finally { $fs.Dispose() }
  } catch { return $null }
  $m = [regex]::Matches($text, "page: $Id (.*?)\r?$", [Text.RegularExpressions.RegexOptions]::Multiline)
  if ($m.Count -gt 0) { return $m[$m.Count - 1].Groups[1].Value }
  return $null
}
# Ask S EXPRESSION: the string the expression (or the promise it gives) comes
# to in the page, or '' when the page did not answer in time.
$script:asked = 0
function Ask($S, [string]$Expr, [int]$Seconds = 30) {
  $script:asked++
  $id = "q$($script:asked)"
  $js = "Promise.resolve().then(()=>$Expr).then(v=>window.__studioShell.call('TestLog',['$id '+v]),e=>window.__studioShell.call('TestLog',['$id error '+e]))"
  if (-not (Page $S $js)) { return '' }
  $script:said = $null
  [void](Wait-Until $Seconds { $script:said = Said $S $id; $null -ne $script:said })
  if ($null -eq $script:said) { return '' }
  return $script:said
}
function Drawn($S) { Wait-Until 60 { (Ask $S "String(!document.getElementById('boot')&&!!document.querySelector('#root > *'))" 5) -eq 'true' } }
# The page in a theme and view, as window_shots.sh sets them on a Mac.
function Show-View($S, [string]$Theme, [string]$View) {
  [void](Page $S "localStorage.setItem('ade-theme','$Theme');localStorage.setItem('ade-nav-collapsed','0');location.hash='#view=$View';location.reload()")
  Start-Sleep -Seconds 1
  [void](Drawn $S)
  Start-Sleep -Seconds 2
}
function Search($S, [string]$Query, [string]$Library = '') {
  $url = "'/api/search?q='+encodeURIComponent($(ConvertTo-Json $Query))"
  if ($Library) { $url += "+'&library=$Library'" }
  Ask $S "fetch($url).then(r=>r.json()).then(d=>JSON.stringify((d.results||d.hits||[]).map(x=>[x.name,x.mode])))" 30
}
function Zoom($S) {
  $v = Ask $S "new Promise(r=>setTimeout(r,800)).then(()=>JSON.stringify({zoom:window.__studioShell.zoom(),width:innerWidth,dpr:devicePixelRatio}))"
  try { return ($v | ConvertFrom-Json) } catch { return $null }
}
# Waits, up to 15 seconds, for the page to be laid out at LEVEL in a window
# FULL px wide at 100%, and returns what Zoom last read. The level the window
# reports is the one asked for; the page's width follows it a moment later.
function Wait-Zoom($S, [double]$Level, [double]$Full) {
  [void](Wait-Until 15 {
      $script:seenZoom = Zoom $S
      $script:seenZoom -and (Same $script:seenZoom.zoom $Level 0.001) -and (Same ($script:seenZoom.width * $Level) $Full ($Full * 0.03))
    })
  return $script:seenZoom
}
function Invoke-MenuItem([IntPtr]$Window, [string]$Path) {
  foreach ($line in [StudioWin]::MenuItems($Window)) {
    $f = $line.Split('|')
    if ("$($f[0])|$($f[1])" -eq $Path) { [void][StudioWin]::PostMessage($Window, 0x0111, [IntPtr][int64]$f[2], [IntPtr]::Zero); return $true }
  }
  return $false
}
function Front([IntPtr]$Window) {
  if ([StudioWin]::GetForegroundWindow() -ne $Window) {
    # A key press lets this process hand the foreground to another window.
    [StudioWin]::keybd_event(0x12, 0, 0, [UIntPtr]::Zero); [StudioWin]::keybd_event(0x12, 0, 2, [UIntPtr]::Zero)
    [void][StudioWin]::SetForegroundWindow($Window)
    Start-Sleep -Milliseconds 400
  }
  return ([StudioWin]::GetForegroundWindow() -eq $Window)
}
function Keys([byte[]]$Keys) {
  foreach ($k in $Keys) { [StudioWin]::keybd_event($k, 0, 0, [UIntPtr]::Zero) }
  [array]::Reverse($Keys)
  foreach ($k in $Keys) { [StudioWin]::keybd_event($k, 0, 2, [UIntPtr]::Zero) }
  Start-Sleep -Milliseconds 600
}
# The window maximized when it is larger than the screen (a runner's is 1024x768).
function Resize-Window([IntPtr]$Window) {
  $wa = [Windows.Forms.Screen]::PrimaryScreen.WorkingArea
  $r = New-Object StudioWin+RECT
  [void][StudioWin]::GetWindowRect($Window, [ref]$r)
  if (($r.Right - $r.Left) -gt $wa.Width -or ($r.Bottom - $r.Top) -gt $wa.Height) {
    [void][StudioWin]::ShowWindow($Window, 3)
    Start-Sleep -Seconds 2
    Note "the window is larger than the screen's $($wa.Width)x$($wa.Height) work area, so it is maximized for the screenshots"
  }
}
function Blank([Drawing.Bitmap]$Bmp) {
  # Judged inside the window: its corner is the border or the caption, which
  # PrintWindow draws even when WebView2's page comes out empty.
  $first = $Bmp.GetPixel([int]($Bmp.Width / 10), [int]($Bmp.Height / 10)).ToArgb()
  for ($x = 1; $x -lt 10; $x++) {
    for ($y = 1; $y -lt 10; $y++) {
      if ($Bmp.GetPixel([int]($Bmp.Width * $x / 10), [int]($Bmp.Height * $y / 10)).ToArgb() -ne $first) { return $false }
    }
  }
  return $true
}
# A screenshot of a window, OUT\NAME.png: as Windows draws it (PrintWindow,
# which takes WebView2's content too), else from the screen.
function Shot([IntPtr]$Window, [string]$ShotName) {
  try {
    $r = New-Object StudioWin+RECT
    [void][StudioWin]::GetWindowRect($Window, [ref]$r)
    $w = $r.Right - $r.Left; $h = $r.Bottom - $r.Top
    if ($w -le 0 -or $h -le 0) { Note "no screenshot $ShotName (the window has no size)"; return }
    $bmp = New-Object Drawing.Bitmap $w, $h
    $gr = [Drawing.Graphics]::FromImage($bmp)
    $hdc = $gr.GetHdc()
    $printed = [StudioWin]::PrintWindow($Window, $hdc, 2)
    $gr.ReleaseHdc($hdc)
    $how = 'PrintWindow'
    if (-not $printed -or (Blank $bmp)) {
      [void](Front $Window)
      $gr.CopyFromScreen($r.Left, $r.Top, 0, 0, $bmp.Size)
      $how = 'the screen'
    }
    $gr.Dispose()
    $bmp.Save((Join-Path $Out "$ShotName.png"), [Drawing.Imaging.ImageFormat]::Png)
    $bmp.Dispose()
    Note "screenshot $ShotName.png, ${w}x$h, from $how"
  } catch { Note "no screenshot $ShotName`: $_" }
}
# A screenshot of a window taken from the screen, OUT\NAME.png, after it is
# put in front: for the installer's window, where PrintWindow can wait on a
# window whose thread is busy, and a screen copy never does.
function ShotScreen([IntPtr]$Window, [string]$ShotName) {
  try {
    $r = New-Object StudioWin+RECT
    [void][StudioWin]::GetWindowRect($Window, [ref]$r)
    $w = $r.Right - $r.Left; $h = $r.Bottom - $r.Top
    if ($w -le 0 -or $h -le 0) { Note "no screenshot $ShotName (the window has no size)"; return }
    [void][StudioWin]::SetForegroundWindow($Window)
    Start-Sleep -Milliseconds 700
    $bmp = New-Object Drawing.Bitmap $w, $h
    $gr = [Drawing.Graphics]::FromImage($bmp)
    $gr.CopyFromScreen($r.Left, $r.Top, 0, 0, $bmp.Size)
    $gr.Dispose()
    $bmp.Save((Join-Path $Out "$ShotName.png"), [Drawing.Imaging.ImageFormat]::Png)
    $bmp.Dispose()
    Note "screenshot $ShotName.png, ${w}x$h, from the screen"
  } catch { Note "no screenshot $ShotName`: $_" }
}
# A program started directly rather than through the shell: no "open this
# file?" dialog for a marked file, and no wait on a shell call.
function Invoke-Program([string]$File, [string]$Arguments = '') {
  $psi = New-Object Diagnostics.ProcessStartInfo
  $psi.FileName = $File
  $psi.Arguments = $Arguments
  $psi.UseShellExecute = $false
  [Diagnostics.Process]::Start($psi)
}
# A frame of the whole screen, OUT\NAME.png, with the pointer drawn where it
# is: the frames the update flow takes make a short video of it.
function ScreenFrame([string]$Name) {
  try {
    $v = [Windows.Forms.SystemInformation]::VirtualScreen
    $bmp = New-Object Drawing.Bitmap $v.Width, $v.Height
    $gr = [Drawing.Graphics]::FromImage($bmp)
    $gr.CopyFromScreen($v.Left, $v.Top, 0, 0, $bmp.Size)
    # The screen copy has no pointer in it, so it is drawn where the
    # pointer is: a white arrow with a black edge, as Windows draws one.
    $p = [Windows.Forms.Cursor]::Position
    $x = [int]($p.X - $v.Left); $y = [int]($p.Y - $v.Top)
    $arrow = [Drawing.Point[]]@(
      [Drawing.Point]::new($x, $y), [Drawing.Point]::new($x, $y + 18),
      [Drawing.Point]::new($x + 5, $y + 13), [Drawing.Point]::new($x + 8, $y + 20),
      [Drawing.Point]::new($x + 11, $y + 18), [Drawing.Point]::new($x + 8, $y + 11),
      [Drawing.Point]::new($x + 14, $y + 11))
    $gr.FillPolygon([Drawing.Brushes]::White, $arrow)
    $edge = [Drawing.Pen]::new([Drawing.Color]::Black, 1.5)
    $gr.DrawPolygon($edge, $arrow)
    $edge.Dispose()
    $gr.Dispose()
    $bmp.Save((Join-Path $Out "$Name.png"), [Drawing.Imaging.ImageFormat]::Png)
    $bmp.Dispose()
  } catch { Note "no frame $Name`: $_" }
}
function Save-Evidence($S) {
  foreach ($f in @('results.json', 'selftest.log')) {
    $src = Join-Path $S.Dir $f
    if (Test-Path -LiteralPath $src) { Copy-Item -LiteralPath $src -Destination (Join-Path $Out "$($S.Name)-$f") -Force }
  }
}
function Same([double]$A, [double]$B, [double]$Within) { [math]::Abs($A - $B) -le $Within }
# The PE header's machine and subsystem, for "a 64-bit program with a window".
function PEOf([string]$File) {
  try {
    $fs = [IO.File]::OpenRead($File)
    $head = New-Object byte[] 4096
    [void]$fs.Read($head, 0, $head.Length)
    $fs.Dispose()
    $at = [BitConverter]::ToInt32($head, 0x3C)
    return @{ Machine = [BitConverter]::ToUInt16($head, $at + 4); Subsystem = [BitConverter]::ToUInt16($head, $at + 24 + 68) }
  } catch { return $null }
}

# --- install -------------------------------------------------------------------
$Downloads = Join-Path $T 'Downloads\Studio test'
New-Item -ItemType Directory -Force -Path $Downloads | Out-Null
if ($Zip) {
  Section 'Install from the zip, as this user'
  $ZipCopy = Join-Path $Downloads (Split-Path -Leaf $Zip)
  Copy-Item -LiteralPath $Zip -Destination $ZipCopy
  if (Test-Path -LiteralPath "$Zip.sha256") {
    $want = ((Get-Content -Raw -LiteralPath "$Zip.sha256").Trim() -split '\s+')[0]
    Check 'the zip matches its .sha256' { (Get-FileHash -LiteralPath $ZipCopy -Algorithm SHA256).Hash -eq $want }
  } else {
    Note "no $(Split-Path -Leaf $Zip).sha256 beside the zip, so its hash is not checked"
  }
  # As a browser leaves a download, and Extract All the files it unpacks from
  # it (here the programs and scripts, which are what Windows asks about).
  Mark $ZipCopy
  [IO.Compression.ZipFile]::ExtractToDirectory($ZipCopy, $Downloads)
  $Unpacked = Join-Path $Downloads $Name
  $marked = 0
  foreach ($f in @(Get-ChildItem -LiteralPath $Unpacked -Recurse -File | Where-Object { $_.Extension -in '.exe', '.dll', '.ps1' })) { Mark $f.FullName; $marked++ }
  Check "unpacked into a folder with a space in its name; $marked programs and scripts carry the mark of the web" { (Test-Path -LiteralPath (Join-Path $Unpacked "$Name.exe")) -and (Marked (Join-Path $Unpacked "$Name.exe")) }
  $pe = PEOf (Join-Path $Unpacked "$Name.exe")
  Check "$Name.exe is a 64-bit Windows program for $Platform with a window, not a console" { $pe -and $pe.Machine -eq $WantMachine -and $pe.Subsystem -eq 2 }
} else {
  Section 'Install from the setup exe, as this user, silently'
  $SetupCopy = Join-Path $Downloads (Split-Path -Leaf $Setup)
  Copy-Item -LiteralPath $Setup -Destination $SetupCopy
  if (Test-Path -LiteralPath "$Setup.sha256") {
    $want = ((Get-Content -Raw -LiteralPath "$Setup.sha256").Trim() -split '\s+')[0].ToLowerInvariant()
    Check 'the setup exe matches its .sha256' { (Get-FileHash -LiteralPath $SetupCopy -Algorithm SHA256).Hash.ToLowerInvariant() -eq $want }
  } else {
    Note "no $(Split-Path -Leaf $Setup).sha256 beside it, so its hash is not checked"
  }
  Mark $SetupCopy
  Note 'the setup exe: marked as downloaded'
  # The wizard a person first sees: launched, captured, then ended without
  # installing anything, so the silent run below starts from nothing.
  Note 'the installer wizard: starting it'
  # Inno's setup loader starts the setup that shows the wizard in a child
  # process, so the window is looked for as one that was not there before,
  # not as one of the started process.
  $script:hadWindows = @{}
  foreach ($h in @([StudioWin]::All())) { $script:hadWindows[[int64]$h] = $true }
  $script:wizPid = 0
  $wiz = Invoke-Program $SetupCopy
  Note "the installer wizard: started (pid $($wiz.Id))"
  $script:wizWindow = [IntPtr]::Zero
  [void](Wait-Until 120 {
      $script:wizWindow = [IntPtr]::Zero
      $area = 0
      foreach ($h in @([StudioWin]::All())) {
        if ($script:hadWindows.ContainsKey([int64]$h)) { continue }
        $r = New-Object StudioWin+RECT
        if (-not [StudioWin]::GetWindowRect($h, [ref]$r)) { continue }
        $a = ($r.Right - $r.Left) * ($r.Bottom - $r.Top)
        if ($a -gt $area) { $area = $a; $script:wizWindow = $h }
      }
      $script:wizWindow -ne [IntPtr]::Zero
    })
  if ($script:wizWindow -ne [IntPtr]::Zero) {
    $script:wizPid = [StudioWin]::PidOf($script:wizWindow)
    Note ("the installer wizard showed '" + [StudioWin]::Text($script:wizWindow) + "' (" + [StudioWin]::Class($script:wizWindow) + ", pid $($script:wizPid))")
    ShotScreen $script:wizWindow 'installer-wizard'
  } else {
    Note 'the installer wizard showed no window to capture'
  }
  foreach ($procId in @($wiz.Id, $script:wizPid) | Where-Object { $_ -and $_ -gt 0 } | Select-Object -Unique) {
    Stop-Process -Id $procId -Force -ErrorAction SilentlyContinue
  }
  if ($wiz -and -not $wiz.HasExited) { [void]$wiz.WaitForExit(30000) }
  [void](Wait-Until 10 { -not (Get-Process -Id $wiz.Id -ErrorAction SilentlyContinue) })
  # Silently, as Settings, Apps or a script runs it: no questions.
  $setupLog = Join-Path $Out 'setup.log'
  Note 'the setup exe: installing silently'
  $sp = Invoke-Program $SetupCopy "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /LOG=`"$setupLog`""
  $done = $sp.WaitForExit(600000)
  if (-not $done) { Stop-Process -Id $sp.Id -Force -ErrorAction SilentlyContinue }
  Check 'the setup exe installed silently (exit status 0)' { $done -and $sp.ExitCode -eq 0 }
  if (Test-Path -LiteralPath $setupLog) { Indent (Get-Content -LiteralPath $setupLog -Tail 8) }
  Check "$Name.exe is in $Dest" { Test-Path -LiteralPath $Exe }
  $pe = PEOf $Exe
  Check "$Name.exe is a 64-bit Windows program for $Platform with a window, not a console" { $pe -and $pe.Machine -eq $WantMachine -and $pe.Subsystem -eq 2 }
  # The installer's own Settings, Apps entry, which its uninstaller reads.
  $key = @(Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall' | Where-Object {
      (Get-ItemProperty -Path $_.PSPath -ErrorAction SilentlyContinue).DisplayName -eq $Name }) | Select-Object -First 1
  if ($key) { $UninstallKey = $key.PSPath }
  Check 'Settings, Apps lists it with the installer''s uninstall command' { $key -and (Get-ItemProperty -Path $key.PSPath).UninstallString -match 'unins[0-9]+\.exe' }
}

# install.ps1 opens the app when it is done; that launch runs the self test's
# install plan and closes itself. The silent installer does not launch it, so
# the test opens it the same way, with the same plan.
$Run1 = [pscustomobject]@{ Name = 'run1'; Dir = (Join-Path $T 'run1'); Process = $null }
New-Item -ItemType Directory -Force -Path $Run1.Dir | Out-Null
if ($Zip) {
  $code = Invoke-Script (Join-Path $Unpacked 'install.ps1') '' 'install' (TestVars $Run1.Dir 'install' @{ STUDIO_SHELL_TEST_SEARCH = 'lemon:cake.txt' })
  Check 'install.ps1 finished (powershell -ExecutionPolicy Bypass -File install.ps1)' { $code -eq 0 }
  Indent ((LogOf 'install') -split "`r?`n" | Where-Object { $_.Trim() })
  $script:app = $null
  [void](Wait-Until 30 {
      $script:app = Get-Process -Name $Name -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $Exe } | Select-Object -First 1
      $null -ne $script:app
    })
  $Run1.Process = $script:app
} else {
  $Run1 = Open-Studio 'run1' 'install' @{ STUDIO_SHELL_TEST_SEARCH = 'lemon:cake.txt' }
  Check 'the setup exe installed the app and it opened' { $null -ne $Run1.Process }
}
if ($Run1.Process) { $null = $Run1.Process.Handle }
Check "and opened $Name from where it put it" { $null -ne $Run1.Process }
Check "the app is in $Dest, a folder of its own" { (Test-Path -LiteralPath $Exe) -and -not ((Get-Item -LiteralPath $Dest).Attributes -band [IO.FileAttributes]::ReparsePoint) }
$manifest = $null
try { $manifest = Get-Content -Raw -LiteralPath (Join-Path $Dest 'manifest.json') | ConvertFrom-Json } catch { $manifest = $null }
Check "manifest.json names the app, $Platform and the Go server" { $manifest.name -eq $Name -and $manifest.platform -eq $Platform -and $manifest.server -eq 'go' }
if ($manifest) {
  $tess = 'none'
  if ($manifest.components.tesseract) { $tess = $manifest.components.tesseract.from }
  Note "version $($manifest.version) ($($manifest.commit)), built $($manifest.builtAt); GUFI from $($manifest.components.gufi.from), tesseract from $tess"
}
Check "its version resource names $Name" { (Get-Item -LiteralPath $Exe).VersionInfo.ProductName -eq $Name }
Note "signature: $((Get-AuthenticodeSignature -LiteralPath $Exe).Status)"
$vcPayload = @($VCDlls | Where-Object { Test-Path -LiteralPath (Join-Path $Dest "vcdlls\$_") })
Check 'the app carries the Visual C++ runtime it ships (vcdlls)' { $vcPayload.Count -eq $VCDlls.Count }
$vcBin = @($VCDlls | Where-Object { Test-Path -LiteralPath (Join-Path $Dest "app\bin\$_") })
Check 'and put it beside the server, where Windows looks first' { $vcBin.Count -eq $VCDlls.Count }
if ($Zip) {
  Check 'install.ps1 took the mark of the web off the programs and scripts' {
    @(Get-ChildItem -LiteralPath $Dest -Recurse -File | Where-Object { $_.Extension -in '.exe', '.dll', '.ps1' -and (Marked $_.FullName) }).Count -eq 0
  }
} else {
  Check 'the installer wrote the programs and scripts without the mark of the web' {
    @(Get-ChildItem -LiteralPath $Dest -Recurse -File | Where-Object { $_.Extension -in '.exe', '.dll', '.ps1' -and (Marked $_.FullName) }).Count -eq 0
  }
}
$sc = (New-Object -ComObject WScript.Shell).CreateShortcut($Lnk)
Note "the Start menu shortcut: $Lnk -> '$($sc.TargetPath)', working directory '$($sc.WorkingDirectory)'"
Check "the Start menu shortcut opens $Name.exe in its folder" { (Test-Path -LiteralPath $Lnk) -and $sc.TargetPath -eq $Exe -and $sc.WorkingDirectory -eq $Dest }
$entry = Get-ItemProperty -Path $UninstallKey -ErrorAction SilentlyContinue
if ($entry) {
  Note "Settings, Apps: '$($entry.DisplayName)', version '$($entry.DisplayVersion)', folder '$($entry.InstallLocation)', '$($entry.UninstallString)'"
}
if ($Zip) {
  Check 'Settings, Apps lists it with its version, folder and uninstall commands' {
    $entry -and $entry.DisplayName -eq $Name -and $entry.DisplayVersion -eq $manifest.version -and $entry.InstallLocation -eq $Dest -and
    $entry.UninstallString.Contains("$Dest\uninstall.ps1") -and $entry.QuietUninstallString.EndsWith(' -Quiet')
  }
} else {
  # Inno writes InstallLocation with a trailing backslash
  # (SetStringValueUnlessEmpty(..., AddBackslash(Z))); the folder is the same.
  Check 'Settings, Apps lists it with its version, folder and uninstall command' {
    $entry -and $entry.DisplayName -eq $Name -and $entry.DisplayVersion -eq $manifest.version -and
    $entry.InstallLocation -and $entry.InstallLocation.TrimEnd('\') -eq $Dest -and
    $entry.UninstallString -match 'unins[0-9]+\.exe'
  }
}
Check 'nothing was written outside this user (Program Files, HKLM)' {
  -not (Test-Path -LiteralPath (Join-Path $env:ProgramFiles $Name)) -and -not (Test-Path -Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\ActivateStudio')
}

Section 'The window: the Studio draws in WebView2, the bridge answers, a search finds a word, relaunch, port move'
$exited = $false
if ($Run1.Process) { $exited = $Run1.Process.WaitForExit(450000) }
if ($Run1.Process -and -not $exited) { Stop-Process -Id $Run1.Process.Id -Force -ErrorAction SilentlyContinue }
Save-Evidence $Run1
$r = Results $Run1
$code = $null
if ($exited) { $code = $Run1.Process.ExitCode }
Say "        exit status $code; selftest summary:"
if ($r) { Indent ($r.summary | ConvertTo-Json -Compress) }
$ua = ''
if ($r) { $ua = $r.results.checks.userAgent }
Note "shell: $($r.shell.version), page: $ua"
Check 'the window closed by itself with exit status 0' { $exited -and $code -eq 0 }
$Sum = $null
if ($r) { $Sum = $r.summary }
Check 'the Studio drew (its app replaced the loading placeholder), in WebView2' { $Sum.appMounted -eq $true -and $ua -match 'Edg/' }
Check 'the folder chooser bridge answered, and an unknown request is refused' { $Sum.bridge -eq $true }
Check "/api/version answered through the window's proxy" { $Sum.version -eq $true }
Check 'an index build ran and a search for a word found the document' { $Sum.search -eq $true }
Check 'relaunch: the server restarted and the page drew again' { $Sum.relaunch -eq $true }
Check 'the server moved to another port and the window followed it' { $Sum.moved -eq $true }
Check 'the check did not run out of time' { $Sum.timeout -eq $false }
$bg = @(HostProcesses)
$bgSrv = @(ServerProcesses)
Check 'the window closed and its background server keeps running, as on a Mac: one ACTIVATE Studio.exe --background, and the server under it' {
  (Wait-Until 10 { @(WindowProcesses).Count -eq 0 }) -and $bg.Count -eq 1 -and $bgSrv.Count -eq 1 -and $bgSrv[0].ParentProcessId -eq $bg[0].ProcessId
}
Check "the window left its log and no 'already running' marker" { (Test-Path -LiteralPath (Join-Path $Data 'logs\studio.log')) -and -not (Test-Path -LiteralPath (Join-Path $Data 'run\shell.pid')) }
# -Part update goes from here straight to the check for updates.
if ($Part -ne 'update') {
if ($Zip) {
  $code = Invoke-Script (Join-Path $Unpacked 'install.ps1') '-NoLaunch' 'install-again'
  Check 'installing again over it works' { $code -eq 0 -and (Test-Path -LiteralPath $Exe) }
} else {
  # With the window open, as someone running the new Setup would have it:
  # Setup stops the background server with --stop install, and the window
  # closes on that (exit status 0) rather than say the server was stopped.
  $hSetup = Open-Studio 'setup-open'
  $openForSetup = Wait-Ready $hSetup
  Check 'the window is open for the second Setup' { $openForSetup }
  $again = Invoke-Program $SetupCopy '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART'
  $done = $again.WaitForExit(600000)
  if (-not $done) { Stop-Process -Id $again.Id -Force -ErrorAction SilentlyContinue }
  Check 'installing again over it works' { $done -and $again.ExitCode -eq 0 -and (Test-Path -LiteralPath $Exe) }
  if ($openForSetup) {
    Check 'Setup closed the open window itself (exit status 0, and the log says why)' {
      $hSetup.Process.HasExited -and $hSetup.Process.ExitCode -eq 0 -and
        (Get-Content -Raw -LiteralPath (Join-Path $Data 'logs\studio.log') -ErrorAction SilentlyContinue) -match 'the window closes: Installing ACTIVATE Studio'
    }
    # Setup's stop runs from its temporary folder: it knows the window by the
    # installed program it is told (--app), and waits for it to end before
    # any file is replaced.
    Check 'Setup waited for the window to close before replacing the files' {
      (Get-Content -Raw -LiteralPath (Join-Path $Data 'logs\studio.log') -ErrorAction SilentlyContinue) -match '--stop: waited for the window \(pid \d+\) to close: closed True'
    }
  }
}
Check 'and leaves nothing beside it' { @(Get-ChildItem -LiteralPath (Split-Path $Dest) -Directory | Where-Object { $_.Name -like "$Name*" }).Count -eq 1 }
Check 'installing stopped the background server first' { Wait-Until 20 { @(HostProcesses).Count -eq 0 -and @(ServerProcesses).Count -eq 0 } }
if (Wait-Gone) { Ok 'nothing of the Studio''s was left running' } else { Bad 'left running after installing again:'; Show-Remaining }
Check "it starts the background server when this user signs in (HKCU Run: $(RunValue))" { (RunValue) -eq "`"$Exe`" --background" }

# --- a program started by hand ----------------------------------------------
if ($Zip) {
  # The window is not the only program that holds the folder's files: a server
  # or semantic map started from it by hand does too, and the scripts find it by
  # its path. A copy of ping.exe stands in, since it stays running until stopped.
  $holdExe = Join-Path $Dest 'app\bin\studio-test-hold.exe'
  Copy-Item -LiteralPath (Join-Path ([Environment]::SystemDirectory) 'ping.exe') -Destination $holdExe -Force
  $hold = Start-Process -FilePath $holdExe -ArgumentList '-n', '60', '127.0.0.1' -PassThru `
    -RedirectStandardOutput (Join-Path $Out 'hold-stdout.log') -RedirectStandardError (Join-Path $Out 'hold-stderr.log')
  $null = $hold.Handle
  Check 'a program started from the app''s folder runs' { $hold -and -not $hold.HasExited }
  $code = Invoke-Script (Join-Path $Unpacked 'install.ps1') '-NoLaunch' 'install-from-folder'
  Check 'install.ps1 refuses while a program from the folder runs' { $code -ne 0 -and (LogOf 'install-from-folder') -match 'is running' }
  $code = Invoke-Script (Join-Path $Dest 'uninstall.ps1') '-Quiet' 'uninstall-from-folder'
  Check 'uninstall.ps1 refuses while a program from the folder runs' { $code -ne 0 -and (LogOf 'uninstall-from-folder') -match 'is running' -and (Test-Path -LiteralPath $Exe) }
  if ($hold) { Stop-Process -Id $hold.Id -Force -ErrorAction SilentlyContinue; [void]$hold.WaitForExit(10000) }
  Remove-Item -LiteralPath $holdExe -Force -ErrorAction SilentlyContinue
} else {
  Note 'the setup exe does not run install.ps1, so the scripts'' refusal checks are not staged here'
}

# --- held open --------------------------------------------------------------
Section 'Opened from the Start menu: the server, the window, its menus, the page'
$Port = 0
$W0 = 0
$h1 = Open-Studio 'hold1' -FromShortcut
if (Wait-Ready $h1) {
  Ok 'the window opened from the Start menu shortcut and the Studio drew'
  $shellPid = $h1.Process.Id
  $r = Results $h1
  $Port = [int]$r.results.checks.serverPort
  $srv = @(ServerProcesses)
  $hst = @(HostProcesses)
  Check 'one studio-server.exe runs, from the app''s folder, under the background server the window started (ACTIVATE Studio.exe --background)' {
    $srv.Count -eq 1 -and $hst.Count -eq 1 -and $srv[0].ParentProcessId -eq $hst[0].ProcessId -and $hst[0].ParentProcessId -eq $shellPid
  }
  $SrvPid = 0
  $HostPid = 0
  if ($srv.Count -ge 1) { $SrvPid = $srv[0].ProcessId }
  if ($hst.Count -ge 1) { $HostPid = $hst[0].ProcessId }
  if ($srv.Count -ge 1) {
    $sp = Get-Process -Id $srv[0].ProcessId
    # A zero job handle asks whether the process is in any job at all, not
    # whether it is in the background server's: it shows only that much.
    # Killing the background server below, which leaves Windows to end the
    # server, is the proof.
    Check 'the server is in a job object (with a zero handle, only that it is in some job; the kill below is the proof)' { $inJob = $false; [void][StudioWin]::IsProcessInJob($sp.Handle, [IntPtr]::Zero, [ref]$inJob); $inJob }
    $listen = @(Get-NetTCPConnection -State Listen -OwningProcess $srv[0].ProcessId -ErrorAction SilentlyContinue)
    Check "the server listens on 127.0.0.1:$Port and nowhere else, which Windows Firewall does not ask about" {
      $listen.Count -ge 1 -and @($listen | Where-Object { $_.LocalAddress -ne '127.0.0.1' }).Count -eq 0 -and @($listen | Where-Object { $_.LocalPort -eq $Port }).Count -ge 1
    }
  }
  $own = @(Get-NetTCPConnection -State Listen -OwningProcess $shellPid -ErrorAction SilentlyContinue)
  Check 'the window''s own proxy listens on 127.0.0.1 only' { $own.Count -ge 1 -and @($own | Where-Object { $_.LocalAddress -ne '127.0.0.1' }).Count -eq 0 }

  $hw = MainWindow $h1.Process
  Check "its window is titled $Name" { $hw -ne [IntPtr]::Zero }
  $items = @([StudioWin]::MenuItems($hw))
  Indent ('menus: ' + (($items | ForEach-Object { $f = $_.Split('|'); "$($f[0]) > $($f[1])" }) -join '; '))
  $tops = @($items | ForEach-Object { $_.Split('|')[0] } | Select-Object -Unique)
  Check 'it has the menu bar File, View, Help' { ($tops -join ',') -eq 'File,View,Help' }
  Check 'with Run Setup, Stop Background Server and Exit; Reload, Actual Size, Zoom In, Zoom Out and Full Screen; Check for Updates and About' {
    $want = @('File|Run Setup*', 'File|Stop Background Server', 'File|Exit', 'View|Reload', 'View|Actual Size', 'View|Zoom In', 'View|Zoom Out', 'View|Full Screen', 'Help|Check for Updates*', 'Help|About*')
    @($want | Where-Object { $w = $_; -not ($items | Where-Object { ($_.Split('|')[0..1] -join '|') -like $w }) }).Count -eq 0
  }
  Resize-Window $hw
  Shot $hw 'window'

  # The setup wizard done, as a person finishes it, then the Studio's pages.
  [void](Ask $h1 "fetch('/api/setup/complete',{method:'POST'}).then(r=>String(r.status))")
  Show-View $h1 'light' 'library'
  Shot $hw 'library-light'
  Show-View $h1 'light' 'search?q=lemon'
  Shot $hw 'search-light'
  Show-View $h1 'light' 'settings'
  Shot $hw 'settings-light'
  Show-View $h1 'dark' 'library'
  Shot $hw 'library-dark'
  # The setup exe is named on the guide's page for one's own computer.
  Show-View $h1 'light' 'help:your-first-day-on-your-own-computer'
  Shot $hw 'help'
  # The guide the page shows is the app's docs\HELP.md, served as /api/help.
  $guide = Ask $h1 "fetch('/api/help').then(r=>r.text()).then(t=>t.includes('releases/tag/windows')?'yes':'no')"
  Check 'the Help guide says the Windows app is downloaded and installed from the Windows release' { $guide -eq 'yes' }
  $shown = Ask $h1 "document.body.innerText.includes('ACTIVATE-Studio-Setup.exe')?'yes':'no'"
  Check 'the Help page shows it' { $shown -eq 'yes' }
  Show-View $h1 'light' 'library'

  # Through the window's page, as the Studio's own requests go.
  $script:hits = ''
  $ok = Wait-Until 90 { $script:hits = Search $h1 'which dessert uses citrus fruit'; $script:hits -match '\["cake\.txt","vector"\]' }
  if ($ok) { Ok 'search by meaning finds the document (ONNX Runtime and its Visual C++ runtime loaded)' } else { Bad "search by meaning did not find it: $($script:hits)" }
  # The meaning search runs in the server's "embed-query" child, and that is
  # the process that loads ONNX Runtime and with it the Visual C++ runtime.
  # The copy it loads must be the app's own, from beside the programs, not
  # System32's, so the app works on a computer without the redistributable.
  function EmbedderProcesses {
    @(Get-CimInstance Win32_Process -Filter "Name='studio-server.exe'" -ErrorAction SilentlyContinue |
      Where-Object { $_.ExecutablePath -eq $Server -and $_.CommandLine -match 'embed-query' })
  }
  $loaded = ''
  $found = Wait-Until 30 {
    foreach ($ep in (EmbedderProcesses)) {
      try {
        $m = @((Get-Process -Id $ep.ProcessId -ErrorAction Stop).Modules | Where-Object { $_.ModuleName -eq 'msvcp140.dll' }) | Select-Object -First 1
        if ($m -and $m.FileName) { $script:loaded = $m.FileName; return $true }
      } catch { continue }
    }
    $false
  }
  $loaded = $script:loaded
  Check "the meaning search's embedder loaded the Visual C++ runtime the app ships ($loaded)" {
    $found -and $loaded -and $loaded.StartsWith($Dest + '\', [StringComparison]::OrdinalIgnoreCase)
  }
  if (-not $loaded -or -not $loaded.StartsWith($Dest + '\', [StringComparison]::OrdinalIgnoreCase)) {
    # Which copy each of the server's programs has, if any: the app's,
    # System32's, or none.
    $mods = @(@(ServerProcesses) + @(EmbedderProcesses) | ForEach-Object {
        try {
          $x = @((Get-Process -Id $_.ProcessId -ErrorAction Stop).Modules | Where-Object { $_.ModuleName -eq 'msvcp140.dll' }) | Select-Object -First 1
          if ($x) { "process $($_.ProcessId): $($x.FileName)" } else { "process $($_.ProcessId): no msvcp140.dll loaded" }
        } catch { "process $($_.ProcessId): $($_.Exception.Message)" }
      })
    Note ("msvcp140.dll in the server's processes: " + ($mods -join '; '))
  }
  if (Test-Path -LiteralPath (Join-Path $Dest 'ocr\bin\tesseract.exe')) {
    $ex = Ask $h1 "fetch('/api/index/extractors').then(r=>r.json()).then(d=>JSON.stringify((d.extractors||[]).filter(e=>e.name==='tesseract')))"
    Check 'the server finds the app''s tesseract' { $ex -match '"available":\s*true' }
    $ok = Wait-Until 120 { $script:hits = Search $h1 'heliotrope'; $script:hits -match 'ocr-sample\.png' }
    if ($ok) { Ok 'search finds a picture by the text OCR read in it' } else { Bad "search did not find the picture by its text: $($script:hits) ($ex)" }
  } else {
    Note 'this build has no OCR (no ocr\bin\tesseract.exe): text in pictures is not read'
  }
  $src = ConvertTo-Json $Second
  $built = Ask $h1 ("fetch('/api/libraries/build/check',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({sourceRoot:$src,label:'Second library'})})" +
    ".then(r=>r.json()).then(c=>fetch('/api/libraries/build',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({sourceRoot:$src,label:'Second library',create:!!(c.create&&c.create.length)})}))" +
    ".then(r=>r.text().then(t=>r.status+' '+t.slice(0,200)))") 60
  Note "Library, Add a library ($Second): $built"
  # The build runs in the background; on a loaded runner it can take minutes,
  # and a search is answered from the index only once it is ready, so the
  # build's state is waited for, not the search alone.
  $script:secondState = ''
  $okB = Wait-Until 300 {
    $script:secondState = Ask $h1 "fetch('/api/libraries').then(r=>r.json()).then(d=>JSON.stringify((d.libraries||[]).filter(l=>l.id==='second-library').map(l=>[(l.build||{}).state,(l.build||{}).error])))"
    $script:secondState -match '"ready"'
  }
  if (-not $okB) { Note "the added library's build did not finish ($($script:secondState))" }
  $ok = Wait-Until 120 { $script:hits = Search $h1 'quillwort' 'all'; $script:hits -match 'orchid notes\.txt' }
  if ($ok) { Ok 'a library added from a folder with a space in its name is built and searched' } else { Bad "the added library's file was not found: $($script:hits) (build $($script:secondState))" }
  $script:q = ''
  $script:qj = $null
  # The added library is in the query once its index is built, a moment after
  # it answers a search; wait for it rather than ask once.
  $okq = Wait-Until 120 {
    $script:q = Ask $h1 "fetch('/api/query',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({library:'all',canned:'largest',n:20})}).then(r=>r.json()).then(d=>JSON.stringify({engine:d.engine,libraries:[...new Set(d.rowLibraries||[])],rows:(d.rows||[]).length,failed:d.failed||null}))" 60
    $script:qj = $null
    try { $script:qj = $script:q | ConvertFrom-Json } catch { $script:qj = $null }
    $script:qj -and $script:qj.rows -gt 0 -and -not $script:qj.failed -and @($script:qj.libraries).Count -ge 2
  }
  Check "a Query across both libraries runs ($($script:q))" { $okq }
  $upd = Ask $h1 "fetch('/api/updates').then(r=>r.json()).then(d=>JSON.stringify({mode:d.mode,reason:d.reason,command:d.command}))"
  Note "Settings, Updates: $upd"
  Check "Settings, Updates offers the app's own updates, not a clone's git pull ($upd)" { $upd -match '"mode":"app"' }
  Show-View $h1 'light' 'settings'
  # The Updates tab, as a person opens it: the shot shows the updater.
  $updTab = Ask $h1 "(() => { const b = Array.from(document.querySelectorAll('button')).find(x => (x.textContent||'').trim() === 'Updates'); if (!b) return 'no Updates tab'; b.click(); return 'opened' })()"
  if ($updTab -notmatch 'opened') { Note "Settings, Updates tab: $updTab" }
  Start-Sleep -Milliseconds 500
  [void](Page $h1 "document.getElementById('settings-updates').scrollIntoView({block:'start'})")
  Start-Sleep -Milliseconds 800
  Shot $hw 'settings-updates'
  Show-View $h1 'light' 'library'

  # View, Zoom In twice: WebView2's own zoom, so the page lays out at 125%.
  $z = Zoom $h1
  $W0 = 0
  if ($z) { $W0 = [double]$z.width }
  $sent = Invoke-MenuItem $hw 'View|Zoom In'
  $z1 = Wait-Zoom $h1 1.1 $W0
  Note "after the first Zoom In: level $($z1.zoom), $($z1.width) px wide"
  $sent = (Invoke-MenuItem $hw 'View|Zoom In') -and $sent
  $z = Wait-Zoom $h1 1.25 $W0
  # On a loaded runner the second Zoom In has been taken (run\window-zoom
  # said 1.25) while the page stayed laid out at 1.1 for 15 s. Where nothing
  # at all changed, the window is asked once to apply its level again, as a
  # page that loads asks (Zoom("")), and the log says it had to. A Zoom In
  # the app lost still fails: its level is still 1.1.
  if ($z1 -and $z -and -not (Same $z.zoom 1.25 0.001) -and [double]$z.width -eq [double]$z1.width) {
    $kept = (Get-Content -Raw -LiteralPath (Join-Path $Data 'run\window-zoom') -ErrorAction SilentlyContinue)
    $again = Ask $h1 "window.__studioShell.call('Zoom',['']).then(String)"
    Note "the second Zoom In changed nothing in 15 s (level $($z.zoom), $($z.width) px wide, run\window-zoom $("$kept".Trim())): asked the window once to apply its level again, which answered $again"
    $z = Wait-Zoom $h1 1.25 $W0
  }
  Check "View, Zoom In twice: the page lays out at 125% ($($z.width) px wide, was $W0)" { $sent -and $z -and (Same $z.zoom 1.25 0.001) -and (Same ($z.width * 1.25) $W0 ($W0 * 0.03)) }
  Check 'the level is kept for the next launch (run\window-zoom)' { (Get-Content -Raw -LiteralPath (Join-Path $Data 'run\window-zoom')).Trim() -eq '1.25' }
  Shot $hw 'zoom-125-library'
  # The page's own keys, as a person presses them in the window.
  if (Front $hw) {
    Keys @(0x11, 0xBD)
    $zm = Zoom $h1
    Keys @(0x11, 0xBB)
    $zp = Zoom $h1
    Note "keys in the window: Ctrl+- went to $($zm.zoom), Ctrl+= back to $($zp.zoom) (want 1.1 and 1.25)"
  } else {
    Note 'the window could not be brought to the front, so Ctrl+= and Ctrl+- were not pressed'
  }

  # A second launch while it runs, minimized.
  [void][StudioWin]::ShowWindow($hw, 6)
  $wasMin = Wait-Until 5 { [StudioWin]::IsIconic($hw) }
  # Not $second: PowerShell's names ignore case, and $Second above is the
  # folder the second library is built from.
  $again = Open-Studio 'second' -Plain
  $exited2 = $again.Process.WaitForExit(30000)
  $errLog = Join-Path $Out 'second-stderr.log'
  [void](Wait-Until 5 { (Get-Content -Raw -LiteralPath $errLog -ErrorAction SilentlyContinue) -match 'already running' })
  $err = Get-Content -Raw -LiteralPath $errLog -ErrorAction SilentlyContinue
  Check 'a second launch exits at once and says the first was brought forward' { $exited2 -and $again.Process.ExitCode -eq 0 -and $err -match 'already running' }
  Check 'the first window, minimized, is shown again' { $wasMin -and (Wait-Until 10 { -not [StudioWin]::IsIconic($hw) }) }
  # The second copy has just exited; its window object and the processes
  # around it take a moment to leave the process table, and the server may
  # be mid-restart behind the scenes. Sample until the state settles rather
  # than at one instant, and on failure say which part drifted, so a real
  # second window or server names itself. The server is the one the
  # background server runs: a pass the server runs (extract, embed) is a
  # studio-server.exe too, whose command line CIM can report as empty while
  # it starts or ends, so the no-arguments rule alone counts it.
  $one = Wait-Until 10 {
    -not $h1.Process.HasExited -and @(WindowProcesses).Count -eq 1 -and @(HostProcesses).Count -eq 1 -and
      @(ServerProcesses | Where-Object { $_.ParentProcessId -eq $HostPid }).Count -eq 1
  }
  $winNames = @(WindowProcesses)
  $hostNames = @(HostProcesses)
  $srvNames = @(ServerProcesses)
  Note ("after the second launch: first window exited=" + $h1.Process.HasExited + ", the first background server=" + $HostPid +
    ", windows=" + $winNames.Count + " (" + (($winNames | ForEach-Object { $_.ProcessId }) -join ',') + ")" +
    ", background servers=" + $hostNames.Count + " (" + (($hostNames | ForEach-Object { $_.ProcessId }) -join ',') + ")" +
    ", servers=" + $srvNames.Count + " (" + (($srvNames | ForEach-Object { $_.ProcessId }) -join ',') + ")" +
    ", their parents=" + (($srvNames | ForEach-Object { $_.ParentProcessId }) -join ',') + ")")
  Check 'the first is still running: the one window, the one background server and its one server' { $one }
  # Both scripts read each process's path through CIM, which gives another
  # user's none (the case that used to stop them with "Access is denied"), so
  # it is passed over. The test runs as one user and cannot start a
  # process as another, so the multi-user case (another user's window of the
  # same name running) is not staged here; it is checked by hand
  # (docs/WINDOWS-NATIVE.md, Testing it on Windows).
  if ($Zip) {
    $code = Invoke-Script (Join-Path $Unpacked 'install.ps1') '-NoLaunch' 'install-running'
    Check 'install.ps1 refuses to replace the app while its window is open' { $code -ne 0 -and (LogOf 'install-running') -match 'is open' }
    $code = Invoke-Script (Join-Path $Dest 'uninstall.ps1') '-Quiet' 'uninstall-running'
    Check 'uninstall.ps1 refuses while its window is open' { $code -ne 0 -and (LogOf 'uninstall-running') -match 'is open' -and (Test-Path -LiteralPath $Exe) }
  }

  $closed = (Test-Running $h1 'its window was closed') -and (Close-Studio $h1)
  Check 'closing the window (WM_CLOSE, as its X button sends) ends it with exit status 0' { $closed -and $h1.Process.ExitCode -eq 0 }
  Check "the server keeps running, as on a Mac: it still answers /api/version on port $Port" {
    (Answers $Port) -and @(ServerProcesses | Where-Object { $_.ProcessId -eq $SrvPid }).Count -eq 1
  }
  Check 'the window removed its run\shell.pid' { -not (Test-Path -LiteralPath (Join-Path $Data 'run\shell.pid')) }
} else {
  Bad 'the window opened from the Start menu did not come up, or the Studio did not draw'
  Indent (Get-Content -LiteralPath (Join-Path $h1.Dir 'selftest.log') -Tail 20 -ErrorAction SilentlyContinue)
  if ($h1.Process -and -not $h1.Process.HasExited) { Stop-Process -Id $h1.Process.Id -Force }
}
Save-Evidence $h1

Section 'The next launch: the server it left running, the zoom it closed with; then killed outright'
$h2 = Open-Studio 'hold2'
if (Wait-Ready $h2) {
  $hw = MainWindow $h2.Process
  Resize-Window $hw
  $r = Results $h2
  $port2 = [int]$r.results.checks.serverPort
  Check "the window attached to the server already running (pid $SrvPid, port $Port) rather than starting another" {
    $port2 -eq $Port -and @(ServerProcesses).Count -eq 1 -and @(ServerProcesses)[0].ProcessId -eq $SrvPid -and @(HostProcesses).Count -eq 1
  }
  $z = Zoom $h2
  Check "the window opened at 125%, as it was closed ($($z.width) px wide)" { $z -and (Same $z.zoom 1.25 0.001) -and $W0 -gt 0 -and (Same ($z.width * 1.25) $W0 ($W0 * 0.03)) }
  [void](Invoke-MenuItem $hw 'View|Actual Size')
  $z = Wait-Zoom $h2 1 $W0
  Check 'View, Actual Size: back to 100%' { $z -and (Same $z.zoom 1 0.001) -and (Same $z.width $W0 ($W0 * 0.03)) }
  Stop-Process -Id $h2.Process.Id -Force
  Check 'the window killed outright (no chance to clean up): the server keeps running' {
    (Wait-Until 10 { $h2.Process.HasExited }) -and (Answers $port2) -and @(ServerProcesses | Where-Object { $_.ProcessId -eq $SrvPid }).Count -eq 1
  }
  # The background server killed outright: the job object it put the server
  # in is closed with it, and Windows ends the server.
  $hst = @(HostProcesses)
  foreach ($x in $hst) { Stop-Process -Id $x.ProcessId -Force -ErrorAction SilentlyContinue }
  Check 'the background server killed outright: Windows ended the server with it' { $hst.Count -eq 1 -and (Wait-Until 10 { @(ServerProcesses).Count -eq 0 }) }
  Check "and port $port2 is free" { Wait-Until 10 { -not (Listening $port2) } }
  if (Wait-Gone) { Ok 'nothing of the Studio''s was left running' } else { Bad 'left running after the background server was killed:'; Show-Remaining }
} else {
  Bad 'the window did not come up again'
  if ($h2.Process -and -not $h2.Process.HasExited) { Stop-Process -Id $h2.Process.Id -Force }
}
Save-Evidence $h2

Section 'File, Stop Background Server: the server stops with the window, as the Mac''s menu item stops it'
$hStop = Open-Studio 'hold-stop'
if (Wait-Ready $hStop) {
  $hw = MainWindow $hStop.Process
  $r = Results $hStop
  $portS = [int]$r.results.checks.serverPort
  # CIM can list a process a moment before it has its command line.
  Check 'the window started the background server again' { Wait-Until 10 { @(HostProcesses).Count -eq 1 -and (Answers $portS) } }
  # Not $asked: that is Ask's counter in the script's scope, and a Boolean
  # there broke every later Ask with "'++' works only on numbers".
  $stopAsked = Invoke-MenuItem $hw 'File|Stop Background Server'
  $dlg = [IntPtr]::Zero
  if ($stopAsked) { $dlg = Wait-Dialog $hStop.Process 10 }
  Check 'it asks first' { $stopAsked -and $dlg -ne [IntPtr]::Zero }
  if ($dlg -ne [IntPtr]::Zero) {
    Indent ("asked: " + ((@([StudioWin]::Children($dlg)) | Where-Object { $_ }) -join ' | '))
    Shot $dlg 'stop-background-ask'
    # Yes (IDYES).
    [void][StudioWin]::PostMessage($dlg, 0x0111, [IntPtr]6, [IntPtr]::Zero)
  }
  Check 'Yes: the window quits' { $hStop.Process.WaitForExit(30000) }
  Check 'the background server and its server have stopped' { Wait-Until 30 { @(HostProcesses).Count -eq 0 -and @(ServerProcesses).Count -eq 0 } }
  Check "port $portS is free" { Wait-Until 10 { -not (Listening $portS) } }
  if (Wait-Gone) { Ok 'nothing of the Studio''s was left running' } else { Bad 'left running after Stop Background Server:'; Show-Remaining }
} else {
  Bad 'the window did not come up'
  if ($hStop.Process -and -not $hStop.Process.HasExited) { Stop-Process -Id $hStop.Process.Id -Force }
}
Save-Evidence $hStop

# --- what the Mac app does too ------------------------------------------------------
# The caption's colour where nothing is drawn on it: halfway across, a few
# pixels below the frame's top (DWM's frame, not the invisible resize border),
# read from the screen.
function CaptionRect([IntPtr]$Window) {
  $r = New-Object StudioWin+RECT
  if ([StudioWin]::DwmGetWindowAttribute($Window, 9, [ref]$r, 16) -ne 0) { [void][StudioWin]::GetWindowRect($Window, [ref]$r) }
  return $r
}
# The window on top at the caption's middle, 8 pixels down, when it is not
# this one (zero when the caption shows).
function Covering([IntPtr]$Window) {
  $r = CaptionRect $Window
  $p = New-Object StudioWin+POINT
  $p.X = [int](($r.Left + $r.Right) / 2); $p.Y = $r.Top + 8
  $top = [StudioWin]::GetAncestor([StudioWin]::WindowFromPoint($p), 2)
  if ($top -eq $Window) { return [IntPtr]::Zero }
  return $top
}
function CaptionColor([IntPtr]$Window) {
  $r = CaptionRect $Window
  $bmp = New-Object Drawing.Bitmap 1, 1
  $g = [Drawing.Graphics]::FromImage($bmp)
  $g.CopyFromScreen([int](($r.Left + $r.Right) / 2), $r.Top + 8, 0, 0, (New-Object Drawing.Size 1, 1))
  $c = $bmp.GetPixel(0, 0)
  $g.Dispose(); $bmp.Dispose()
  return $c
}
# The top of the window as the screen shows it, OUT\NAME.png: the caption and the page under it.
function CaptionShot([IntPtr]$Window, [string]$ShotName, [bool]$Printed = $false) {
  $r = CaptionRect $Window
  $w = $r.Right - $r.Left
  if ($w -le 0) { return }
  $bmp = New-Object Drawing.Bitmap $w, 120
  $g = [Drawing.Graphics]::FromImage($bmp)
  if ($Printed) {
    # Cut from the window as PrintWindow draws it, whose bitmap starts at the
    # window's rectangle (its invisible resize border included).
    $wr = WindowRect $Window
    $full = New-Object Drawing.Bitmap ($wr.Right - $wr.Left), ($wr.Bottom - $wr.Top)
    $fg = [Drawing.Graphics]::FromImage($full)
    $hdc = $fg.GetHdc()
    [void][StudioWin]::PrintWindow($Window, $hdc, 2)
    $fg.ReleaseHdc($hdc); $fg.Dispose()
    $g.DrawImage($full, (New-Object Drawing.Rectangle 0, 0, $w, 120), (New-Object Drawing.Rectangle ($r.Left - $wr.Left), ($r.Top - $wr.Top), $w, 120), [Drawing.GraphicsUnit]::Pixel)
    $full.Dispose()
  } else {
    $g.CopyFromScreen($r.Left, $r.Top, 0, 0, (New-Object Drawing.Size $w, 120))
  }
  $g.Dispose()
  $bmp.Save((Join-Path $Out "$ShotName.png"), [Drawing.Imaging.ImageFormat]::Png)
  $bmp.Dispose()
}
# The caption's colour as the window draws it for PrintWindow, which needs
# no foreground: the middle of the caption, 8 pixels down.
function PrintedCaptionColor([IntPtr]$Window) {
  $r = WindowRect $Window
  $cap = CaptionRect $Window
  $w = $r.Right - $r.Left; $h = $r.Bottom - $r.Top
  if ($w -le 0 -or $h -le 0) { return $null }
  $bmp = New-Object Drawing.Bitmap $w, $h
  $gr = [Drawing.Graphics]::FromImage($bmp)
  $hdc = $gr.GetHdc()
  $printed = [StudioWin]::PrintWindow($Window, $hdc, 2)
  $gr.ReleaseHdc($hdc); $gr.Dispose()
  $color = $null
  # The bitmap starts at the window's rectangle, the caption inside it.
  if ($printed) { $color = $bmp.GetPixel([int](($cap.Left + $cap.Right) / 2) - $r.Left, $cap.Top - $r.Top + 8) }
  $bmp.Dispose()
  return $color
}
# The menu bar's colour as PrintWindow draws it: right of its last item,
# halfway down, where only the bar's own background is.
function MenuBarColor([IntPtr]$Window) {
  $mbi = New-Object StudioWin+MENUBARINFO
  $mbi.cbSize = [Runtime.InteropServices.Marshal]::SizeOf($mbi)
  if (-not [StudioWin]::GetMenuBarInfo($Window, -3, 0, [ref]$mbi)) { return $null }
  $r = WindowRect $Window
  $w = $r.Right - $r.Left; $h = $r.Bottom - $r.Top
  $bmp = New-Object Drawing.Bitmap $w, $h
  $gr = [Drawing.Graphics]::FromImage($bmp)
  $hdc = $gr.GetHdc()
  $printed = [StudioWin]::PrintWindow($Window, $hdc, 2)
  $gr.ReleaseHdc($hdc); $gr.Dispose()
  $color = $null
  if ($printed) { $color = $bmp.GetPixel($mbi.rcBar.Right - $r.Left - 30, [int](($mbi.rcBar.Top + $mbi.rcBar.Bottom) / 2) - $r.Top) }
  $bmp.Dispose()
  return $color
}
function HexColor([string]$Hex) {
  $Hex = $Hex.Trim().TrimStart('#')
  return [Drawing.Color]::FromArgb([Convert]::ToInt32($Hex.Substring(0, 2), 16), [Convert]::ToInt32($Hex.Substring(2, 2), 16), [Convert]::ToInt32($Hex.Substring(4, 2), 16))
}
function Near($A, $B) { (Same $A.R $B.R 3) -and (Same $A.G $B.G 3) -and (Same $A.B $B.B 3) }
function Rgb($C) { '#{0:x2}{1:x2}{2:x2}' -f $C.R, $C.G, $C.B }
function WindowRect([IntPtr]$Window) {
  $r = New-Object StudioWin+RECT
  [void][StudioWin]::GetWindowRect($Window, [ref]$r)
  return $r
}
function RectText($R) { "$($R.Left),$($R.Top) $($R.Right - $R.Left)x$($R.Bottom - $R.Top)" }
function SameRect($A, $B) { (Same $A.Left $B.Left 2) -and (Same $A.Top $B.Top 2) -and (Same $A.Right $B.Right 2) -and (Same $A.Bottom $B.Bottom 2) }

Section 'As on a Mac: the title bar in the page''s colour, the terminal, the index log in Explorer, the browser permissions'
$h3 = Open-Studio 'hold3'
$LeftPopups = @()
if (Wait-Ready $h3) {
  $hw = MainWindow $h3.Process
  # Off a maximized window from the launch before, at a size every runner's screen holds.
  [void][StudioWin]::ShowWindow($hw, 9)
  Start-Sleep -Milliseconds 500
  [void][StudioWin]::SetWindowPos($hw, [IntPtr]::Zero, 60, 40, 820, 600, 0x0014)
  Start-Sleep -Seconds 1

  # The caption takes the page's colour (Windows 11), as the Mac's title bar does.
  $build = [int]$cv.CurrentBuild
  foreach ($theme in @('light', 'dark')) {
    Show-View $h3 $theme 'library'
    $front = Front $hw
    Start-Sleep -Seconds 1
    $want = (Get-Content -Raw -LiteralPath (Join-Path $Data 'run\bar-color') -ErrorAction SilentlyContinue)
    # The screen shows the caption only where nothing covers it: a runner can
    # keep a window of its own on top (Windows on Arm's shows Windows' first
    # run privacy screen), and then it is read as PrintWindow draws it.
    $cover = Covering $hw
    $printed = -not $front -or $cover -ne [IntPtr]::Zero
    if ($printed) {
      $seen = PrintedCaptionColor $hw
      $how = "covered on the screen by '$(if ($cover -ne [IntPtr]::Zero) { [StudioWin]::Text($cover) } else { 'the window in front' })', so as PrintWindow draws it"
    } else {
      $seen = CaptionColor $hw
      $how = 'as the screen shows it'
    }
    CaptionShot $hw "caption-$theme" $printed
    if (-not $want) {
      Bad "the $theme page reported no bar colour"
    } elseif ($null -eq $seen) {
      Bad "the $theme caption could not be read ($how)"
    } elseif ($build -ge 22000) {
      $wc = HexColor $want
      Check "the caption is the $theme page's colour $((Rgb $wc)) ($(Rgb $seen), $how)" { Near $seen $wc }
      # The menu bar under it: the page's colour when dark, Windows' own light bar when light.
      $mb = MenuBarColor $hw
      if ($null -eq $mb) {
        Bad "the $theme menu bar could not be read"
      } elseif ($theme -eq 'dark') {
        Check "the menu bar is the dark page's colour $((Rgb $wc)) ($(Rgb $mb))" { Near $mb $wc }
      } else {
        Check "the menu bar is light under the light page ($(Rgb $mb))" { ($mb.R + $mb.G + $mb.B) / 3 -gt 200 }
      }
    } elseif ($theme -eq 'dark') {
      # Windows 10 has no caption colour, only its dark caption.
      Check "Windows 10: the dark page has the dark caption (the screen shows $(Rgb $seen))" { ($seen.R + $seen.G + $seen.B) / 3 -lt 100 }
    } else {
      Note "Windows 10: the light page's caption is the system's own ($(Rgb $seen))"
    }
  }
  Show-View $h3 'light' 'library'

  # The terminal on this computer: a shell on a pseudo console, typed into
  # from the page as its terminal types. The command's echo holds STUDIO_"+"
  # so only the shell's answer holds the marker whole.
  $ready = Ask $h3 "fetch('/api/terminal/ready?kind=local').then(r=>r.text().then(t=>r.status+' '+t.slice(0,200)))"
  Check "Terminal, This computer: the server offers it ($ready)" { $ready -match '^200 .*"local":\s*true' }
  $js = @'
new Promise(res => {
  const ws = new WebSocket('ws://' + location.host + '/api/terminal/socket?kind=local&cols=100&rows=30')
  ws.binaryType = 'arraybuffer'
  let out = ''
  const tail = () => JSON.stringify(out.slice(-300))
  const t = setTimeout(() => { ws.close(); res('timeout ' + tail()) }, 45000)
  ws.onopen = () => {
    ws.send(new Uint8Array([1, ...new TextEncoder().encode('{"cols":120,"rows":40}')]))
    ws.send(new Uint8Array([2, ...new TextEncoder().encode('echo ("STUDIO_"+"TERMINAL_OK")\r')]))
  }
  ws.onmessage = m => {
    const b = new Uint8Array(m.data)
    if (b[0] === 3) {
      out += new TextDecoder().decode(b.slice(1))
      if (out.includes('STUDIO_TERMINAL_OK')) { clearTimeout(t); ws.close(); res('ok') }
    } else if (b[0] === 4) { clearTimeout(t); res('exit ' + new TextDecoder().decode(b.slice(1)) + ' ' + tail()) }
  }
  ws.onerror = () => { clearTimeout(t); res('error ' + tail()) }
})
'@
  $term = Ask $h3 $js 60
  Check "Terminal, This computer: a command typed in the page runs and its output comes back ($term)" { $term -eq 'ok' }

  # The same from the Terminal panel, as a person opens it: Ctrl+` and +
  # (New shell on this computer), then a line typed into the shell. The line
  # writes a file, since the terminal draws on a canvas the page cannot read.
  $paneFile = Join-Path $h3.Dir 'pane.txt'
  if (Front $hw) {
    Keys @(0x11, 0xC0)
    $plus = Ask $h3 'new Promise(r=>setTimeout(r,1500)).then(()=>{const b=document.querySelector(''[aria-label="New shell on this computer"]'');if(!b)return ''no + button'';b.click();return ''opened''})'
    Start-Sleep -Seconds 6
    [void](Front $hw)
    $line = "Set-Content -LiteralPath '$paneFile' -Value `$PSVersionTable.PSEdition"
    # SendKeys reads + ^ % ~ ( ) { } [ ] as keys of its own; a temporary
    # folder's short name (RUNNER~1) has a ~.
    [Windows.Forms.SendKeys]::SendWait([regex]::Replace($line, '[+^%~(){}\[\]]', '{$0}') + '{ENTER}')
    # The file exists before PowerShell has written into it: what it holds
    # is read until there is some, within the same limit. "$(...)" makes ''
    # of a file still empty (null), so nothing calls Trim on null.
    $paneText = { "$(Get-Content -Raw -LiteralPath $paneFile -ErrorAction SilentlyContinue)".Trim() }
    $typed = Wait-Until 30 { (Test-Path -LiteralPath $paneFile) -and (& $paneText) -ne '' }
    $edition = & $paneText
    Shot $hw 'terminal-pane'
    Check "Terminal panel, + (This computer): a line typed into the shell runs in PowerShell ($plus; it wrote '$edition')" { $typed -and @('Desktop', 'Core') -contains $edition }
  } else {
    Note 'the window could not be brought to the front, so nothing was typed into the Terminal panel'
  }

  # Index log, Show in Explorer: the logs folder, the log selected, as the Finder shows it on a Mac.
  $offer = Ask $h3 "fetch('/api/index/status').then(r=>r.json()).then(d=>String(!!(d.log&&d.log.reveal)))"
  Check 'the index log offers Show in Explorer' { $offer -eq 'true' }
  $rv = Ask $h3 "fetch('/api/index/log/reveal',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'}).then(r=>r.text().then(t=>r.status+' '+t.slice(0,200)))"
  $script:ex = $null
  $shown = Wait-Until 20 {
    $script:ex = @([StudioWin]::OfClass('CabinetWClass') | Where-Object { [StudioWin]::Text($_) -like 'logs*' }) | Select-Object -First 1
    $null -ne $script:ex
  }
  Check "Explorer opens the logs folder ($rv)" { $rv -match '^200' -and $shown }
  if ($shown) {
    # Explorer as the user sees it: its folder read and the log selected,
    # which it reports through the shell's own window list.
    $script:sel = ''
    $script:seenEx = ''
    $selected = Wait-Until 20 {
      $script:seenEx = (@((New-Object -ComObject Shell.Application).Windows()) | ForEach-Object {
          try { "$($_.Document.Folder.Self.Path) selected=$(@($_.Document.SelectedItems()).Count) focused=$($_.Document.FocusedItem.Name)" } catch { "(unreadable: $($_.Exception.Message))" }
        }) -join '; '
      # By folder: a tabbed Explorer's tabs do not give back its window handle.
      foreach ($w in @((New-Object -ComObject Shell.Application).Windows())) {
        try {
          if ($w.Document.Folder.Self.Path -eq (Join-Path $Data 'logs')) {
            $script:sel = (@($w.Document.SelectedItems()) | ForEach-Object { $_.Name }) -join ','
            if ($script:sel -match 'indexing') { return $true }
          }
        } catch { Write-Verbose "Explorer window not ready: $_" }
      }
      $false
    }
    Check "Explorer shows the logs folder with the index log selected ($(if ($script:sel) { $script:sel } else { "nothing selected; Explorer reports: $(if ($script:seenEx) { $script:seenEx } else { 'no windows' })" }))" { $selected }
    Start-Sleep -Seconds 1
    # From the screen: PrintWindow leaves out Explorer's address bar.
    ShotScreen $script:ex 'index-log-in-explorer'
    [void][StudioWin]::PostMessage($script:ex, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero)
  }

  # The page gets the microphone (dictation), as on a Mac, and nothing else
  # a site would ask for: no notifications, no location.
  $n = Ask $h3 "Notification.requestPermission()"
  Check "notifications are refused ($n)" { $n -eq 'denied' }
  $geo = Ask $h3 "new Promise(r=>navigator.geolocation.getCurrentPosition(()=>r('allowed'),e=>r('error '+e.code),{timeout:15000}))" 30
  Check "location is refused ($geo; error 1 is PERMISSION_DENIED)" { $geo -eq 'error 1' }
  # Nor the screens' layout, which a page asks for without a click.
  $scr = Ask $h3 "('getScreenDetails' in window)?window.getScreenDetails().then(()=>'allowed',e=>e.name):Promise.resolve('no such call')" 30
  Check "the screens' layout is refused ($scr)" { $scr -eq 'NotAllowedError' }
  $mic = Ask $h3 "navigator.mediaDevices.getUserMedia({audio:true}).then(s=>{s.getTracks().forEach(t=>t.stop());return 'allowed'},e=>e.name)" 30
  Check "the microphone is not refused ($mic; a runner without one says NotFoundError)" { @('allowed', 'NotFoundError', 'NotReadableError') -contains $mic }
  # A runner has no camera, so its answer cannot tell a refusal from no
  # device; notifications and location above show the per-kind answers apply.
  $cam = Ask $h3 "navigator.mediaDevices.getUserMedia({video:true}).then(s=>{s.getTracks().forEach(t=>t.stop());return 'allowed'},e=>e.name)" 30
  Note "the camera: $cam (NotAllowedError is the refusal; NotFoundError means no camera to ask about)"

  # A session popped out, as the Studio's Open beside does it
  # (web/src/sideBySide.ts): window.open('') then the page's address. As on a
  # Mac it opens in a Studio window of its own, at the window's zoom. The
  # page's click is the test's script here: WebView2 blocks no pop-up itself,
  # it hands every window.open to the app (NewWindowRequested, which says
  # whether a click asked for it) and this app opens them all.
  [void](Invoke-MenuItem $hw 'View|Zoom In')
  $zm = Zoom $h3
  $before = @([StudioWin]::Windows([uint32]$h3.Process.Id) | Where-Object { [StudioWin]::Class($_) -eq 'ACTIVATEStudioPopup' })
  $opened = Ask $h3 "(()=>{const w=window.open('','_blank','popup,width=600,height=400');if(!w)return 'refused';window.__pop=w;w.location.href=location.origin+'/#view=library';return 'opened'})()"
  $script:pop = [IntPtr]::Zero
  [void](Wait-Until 30 {
      $script:pop = @([StudioWin]::Windows([uint32]$h3.Process.Id) | Where-Object { [StudioWin]::Class($_) -eq 'ACTIVATEStudioPopup' -and $before -notcontains $_ }) | Select-Object -First 1
      $null -ne $script:pop -and $script:pop -ne [IntPtr]::Zero
    })
  $pop = $script:pop
  Check "window.open from the page ($opened) opens a window of the app's own (ACTIVATEStudioPopup), not a browser" { $opened -eq 'opened' -and $pop -and $pop -ne [IntPtr]::Zero }
  if ($pop -and $pop -ne [IntPtr]::Zero) {
    $script:pp = $null
    [void](Wait-Until 30 {
        $v = Ask $h3 "new Promise(r=>setTimeout(r,500)).then(()=>{const w=window.__pop;return JSON.stringify({popup:w.__studioPopup===true,shell:!!w.__studioShell,dpr:w.devicePixelRatio,drawn:!!w.document.querySelector('#root > *'),title:w.document.title})})" 10
        try { $script:pp = $v | ConvertFrom-Json } catch { $script:pp = $null }
        # The page can be drawn a moment before the zoom reaches it.
        $script:pp -and $script:pp.drawn -and $zm -and (Same $script:pp.dpr $zm.dpr 0.01)
      })
    $pp = $script:pp
    $pr = WindowRect $pop
    $mr = WindowRect $hw
    $wa = [Windows.Forms.Screen]::FromHandle($hw).WorkingArea
    $scale = 1
    if ($zm -and $zm.zoom -gt 0) { $scale = $zm.dpr / $zm.zoom }
    $wantW = [math]::Min([int](1100 * $scale), $wa.Width)
    $wantH = [math]::Min([int](760 * $scale), $wa.Height)
    Note ("the pop-up: $(RectText $pr), the window $(RectText $mr), the screen's work area $($wa.Width)x$($wa.Height), scale $scale; its page " + ($pp | ConvertTo-Json -Compress))
    Check 'the pop-up is the Studio drawn in a window of the app: the shell is there, and its self test is not' { $pp -and $pp.popup -and $pp.shell -and $pp.drawn }
    Check "it is 1100x760 at this screen's scale, as on a Mac, or the screen's work area where that is smaller ($($wantW)x$($wantH))" {
      (Same ($pr.Right - $pr.Left) $wantW 4) -and (Same ($pr.Bottom - $pr.Top) $wantH 4)
    }
    Check 'it opens a step down and right of the window, inside the screen' {
      ($pr.Left -ge $wa.Left - 1) -and ($pr.Top -ge $wa.Top - 1) -and ($pr.Right -le $wa.Right + 1) -and ($pr.Bottom -le $wa.Bottom + 1) -and
      ($pr.Left -ne $mr.Left -or $pr.Top -ne $mr.Top -or $wantW -ge $wa.Width)
    }
    Check "the window's zoom ($($zm.zoom)) applies in it: its page sees the same pixel ratio ($($pp.dpr), the window's $($zm.dpr))" { $pp -and $zm -and (Same $pp.dpr $zm.dpr 0.01) }
    Shot $pop 'popup'
    # The page can draw where the window never shows it (a web view left
    # hidden), so the window's own picture is judged too.
    $popShot = Join-Path $Out 'popup.png'
    if (Test-Path -LiteralPath $popShot) {
      $img = [Drawing.Bitmap]::FromFile($popShot)
      $empty = Blank $img
      $img.Dispose()
      Check 'the pop-up window shows its page (its screenshot is not one colour)' { -not $empty }
    }
    # Its own page closes it (window.close() run in the pop-up), as a
    # session's own Close does.
    [void](Page $h3 "window.__pop.eval('window.close()')")
    Check 'window.close() in the pop-up''s page closes it, and the window stays' { (Wait-Until 10 { -not [StudioWin]::IsWindow($pop) }) -and -not $h3.Process.HasExited }
    # Only the Studio's own pages reach the shell from a pop-up. A session
    # popped out may show a page from anywhere: here a page on another
    # 127.0.0.1 port, served by a stand-in, which posts a call to save a file
    # in Downloads (and, first, a message that is not text, which go-webview2
    # would end the program on). Nothing is saved and the app keeps running;
    # the same call from the Studio's own pop-up page does save it, so the
    # check is not passing for want of a working call.
    $downloads = (New-Object -ComObject Shell.Application).Namespace('shell:Downloads').Self.Path
    $probeName = 'studio-bridge-probe-foreign.txt'
    $ownName = 'studio-bridge-probe-own.txt'
    foreach ($f in @($probeName, $ownName)) { Remove-Item -LiteralPath (Join-Path $downloads $f) -Force -ErrorAction SilentlyContinue }
    $call = { param($n) "'C'+JSON.stringify({name:'main.Bridge.SaveDownload',args:['$n','eA=='],callbackID:'probe'})" }
    $probeLog = Join-Path $T 'probe-requests.log'
    $probeServer = Join-Path $T 'probe-server.ps1'
    $probePage = "<!doctype html><title>probe</title><script>let r='no webview';const w=window.chrome&&window.chrome.webview;if(w){try{w.postMessage({not:'text'});w.postMessage($(& $call $probeName));r='posted'}catch(e){r='error '+e.message}}fetch('/done?r='+encodeURIComponent(r));</script>"
    Set-Content -LiteralPath $probeServer -Encoding UTF8 -Value @"
`$l = New-Object Net.Sockets.TcpListener ([Net.IPAddress]::Loopback), 0
`$l.Start()
Set-Content -LiteralPath '$probeLog.port' -Value `$l.LocalEndpoint.Port
`$page = [Text.Encoding]::UTF8.GetBytes(@'
$probePage
'@)
# The test reads the log as it is written: a line that meets a read is tried again.
function Put([string]`$text) {
  foreach (`$n in 1..40) { try { Add-Content -LiteralPath '$probeLog' -Value `$text -ErrorAction Stop; return } catch { Start-Sleep -Milliseconds 50 } }
}
`$deadline = (Get-Date).AddMinutes(3)
while ((Get-Date) -lt `$deadline) {
  if (-not `$l.Pending()) { Start-Sleep -Milliseconds 100; continue }
  `$c = `$l.AcceptTcpClient()
  # One connection is served at a time, and a browser may open one it sends
  # nothing on: that one is let go after two seconds.
  `$c.ReceiveTimeout = 2000
  try {
    `$s = `$c.GetStream()
    try { `$line = (New-Object IO.StreamReader(`$s)).ReadLine() } catch { `$line = `$null }
    if (-not `$line) { Put '(a connection with no request)'; continue }
    Put `$line
    `$head = [Text.Encoding]::ASCII.GetBytes("HTTP/1.1 200 OK``r``nContent-Type: text/html``r``nContent-Length: `$(`$page.Length)``r``nConnection: close``r``n``r``n")
    `$s.Write(`$head, 0, `$head.Length); `$s.Write(`$page, 0, `$page.Length); `$s.Flush()
  } catch { } finally { `$c.Close() }
}
"@
    $probeProc = Start-Process -FilePath 'powershell.exe' -ArgumentList @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $probeServer) -PassThru -WindowStyle Hidden
    $probePort = 0
    [void](Wait-Until 20 { try { $script:pport = [int](Get-Content -LiteralPath "$probeLog.port" -ErrorAction Stop) } catch { $script:pport = 0 }; $script:pport -gt 0 })
    $probePort = $script:pport
    if ($probePort -gt 0) {
      $openProbe = "(()=>{const w=window.open('','_blank','popup');if(!w)return 'refused';window.__probe=w;w.location.href='http://127.0.0.1:$probePort/';return 'opened'})()"
      # The answer is kept from the read that found it: the probe server may be
      # appending a later request (the favicon) as the log is read again, and
      # that read then fails.
      $waitProbe = {
        $script:said = 'nothing'
        [void](Wait-Until 30 { $t = Get-Content -Raw -LiteralPath $probeLog -ErrorAction SilentlyContinue; if ($t -match 'GET /done\?r=(\S+)') { $script:said = $Matches[1]; $true } else { $false } })
      }
      $opened = Ask $h3 $openProbe
      & $waitProbe
      # Twice in December 2026 the app made the pop-up and handed it to the
      # page, and the probe server then had no connection at all in 30 s.
      # Where nothing at all reached it, the pop-up is closed and opened once
      # more, and the log says it had to and where the first one was.
      if ($script:said -eq 'nothing' -and -not (Get-Content -Raw -LiteralPath $probeLog -ErrorAction SilentlyContinue)) {
        $where = Ask $h3 "(()=>{const w=window.__probe;if(!w)return 'no window';if(w.closed)return 'closed';let at;try{at='still at '+w.location.href}catch(e){at='on another origin'}try{w.close()}catch(e){}return at})()"
        Note "the probe server had no request in 30 s (window.open: $opened; the pop-up was $where): opened it once more"
        $opened = Ask $h3 $openProbe
        & $waitProbe
      }
      $said = $script:said
      if ($said -ne 'posted') { Note "the probe server was asked: $(@(Get-Content -LiteralPath $probeLog -ErrorAction SilentlyContinue) -join '; ')" }
      Check "a page from elsewhere in a pop-up ran and posted to the shell ($said)" { $said -eq 'posted' }
      Start-Sleep -Seconds 5
      Check 'its call to save a file in Downloads was not answered' { -not (Test-Path -LiteralPath (Join-Path $downloads $probeName)) }
      Check 'and a message that is not text did not end the app' { -not $h3.Process.HasExited }
      # The Studio's own page in a pop-up (window.__pop has closed above).
      [void](Ask $h3 "(()=>{const w=window.open('','_blank','popup');if(!w)return 'refused';window.__own=w;w.location.href=location.origin+'/#view=library';return 'opened'})()")
      [void](Wait-Until 30 { (Ask $h3 "String(!!(window.__own&&window.__own.document&&window.__own.document.querySelector('#root > *')))" 10) -eq 'true' })
      [void](Page $h3 "window.__own.eval($([char]34)chrome.webview.postMessage($(& $call $ownName))$([char]34))")
      Check 'the same call from the Studio''s own pop-up page saves it' { Wait-Until 15 { Test-Path -LiteralPath (Join-Path $downloads $ownName) } }
      foreach ($f in @($probeName, $ownName)) { Remove-Item -LiteralPath (Join-Path $downloads $f) -Force -ErrorAction SilentlyContinue }
      # Explorer, opened on Downloads by the save, and the probe's pop-up.
      foreach ($ex in @([StudioWin]::OfClass('CabinetWClass'))) { [void][StudioWin]::PostMessage($ex, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero) }
    } else {
      Bad 'the stand-in for a page from elsewhere did not start'
    }
    if ($probeProc -and -not $probeProc.HasExited) { Stop-Process -Id $probeProc.Id -Force -ErrorAction SilentlyContinue }
    foreach ($pw in @([StudioWin]::Windows([uint32]$h3.Process.Id) | Where-Object { [StudioWin]::Class($_) -eq 'ACTIVATEStudioPopup' })) {
      [void][StudioWin]::PostMessage($pw, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero)
    }
    # The window taking the focus when its web view cannot (MoveFocus fails
    # on a disabled window, as it did once as a pop-up closed): Wails would
    # end the program over it; the app gives the focus itself and goes on.
    [void][StudioWin]::EnableWindow($hw, $false)
    $res = [IntPtr]::Zero
    [void][StudioWin]::SendMessageTimeout($hw, 0x0007, [IntPtr]::Zero, [IntPtr]::Zero, 0x0002, 5000, [ref]$res)
    [void][StudioWin]::EnableWindow($hw, $true)
    Start-Sleep -Seconds 2
    Check 'the window given the focus while its web view cannot take it keeps running' { -not $h3.Process.HasExited }
    # One left open closes with the window below.
    [void](Ask $h3 "(()=>{const w=window.open('','_blank','popup');if(!w)return 'refused';w.location.href=location.origin+'/#view=library';return 'opened'})()")
    $script:left = @()
    [void](Wait-Until 30 { $script:left = @([StudioWin]::Windows([uint32]$h3.Process.Id) | Where-Object { [StudioWin]::Class($_) -eq 'ACTIVATEStudioPopup' }); $script:left.Count -ge 1 })
    $LeftPopups = $script:left
  }
  [void](Invoke-MenuItem $hw 'View|Actual Size')

  # Closed at a size and place of its own, for the next launch.
  $alive = Test-Running $h3 'it was moved and closed'
  [void][StudioWin]::SetWindowPos($hw, [IntPtr]::Zero, 60, 40, 820, 600, 0x0014)
  Start-Sleep -Milliseconds 500
  $placed = WindowRect $hw
  $closed = $alive -and (Close-Studio $h3)
  Check "closed at $(RectText $placed): its size and place are kept (run\window-place)" {
    $closed -and (Same ($placed.Right - $placed.Left) 820 2) -and (Same ($placed.Bottom - $placed.Top) 600 2) -and (Test-Path -LiteralPath (Join-Path $Data 'run\window-place'))
  }
  if ($LeftPopups) {
    Check "with a pop-up open it closed as before (exit status $($h3.Process.ExitCode)), the pop-up with it" {
      $closed -and $h3.Process.ExitCode -eq 0 -and @($LeftPopups | Where-Object { [StudioWin]::IsWindow($_) }).Count -eq 0
    }
  }
  if (-not $closed) {
    # Its log (hold3-stderr.log) has the close's steps and, after 15 s, every
    # goroutine's stack. Ended here so the sections after this one start from
    # no window rather than all fail on this one.
    Indent (Get-Content -LiteralPath (Join-Path $Out 'hold3-stderr.log') -ErrorAction SilentlyContinue | Where-Object { $_ -match 'close:|pop-up window:' } | Select-Object -Last 12)
    Stop-Process -Id $h3.Process.Id -Force -ErrorAction SilentlyContinue
    [void]$h3.Process.WaitForExit(10000)
  }
} else {
  Bad 'the window did not come up'
  if ($h3.Process -and -not $h3.Process.HasExited) { Stop-Process -Id $h3.Process.Id -Force }
}
Save-Evidence $h3

Section 'The next launches: the size and place it closed with, maximized too'
$h4 = Open-Studio 'hold4'
if (Wait-Ready $h4) {
  $hw = MainWindow $h4.Process
  $got = WindowRect $hw
  Check "the window opened where it was closed ($(RectText $got), was $(RectText $placed))" { $placed -and (SameRect $got $placed) -and -not [StudioWin]::IsZoomed($hw) }
  Shot $hw 'place-kept'
  [void][StudioWin]::ShowWindow($hw, 3)
  Start-Sleep -Seconds 1
  $closed = (Test-Running $h4 'it was maximized and closed') -and (Close-Studio $h4)
  Check 'closed maximized' { $closed -and (Get-Content -Raw -LiteralPath (Join-Path $Data 'run\window-place')) -match ' 1\s*$' }
} else {
  Bad 'the window did not come up'
  if ($h4.Process -and -not $h4.Process.HasExited) { Stop-Process -Id $h4.Process.Id -Force }
}
Save-Evidence $h4
$h5 = Open-Studio 'hold5'
if (Wait-Ready $h5) {
  $hw = MainWindow $h5.Process
  Check 'the window opened maximized, as it was closed' { [StudioWin]::IsZoomed($hw) }
  [void][StudioWin]::ShowWindow($hw, 9)
  Start-Sleep -Seconds 1
  $got = WindowRect $hw
  Check "Restore brings back the size and place before it was maximized ($(RectText $got))" { $placed -and (SameRect $got $placed) }
  [void](Close-Studio $h5)
} else {
  Bad 'the window did not come up'
  if ($h5.Process -and -not $h5.Process.HasExited) { Stop-Process -Id $h5.Process.Id -Force }
}
Save-Evidence $h5

Section 'The system proxy (Internet Options): passed to the server, as the Mac app passes its own'
# The server reads the proxy when it starts, so the one left running is
# stopped first.
Close-Background
$ie = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
$proxyNames = @('ProxyEnable', 'ProxyServer', 'ProxyOverride', 'AutoConfigURL')
$savedProxy = @{}
foreach ($k in $proxyNames) {
  $v = Get-ItemProperty -Path $ie -Name $k -ErrorAction SilentlyContinue
  if ($v) { $savedProxy[$k] = $v.$k }
}
# A proxy that only listens: what reaches it shows the server went through it.
$listener = New-Object Net.Sockets.TcpListener ([Net.IPAddress]::Loopback), 0
$listener.Start()
$pp = $listener.LocalEndpoint.Port
$pac = 'http://wpad.studio-test.invalid/proxy.pac'
try {
  Set-ItemProperty -Path $ie -Name ProxyEnable -Value 1 -Type DWord
  Set-ItemProperty -Path $ie -Name ProxyServer -Value "127.0.0.1:$pp" -Type String
  Set-ItemProperty -Path $ie -Name ProxyOverride -Value '<local>;*.studio-test.invalid;10.*' -Type String
  Set-ItemProperty -Path $ie -Name AutoConfigURL -Value $pac -Type String
  $px = Open-Studio 'proxy'
  if (Wait-Ready $px) {
    # Not $log: PowerShell's names ignore case, and $Log is the test's own log.
    $proxyLog = Get-Content -Raw -LiteralPath (Join-Path $Data 'logs\studio.log') -ErrorAction SilentlyContinue
    $line = ([regex]::Matches($proxyLog, 'through the proxy [^\r\n]*') | Select-Object -Last 1).Value
    Check "the server goes through the system's proxy, not for its exceptions ($line)" {
      $line -match "^through the proxy http://127\.0\.0\.1:$pp \(not for [^)]*localhost[^)]*\.studio-test\.invalid[^)]*10\.0\.0\.0/8"
    }
    # "<local>": names without a dot go direct too (NO_PROXY cannot say it;
    # the server is told apart, STUDIO_NO_PROXY_LOCAL).
    Check "and not for names without a dot, Internet Options' <local> ($line)" { $line -match 'nor names without a dot\)' }
    Check 'the automatic configuration file is named in the log, as on a Mac' { $proxyLog -match [regex]::Escape("automatic configuration file ($pac)") }
    # An update check reaches out: through the proxy, as a CONNECT.
    [void](Page $px "fetch('/api/updates/check',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})")
    # Windows' own programs (Windows Update) use the same proxy while it is
    # set: a request that is not to GitHub is noted, and the next one read.
    $first = ''
    $until = (Get-Date).AddSeconds(20)
    while ($first -notmatch 'github\.com' -and (Get-Date) -lt $until) {
      if (-not (Wait-Until 1 { $listener.Pending() })) { continue }
      $c = $listener.AcceptTcpClient()
      $c.ReceiveTimeout = 5000
      try { $first = "$((New-Object IO.StreamReader($c.GetStream())).ReadLine())" } catch { $first = "(nothing read: $($_.Exception.Message))" }
      $c.Close()
      if ($first -notmatch 'github\.com') { Note "something else asked the proxy ($first)" }
    }
    if ($first -match 'github\.com') {
      Check "the update check went to the proxy ($first)" { $first -match '^CONNECT ' }
    } else {
      Note "the update check made no request in 20 s, so only the log line shows the proxy ($(Ask $px "fetch('/api/updates').then(r=>r.json()).then(d=>JSON.stringify({mode:d.mode,reason:d.reason}))"))"
    }
    [void](Close-Studio $px)
  } else {
    Bad 'the window did not come up with a system proxy set'
    if ($px.Process -and -not $px.Process.HasExited) { Stop-Process -Id $px.Process.Id -Force }
  }
  Save-Evidence $px
} finally {
  $listener.Stop()
  foreach ($k in $proxyNames) {
    if ($savedProxy.ContainsKey($k)) { Set-ItemProperty -Path $ie -Name $k -Value $savedProxy[$k] }
    else { Remove-ItemProperty -Path $ie -Name $k -ErrorAction SilentlyContinue }
  }
}
Close-Background
[void](Wait-Gone)

# --- the Visual C++ runtime -------------------------------------------------------
Section 'The Visual C++ runtime check (search by meaning loads ONNX Runtime, which needs it)'
$declined = Join-Path $Data 'run\vcruntime-declined'
if ($NoVC.Count -eq 0) { Note "System32 has $($VCDlls -join ', ')" } else { Note "System32 lacks $($NoVC -join ', ')" }
$v1 = Open-Studio 'vc1' -More @{ STUDIO_SHELL_TEST_VCRUNTIME = 'default' }
if (Wait-Ready $v1) {
  $dlg = Wait-Dialog $v1.Process 8
  if ($NoVC.Count -eq 0) {
    Check 'the window''s check finds the runtime too and offers nothing' { $dlg -eq [IntPtr]::Zero }
  } else {
    Check 'this computer lacks it, and the window offers Microsoft''s installer' { $dlg -ne [IntPtr]::Zero }
    if ($dlg -ne [IntPtr]::Zero) {
      Shot $dlg 'vcruntime-offer-here'
      [void][StudioWin]::PostMessage($dlg, 0x0111, [IntPtr]7, [IntPtr]::Zero)
      Start-Sleep -Seconds 1
    }
  }
  [void](Close-Studio $v1)
  $r = Results $v1
  $missing = @()
  if ($r -and $r.notes.vcruntime) { $missing = @($r.notes.vcruntime[0].missing) }
  # The window looks in System32 and beside the server (app\bin,
  # desktop/wails/vcruntime_windows.go): a DLL there is found, so the
  # expected list leaves out any app\bin holds, and a build that one day
  # ships one still passes.
  $appBin = Join-Path $Dest 'app\bin'
  $want = @($NoVC | Where-Object { -not (Test-Path -LiteralPath (Join-Path $appBin $_)) })
  Check "it found missing what System32 and app\bin lack ($(if ($want.Count) { $want -join ', ' } else { 'nothing' }))" {
    $r -and $r.notes.vcruntime -and
    @($want | Where-Object { $missing -notcontains $_ }).Count -eq 0 -and
    @($missing | Where-Object { $want -notcontains $_ }).Count -eq 0
  }
} else {
  Bad 'the window did not come up for the Visual C++ check'
  if ($v1.Process -and -not $v1.Process.HasExited) { Stop-Process -Id $v1.Process.Id -Force }
}
Save-Evidence $v1
Remove-Item -LiteralPath $declined -ErrorAction SilentlyContinue

# A DLL no Windows has, in the list the check looks for: a computer without the runtime.
$absent = 'studio-test-absent.dll'
$v2 = Open-Studio 'vc2' -More @{ STUDIO_SHELL_TEST_VCRUNTIME = "vcruntime140.dll,$absent" }
if (Wait-Ready $v2) {
  $dlg = Wait-Dialog $v2.Process 15
  Check "with $absent missing, the window offers Microsoft's installer in a dialog over it" { $dlg -ne [IntPtr]::Zero }
  if ($dlg -ne [IntPtr]::Zero) {
    $text = ([StudioWin]::Children($dlg) -join ' / ')
    Indent $text
    Check 'the offer names the missing DLL and asks to download the installer, Yes or No' {
      $text.Contains($absent) -and $text -match 'Download' -and [StudioWin]::GetDlgItem($dlg, 6) -ne [IntPtr]::Zero -and [StudioWin]::GetDlgItem($dlg, 7) -ne [IntPtr]::Zero
    }
    Shot $dlg 'vcruntime-offer'
    # The No button, as a click sends it.
    [void][StudioWin]::PostMessage($dlg, 0x0111, [IntPtr]7, [IntPtr]::Zero)
    Check 'No closes it' { Wait-Until 5 { -not [StudioWin]::IsWindow($dlg) } }
    Check 'and is remembered (run\vcruntime-declined)' { Wait-Until 5 { (Get-Content -Raw -LiteralPath $declined -ErrorAction SilentlyContinue) -match [regex]::Escape($absent) } }
    Check 'the window is still open' { -not $v2.Process.HasExited }
  }
  [void](Close-Studio $v2)
  $r = Results $v2
  Check 'the window recorded the answer No' { $r -and @($r.notes.vcruntimeAnswer) -contains 'No' }
} else {
  Bad 'the window did not come up for the Visual C++ offer'
  if ($v2.Process -and -not $v2.Process.HasExited) { Stop-Process -Id $v2.Process.Id -Force }
}
Save-Evidence $v2
$v3 = Open-Studio 'vc3' -More @{ STUDIO_SHELL_TEST_VCRUNTIME = "vcruntime140.dll,$absent" }
if (Wait-Ready $v3) {
  $dlg = Wait-Dialog $v3.Process 8
  Check 'the next launch does not ask again' { $dlg -eq [IntPtr]::Zero }
  [void](Close-Studio $v3)
  $r = Results $v3
  Check 'because it found the No it remembered' { $r -and $r.notes.vcruntime -and $r.notes.vcruntime[0].declinedBefore -eq $true }
} else {
  Bad 'the window did not come up after the offer was declined'
  if ($v3.Process -and -not $v3.Process.HasExited) { Stop-Process -Id $v3.Process.Id -Force }
}
Save-Evidence $v3
Remove-Item -LiteralPath $declined -ErrorAction SilentlyContinue
Close-Background
[void](Wait-Gone)
}

# --- the update check -------------------------------------------------------------
if ($Part -ne 'use') {
Section 'Check for Updates: a newer version is downloaded, the app replaces itself and opens again'
$UpdateHelper = Join-Path $PSScriptRoot 'update_e2e.go'
$GoExe = Get-Command 'go' -ErrorAction SilentlyContinue
if (-not $GoExe -or -not (Test-Path -LiteralPath $UpdateHelper)) {
  Note 'no Go toolchain or update_e2e.go beside this script: the update check is not staged'
} else {
  $Upd = Join-Path $T 'update'
  $Keys = Join-Path $Upd 'keys'
  $Feed = Join-Path $Upd 'feed'
  $Stage = Join-Path $Upd 'stage'
  New-Item -ItemType Directory -Force -Path $Keys, $Feed, $Stage | Out-Null
  # Built once: the feed is a program of its own, so stopping it frees its
  # port for the next run of this script.
  $FeedExe = Join-Path $Upd 'update_e2e.exe'
  $built = & go build -o $FeedExe $UpdateHelper 2>&1
  foreach ($l in @($built)) { Say "        $l" }
  Check 'the update check''s helper was built' { $LASTEXITCODE -eq 0 -and (Test-Path -LiteralPath $FeedExe) }
  function Invoke-UpdateHelper([string[]]$HelperArgs) {
    $helperOut = & $FeedExe @HelperArgs 2>&1
    foreach ($l in @($helperOut)) { Say "        $l" }
    return $LASTEXITCODE
  }
  $code = Invoke-UpdateHelper @('keygen', $Keys)
  Check 'a throwaway signing key was made' { $code -eq 0 -and (Test-Path -LiteralPath (Join-Path $Keys 'update.key')) }
  # The next version: the running one's minor plus one (dev: any release).
  $m = [regex]::Match("$($manifest.version)", '^v?(\d+)\.(\d+)')
  $Next = if ($m.Success) { 'v' + $m.Groups[1].Value + '.' + ([int]$m.Groups[2].Value + 1) } else { 'v1.999' }
  $Asset = "activate-studio-$Platform.zip"
  $StageApp = Join-Path $Stage $Name
  if ($Zip) {
    # From the release zip, as a download would be: the update a person gets
    # is the build's zip, not the folder an install made of it.
    Expand-Archive -LiteralPath $Zip -DestinationPath $Stage -Force
    Check 'the update is the release zip, as a download would be' { Test-Path -LiteralPath (Join-Path $StageApp "$Name.exe") }
  } else {
    Copy-Item -LiteralPath $Dest -Destination $StageApp -Recurse -Force
  }
  [void](Invoke-UpdateHelper @('stamp', $StageApp, $Next, (Join-Path $Keys 'update.pub')))
  $NewZip = Join-Path $Stage $Asset
  $code = Invoke-UpdateHelper @('zip', $StageApp, $NewZip)
  Check "the next version ($Next) was stamped, zipped and signed as $Asset" { $code -eq 0 -and (Test-Path -LiteralPath $NewZip) }
  # The app verifies updates with this key, as a released copy carries the
  # release key; the test's is throwaway, as the macOS test's.
  Copy-Item -LiteralPath (Join-Path $Keys 'update.pub') -Destination (Join-Path $Dest 'update-signing.pub') -Force
  $FeedPort = 8731
  $env:RELAUNCH = '1'
  try { $code = Invoke-UpdateHelper @('release', $Feed, "$FeedPort", $Next, $NewZip, (Join-Path $Keys 'update.key')) }
  finally { Remove-Item Env:RELAUNCH -ErrorAction SilentlyContinue }
  Check 'a stand-in release server offers it, with its signed manifest' { $code -eq 0 -and (Test-Path -LiteralPath (Join-Path $Feed "files\$Next\$Asset")) }
  $feedProc = Start-Process -FilePath $FeedExe -ArgumentList @('serve', $Feed, "$FeedPort") -PassThru -WindowStyle Hidden `
    -RedirectStandardOutput (Join-Path $Out 'update-feed.log') -RedirectStandardError (Join-Path $Out 'update-feed-err.log')
  $null = $feedProc.Handle
  $feedUp = Wait-Until 60 {
    try { (Invoke-WebRequest -UseBasicParsing -TimeoutSec 3 "http://127.0.0.1:$FeedPort/repos/parallelworks/activate-studio/releases").StatusCode -eq 200 } catch { $false }
  }
  Check 'the stand-in release server answers' { $feedUp }
  # The app's own update address, as a release build has GitHub's.
  [IO.File]::AppendAllText((Join-Path $Data 'studio.env'), "STUDIO_UPDATE_URL='http://127.0.0.1:$FeedPort'`n", $Utf8)
  # The server reads studio.env when it starts.
  Close-Background

  $u1 = Open-Studio 'update1'
  if (Wait-Ready $u1) {
    $st = Ask $u1 "fetch('/api/updates/check',{method:'POST'}).then(r=>r.json()).then(d=>JSON.stringify({mode:d.mode,available:d.available,canInstall:d.canInstall,latest:d.latest&&d.latest.version,reason:d.reason}))"
    Note "Check for Updates: $st"
    $stj = $null
    try { $stj = $st | ConvertFrom-Json } catch { $stj = $null }
    Check "it finds $Next, and the app can install it" { $stj -and $stj.mode -eq 'app' -and $stj.available -eq $true -and $stj.canInstall -eq $true -and $stj.latest -eq $Next }
    # Update now: the server downloads and verifies the release, then quits
    # with the window, so the helper can replace the folder. Frames of the
    # whole screen, with the pointer over the window, while it does.
    $uwh = MainWindow $u1.Process
    $wr = New-Object StudioWin+RECT
    if ($uwh -ne [IntPtr]::Zero) {
      [void][StudioWin]::GetWindowRect($uwh, [ref]$wr)
      try { [Windows.Forms.Cursor]::Position = [Drawing.Point]::new([int](($wr.Left + $wr.Right) / 2), [int](($wr.Top + $wr.Bottom) / 2)) } catch { $null = $_ }
    }
    ScreenFrame 'update-frame-00'
    [void](Ask $u1 "fetch('/api/updates/install',{method:'POST'}).then(r=>r.text()).catch(e=>'the server stopped')" 20)
    $quit = $u1.Process.WaitForExit(180000)
    Check 'the window and its server quit to install it' { $quit }
    Check 'and the background server with them' { Wait-Until 60 { @(HostProcesses).Count -eq 0 } }
    $script:newApp = $null
    $uClock = [Diagnostics.Stopwatch]::StartNew()
    $uFrame = 1
    while ($uClock.Elapsed.TotalSeconds -lt 120) {
      # The new window, not the background server it starts.
      $script:newApp = @(WindowProcesses | Where-Object { $_.ProcessId -ne $u1.Process.Id }) | Select-Object -First 1 |
        ForEach-Object { Get-Process -Id $_.ProcessId -ErrorAction SilentlyContinue }
      if ($script:newApp) { break }
      if ($uFrame -le 20 -and $uClock.Elapsed.TotalSeconds -ge ($uFrame * 0.5)) {
        ScreenFrame ("update-frame-{0:d2}" -f $uFrame)
        $uFrame++
      }
      Start-Sleep -Milliseconds 250
    }
    if ($script:newApp) {
      # The new window, painted: the last frames of the video.
      foreach ($f in 1..6) { Start-Sleep -Seconds 1; ScreenFrame ("update-frame-{0:d2}" -f $uFrame); $uFrame++ }
    }
    Check 'the new version was opened again' { $null -ne $script:newApp }
    if ($script:newApp) {
      $null = $script:newApp.Handle
      # The window's own proxy answers for the server it started. A
      # Wait-Until block runs in a scope of its own, so what it reads is kept
      # in the script's scope, as $script:newApp above.
      $script:windowPort = 0
      [void](Wait-Until 30 {
          try {
            $portFile = Join-Path $Data 'run\window-port'
            if (Test-Path -LiteralPath $portFile) { $script:windowPort = [int]((Get-Content -Raw -LiteralPath $portFile -ErrorAction Stop).Trim()) }
          } catch { $script:windowPort = 0 }
          $script:windowPort -gt 0
        })
      $script:version = ''
      $ok = Wait-Until 180 {
        try { $script:version = (Invoke-RestMethod -TimeoutSec 5 "http://127.0.0.1:$($script:windowPort)/api/version").version } catch { $script:version = '' }
        $script:version -eq $Next
      }
      Check "the app that opened is $Next, through its window's own server ($($script:version))" { $ok }
      $m2 = $null
      try { $m2 = Get-Content -Raw -LiteralPath (Join-Path $Dest 'manifest.json') | ConvertFrom-Json } catch { $m2 = $null }
      Check "the app's folder is the new version on disk ($($m2.version))" { $m2 -and $m2.version -eq $Next }
      $vcAfter = @($VCDlls | Where-Object { Test-Path -LiteralPath (Join-Path $Dest "app\bin\$_") })
      Check "the updated app carries the Visual C++ runtime beside the server ($($vcAfter.Count) of $($VCDlls.Count))" { $vcAfter.Count -eq $VCDlls.Count }
      # The embedder in the updated copy loads its own runtime, not a
      # System32 copy or the one the swap moved aside.
      $script:hits2 = ''
      $ok2 = Wait-Until 120 {
        try {
          # The query as the page sends it: unquoted, so it is a question
          # and not an exact phrase (a quoted one is searched as words).
          $u = "http://127.0.0.1:$($script:windowPort)/api/search?q=" + [uri]::EscapeDataString('which dessert uses citrus fruit')
          # Read the body and parse it here: the route answers with hits,
          # each with the name and the mode that found it; vector is search
          # by meaning.
          $body = (Invoke-WebRequest -UseBasicParsing -TimeoutSec 40 $u).Content
          $d = $body | ConvertFrom-Json
          $script:hits2 = (@($d.hits) | ForEach-Object { "$($_.name)/$($_.mode)" }) -join ', '
          if (-not $script:hits2) {
            # What the answer says: which libraries were searched, what was
            # not, and the start of it.
            $script:hits2 = "no hits; searched=$(@($d.searched) -join ',') slow=$(@($d.slow) -join '; ') omitted=$($d.omitted | ConvertTo-Json -Compress -Depth 4) body=" + $body.Substring(0, [Math]::Min(400, $body.Length))
          }
        } catch { $script:hits2 = "error: $($_.Exception.Message)" }
        $script:hits2 -match 'cake\.txt/vector'
      }
      if (-not $ok2) {
        $emb2 = @(Get-CimInstance Win32_Process -Filter "Name='studio-server.exe'" -ErrorAction SilentlyContinue |
            Where-Object { $_.CommandLine -and $_.CommandLine -match 'embed-query' })
        $embTxt = @($emb2 | ForEach-Object { "$($_.ProcessId) $($_.CommandLine)" }) -join ' | '
        Note "the updated app's embedders: $embTxt"
      }
      Check "search by meaning works in the updated app ($($script:hits2))" { $ok2 }
      Check 'the unpacked copy it was made from is gone' { -not (Test-Path -LiteralPath (Join-Path (Split-Path $Dest) ".$Name.new")) }
      # The copy the swap moved aside is kept until the new version has run a
      # minute, then removed with a record of what it held (retire.go).
      Check 'the copy it replaced is removed once the new version has run a minute' {
        Wait-Until 240 { -not (Test-Path -LiteralPath (Join-Path (Split-Path $Dest) ".$Name.previous")) }
      }
      $prevRec = $null
      try { $prevRec = Get-Content -Raw -LiteralPath (Join-Path $Data 'updates\previous.json') | ConvertFrom-Json } catch { $prevRec = $null }
      Check "and Roll back names the version it replaced ($($prevRec.version))" { $prevRec -and $prevRec.version -eq $manifest.version }
      # Not $log: PowerShell's names are case-insensitive, and $Log is this
      # test's own log.
      $studioLog = Get-Content -Raw -LiteralPath (Join-Path $Data 'logs\studio.log') -ErrorAction SilentlyContinue
      Check 'the server logged the update it installed' { $studioLog -match "update: .* replaced by $([regex]::Escape($Next))" }
      Check 'and the new version logged that it is running' { $studioLog -match "update: $([regex]::Escape($Next)) is running" }
      $hw = MainWindow $script:newApp
      Check 'the new window is open' { $hw -ne [IntPtr]::Zero }
      if ($hw -ne [IntPtr]::Zero) { Shot $hw 'updated-window' }
      [void](Close-Studio ([pscustomobject]@{ Name = 'updated'; Dir = (Join-Path $T 'updated'); Process = $script:newApp }))
      Check 'closing it leaves its background server running' { @(HostProcesses).Count -eq 1 -and @(ServerProcesses).Count -eq 1 }
      Close-Background
      if (Wait-Gone) { Ok 'nothing of the Studio''s is left running once that is stopped' } else { Bad 'left running after the update:'; Show-Remaining }
    } else {
      Indent (Get-Content -LiteralPath (Join-Path $Data 'logs\studio.log') -Tail 15 -ErrorAction SilentlyContinue)
      Indent (Get-Content -LiteralPath (Join-Path $Data 'updates\swap.log') -Tail 20 -ErrorAction SilentlyContinue)
      Indent (Get-Content -LiteralPath (Join-Path $Data 'updates\swap.err') -Tail 20 -ErrorAction SilentlyContinue)
      # Whether the helper is alive and doing anything, or gone.
      $helpers = @(Get-CimInstance Win32_Process -ErrorAction SilentlyContinue |
          Where-Object { $_.CommandLine -and $_.CommandLine -match 'swap\.ps1' })
      if ($helpers.Count -eq 0) { Indent 'the swap helper is not running' }
      foreach ($hp in $helpers) {
        try {
          $hs = Get-Process -Id $hp.ProcessId -ErrorAction Stop
          Indent ("the swap helper $($hp.ProcessId) is running: cpu $([math]::Round($hs.CPU, 1))s, $($hs.Threads.Count) threads, started $($hs.StartTime.ToString('HH:mm:ss.fff'))")
        } catch { Indent "the swap helper $($hp.ProcessId) has gone" }
      }
      $sp1 = Join-Path $Data 'updates\swap.ps1'
      if (Test-Path -LiteralPath $sp1) {
        Indent ("swap.ps1: $((Get-Item -LiteralPath $sp1).Length) bytes, first lines:")
        Indent (@(Get-Content -LiteralPath $sp1 -TotalCount 8))
      }
      Indent (@(Get-ChildItem -LiteralPath (Split-Path $Dest) -Force | ForEach-Object { "beside it: $($_.Name)" }))
      Indent (@(Get-ChildItem -LiteralPath (Join-Path $Data 'updates') -Force -ErrorAction SilentlyContinue | ForEach-Object { "updates: $($_.Name)" }))
      Indent (Get-Content -LiteralPath (Join-Path $Out 'update-feed-err.log') -Tail 10 -ErrorAction SilentlyContinue)
    }
  } else {
    Bad 'the window did not come up for the update check'
    if ($u1.Process -and -not $u1.Process.HasExited) { Stop-Process -Id $u1.Process.Id -Force }
  }
  if ($feedProc -and -not $feedProc.HasExited) { Stop-Process -Id $feedProc.Id -Force -ErrorAction SilentlyContinue }
  Close-Background
  [void](Wait-Gone)
}
}

# --- documents in OneDrive -----------------------------------------------------------
if ($Part -ne 'update') {
Section 'Documents moved to OneDrive: the library the app offers'
# OneDrive's backup moves Documents by pointing the known folder at
# %USERPROFILE%\OneDrive\Documents, which is what the app reads
# (documentsDir, windows.KnownFolderPath). The same move is made here, in the
# registry, so a launch with no documents folder chosen sees it.
$KfKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders'
$SfKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\Shell Folders'
$PersonalOld = $null
$PersonalKind = 'String'
try {
  $PersonalOld = (Get-ItemProperty -Path $KfKey -Name Personal -ErrorAction Stop).Personal
  $PersonalKind = (Get-Item -Path $KfKey -ErrorAction Stop).GetValueKind('Personal')
} catch { Note "the Documents known folder could not be read: $($_.Exception.Message)" }
$OneDriveDocs = Join-Path $env:USERPROFILE 'OneDrive\Documents'
$redirected = $false
try {
  New-Item -ItemType Directory -Force -Path $OneDriveDocs | Out-Null
  $kind = if ($PersonalKind -eq 'ExpandString') { 'ExpandString' } else { 'String' }
  Set-ItemProperty -Path $KfKey -Name Personal -Value $OneDriveDocs -Type $kind -ErrorAction Stop
  Set-ItemProperty -Path $SfKey -Name Personal -Value $OneDriveDocs -ErrorAction Stop
  $redirected = $true
  Ok "Documents points at $OneDriveDocs, as OneDrive's backup leaves it"
} catch {
  Note "could not move Documents to OneDrive: $($_.Exception.Message)"
}
if ($redirected) {
  $odData = Join-Path $T 'onedrive-data'
  New-Item -ItemType Directory -Force -Path $odData | Out-Null
  # A launch as a person makes it: no studio.env, so the app offers the
  # documents folder it finds.
  $env:STUDIO_DATA_DIR = $odData
  $od = $null
  try { $od = Open-Studio 'onedrive' -Plain } catch { Note "the OneDrive launch failed: $($_.Exception.Message)" } finally { [Environment]::SetEnvironmentVariable('STUDIO_DATA_DIR', $null, 'Process') }
  $script:odPort = 0
  [void](Wait-Until 180 {
      try {
        $odPortFile = Join-Path $odData 'run\window-port'
        if (Test-Path -LiteralPath $odPortFile) { $script:odPort = [int]((Get-Content -Raw -LiteralPath $odPortFile -ErrorAction Stop).Trim()) }
      } catch { $script:odPort = 0 }
      $script:odPort -gt 0
    })
  Check 'the window opened with a fresh data folder' { $script:odPort -gt 0 }
  if ($script:odPort -gt 0) {
    $script:st = $null
    [void](Wait-Until 180 {
        try { $script:st = Invoke-RestMethod -TimeoutSec 5 "http://127.0.0.1:$($script:odPort)/api/setup/status"; return $true } catch { return $false }
      })
    $wantDocs = Join-Path $OneDriveDocs $Name
    Check "the library it offers is $wantDocs" { $script:st -and $script:st.primary.path -eq $wantDocs }
    if (-not ($script:st -and $script:st.primary.path -eq $wantDocs)) {
      Note "the library it offered: $(if ($script:st) { $script:st.primary.path } else { 'no answer from the window' })"
    }
  }
  if ($od -and $od.Process) {
    # The window-port file and the API are there before the window is (the
    # shell listens first), so the window itself is waited for: closing a
    # window that does not exist yet leaves the app running.
    $script:odWin = [IntPtr]::Zero
    [void](Wait-Until 120 { $script:odWin = MainWindow $od.Process; $script:odWin -ne [IntPtr]::Zero })
    if ($script:odWin -ne [IntPtr]::Zero) {
      # The Studio page, not the start page: only the Studio's page has a
      # theme-color tag, so this fresh data folder gets run\bar-color when it loads.
      $paged = Wait-Until 120 { Test-Path -LiteralPath (Join-Path $odData 'run\bar-color') }
      if (-not $paged) { Note 'the OneDrive window never showed the Studio page' }
      Start-Sleep -Seconds 2
      Shot $script:odWin 'onedrive-window'
    } else { Note 'the OneDrive window was never found' }
    $odClosed = $od.Process.HasExited
    if (-not $odClosed) { $odClosed = [bool](Close-Studio $od) }
    if (-not $odClosed) { [void](Wait-Until 60 { $od.Process.HasExited }); $odClosed = $od.Process.HasExited }
    if (-not $odClosed) {
      # A window that does not take the X button would keep the app's folder
      # open and make the uninstall below fail for that reason instead of its
      # own, so it is ended outright here, and said so.
      $odTitles = @([StudioWin]::Windows([uint32]$od.Process.Id) | ForEach-Object { [StudioWin]::Text($_) }) -join ' | '
      Note "the OneDrive window did not close (its windows: '$odTitles'); ended it outright"
      Stop-Process -Id $od.Process.Id -Force -ErrorAction SilentlyContinue
      [void](Wait-Until 30 { $od.Process.HasExited })
      [void](Wait-Gone)
    }
  }
  # Its own data folder has its own background server.
  Close-Background $odData
  if (Test-Path -LiteralPath $odData) { Remove-Item -LiteralPath $odData -Recurse -Force -ErrorAction SilentlyContinue }
}
try {
  if ($PersonalOld) {
    $kind = if ($PersonalKind -eq 'ExpandString') { 'ExpandString' } else { 'String' }
    Set-ItemProperty -Path $KfKey -Name Personal -Value $PersonalOld -Type $kind
    Set-ItemProperty -Path $SfKey -Name Personal -Value $PersonalOld
  }
} catch { Note "could not put Documents back: $($_.Exception.Message)" }

# --- another user's copy -------------------------------------------------------------
Section 'Another user''s copy: uninstalling here leaves it alone'
# A runner has no second interactive session, so the other user's program is a
# PowerShell that holds one of their copy's files open, which is what their
# running app does to it; the uninstall below must leave both alone.
$OtherUser = 'studioother'
$OtherDir = ''
$OtherProc = $null
try {
  $OtherPw = [guid]::NewGuid().ToString('N').Substring(0, 16) + 'aA1!'
  # A SecureString made a character at a time: ConvertTo-SecureString with
  # plaintext is what PSScriptAnalyzer's lint.ps1 refuses.
  $OtherSec = New-Object System.Security.SecureString
  foreach ($ch in $OtherPw.ToCharArray()) { $OtherSec.AppendChar($ch) }
  $OtherSec.MakeReadOnly()
  if (-not (Get-LocalUser -Name $OtherUser -ErrorAction SilentlyContinue)) {
    New-LocalUser -Name $OtherUser -Password $OtherSec -PasswordNeverExpires -AccountNeverExpires -ErrorAction Stop | Out-Null
  } else {
    Set-LocalUser -Name $OtherUser -Password $OtherSec -ErrorAction Stop
  }
  $OtherCred = New-Object System.Management.Automation.PSCredential("$env:COMPUTERNAME\$OtherUser", $OtherSec)
  # Their first logon, so Windows makes their profile before their copy goes
  # in it.
  $null = Start-Process -Credential $OtherCred -FilePath 'cmd.exe' -ArgumentList '/c', 'exit' -Wait -PassThru -ErrorAction Stop
  $OtherDir = Join-Path "C:\Users\$OtherUser" "AppData\Local\Programs\$Name"
  New-Item -ItemType Directory -Force -Path $OtherDir | Out-Null
  Copy-Item -Path (Join-Path $Dest '*') -Destination $OtherDir -Recurse -Force -ErrorAction Stop
  $Held = Join-Path $OtherDir 'app\bin\studio-server.exe'
  $HoldJs = "`$f=[IO.File]::Open('$Held','Open','Read','Read'); Start-Sleep -Seconds 900"
  $OtherProc = Start-Process -Credential $OtherCred -FilePath 'powershell.exe' `
    -ArgumentList '-NoProfile', '-WindowStyle', 'Hidden', '-Command', $HoldJs -PassThru -ErrorAction Stop
  $script:otherUp = $false
  if ($OtherProc) {
    [void](Wait-Until 120 {
        $script:otherUp = ($null -ne (Get-Process -Id $OtherProc.Id -ErrorAction SilentlyContinue)) -and (Test-Path -LiteralPath $Held)
        $script:otherUp
      })
  }
  if ($script:otherUp) {
    Ok "$OtherUser's copy is in $OtherDir and their program holds a file in it open"
  } else {
    Note "could not start $OtherUser's program holding their copy open"
  }
} catch {
  Note "another user's copy not set up: $($_.Exception.Message)"
}
}

# --- signed in ---------------------------------------------------------------------
Section 'As at sign-in: the Run key''s command starts the background server, with no window'
$atLogin = RunValue
$bgStart = $null
if ($atLogin -match '^"([^"]+)"\s+(.*)$') {
  $bgStart = Start-Process -FilePath $Matches[1] -ArgumentList $Matches[2] -WorkingDirectory $env:USERPROFILE -PassThru
}
$loginPort = 0
Check "it starts ($atLogin)" { $null -ne $bgStart -and (Wait-Until 30 { @(HostProcesses).Count -eq 1 }) }
[void](Wait-Until 120 {
    $script:lp = 0
    foreach ($c in @(ServerProcesses)) {
      foreach ($l in @(Get-NetTCPConnection -State Listen -OwningProcess $c.ProcessId -ErrorAction SilentlyContinue)) { if ($l.LocalAddress -eq '127.0.0.1') { $script:lp = $l.LocalPort } }
    }
    $script:lp -gt 0 -and (Answers $script:lp)
  })
$loginPort = $script:lp
Check "the server answers /api/version (port $loginPort) and no window opened" { $loginPort -gt 0 -and @(WindowProcesses).Count -eq 0 }

# --- uninstall --------------------------------------------------------------------
Section 'Uninstall, as Settings, Apps runs it, with the background server running'
$entry = Get-ItemProperty -Path $UninstallKey -ErrorAction SilentlyContinue
if ($entry) {
  Note "Settings runs: $($entry.UninstallString)"
  $p = Start-Process -FilePath 'cmd.exe' -ArgumentList "/d /c $($entry.QuietUninstallString)" -WorkingDirectory ([IO.Path]::GetTempPath()) -PassThru `
    -RedirectStandardOutput (Join-Path $Out 'uninstall.log') -RedirectStandardError (Join-Path $Out 'uninstall-err.log')
  $null = $p.Handle
  # Ten minutes, as install.ps1 gets above: removing the folder can be slow on
  # a virtual machine under TCG.
  $done = $p.WaitForExit(600000)
  if (-not $done) { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue; Note 'the quiet uninstall did not finish in 10 minutes; stopped it' }
  Check 'its quiet uninstall command finished' { $done -and $p.ExitCode -eq 0 }
  Indent ((LogOf 'uninstall') -split "`r?`n" | Where-Object { $_.Trim() })
} else {
  Bad 'Settings, Apps has no entry to uninstall from'
}
# Inno's uninstaller runs a copy of itself from the temp folder, so its
# command returns before the work is done; wait for the folder to go.
[void](Wait-Until 120 { -not (Test-Path -LiteralPath $Dest) })
if (Test-Path -LiteralPath $Dest) {
  Note ("the app's folder after uninstall: " + ((@(Get-ChildItem -LiteralPath $Dest -Recurse -Force -ErrorAction SilentlyContinue | ForEach-Object { $_.FullName })) -join ', '))
}
Check 'the app''s folder is gone' { -not (Test-Path -LiteralPath $Dest) }
Check 'the Start menu shortcut is gone' { -not (Test-Path -LiteralPath $Lnk) }
Check 'the Settings, Apps entry is gone' { -not (Test-Path -Path $UninstallKey) }
Check 'it stopped the background server and its server first' { @(HostProcesses).Count -eq 0 -and @(ServerProcesses).Count -eq 0 -and -not (Listening $loginPort) }
Check 'nothing starts it at sign-in any more (HKCU Run)' { $null -eq (RunValue) }
Check 'the index, settings and logs are kept' {
  (Test-Path -LiteralPath (Join-Path $Data 'index')) -and (Test-Path -LiteralPath (Join-Path $Data 'studio.env')) -and (Test-Path -LiteralPath (Join-Path $Data 'logs\studio.log'))
}
Check 'the documents are kept' { (Test-Path -LiteralPath (Join-Path $Corpus 'cake.txt')) -and (Test-Path -LiteralPath (Join-Path $Second 'orchid notes.txt')) }
if ($OtherDir) {
  Check "uninstalling here left $OtherUser's copy in place" {
    (Test-Path -LiteralPath (Join-Path $OtherDir "$Name.exe")) -and (Test-Path -LiteralPath (Join-Path $OtherDir 'app\bin\studio-server.exe'))
  }
  if ($OtherProc) {
    Check "$OtherUser's program is still running" { $null -ne (Get-Process -Id $OtherProc.Id -ErrorAction SilentlyContinue) }
  }
  if ($OtherProc) { Stop-Process -Id $OtherProc.Id -Force -ErrorAction SilentlyContinue }
  Remove-Item -LiteralPath $OtherDir -Recurse -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath "C:\Users\$OtherUser" -Recurse -Force -ErrorAction SilentlyContinue
  Remove-LocalUser -Name $OtherUser -ErrorAction SilentlyContinue
}
# A Unix-domain socket's name is not a file system entry on Windows (the
# window listens on one in the temporary folder), so there is no socket file
# to look for. The window's own state in its run folder is what can be seen:
# the lock file, which stays for the next launch, and no pid file.
Check 'the window left its lock in the run folder, no pid file, and its port is free' {
  (Test-Path -LiteralPath (Join-Path $Data 'run\shell.lock')) -and -not (Test-Path -LiteralPath (Join-Path $Data 'run\shell.pid')) -and -not (Listening $Port)
}
if (Wait-Gone) { Ok 'nothing of the Studio''s is running' } else { Bad 'still running:'; Show-Remaining }
Note "in the data folder: $((Get-ChildItem -LiteralPath $Data -Force -ErrorAction SilentlyContinue | ForEach-Object { $_.Name }) -join ' ')"
if (-not $DocsBefore -and (Test-Path -LiteralPath $DefaultDocs)) { Bad "the app made $DefaultDocs though studio.env names the documents folder" }

# --- leave it as it was -------------------------------------------------------------
Copy-Item -LiteralPath (Join-Path $Data 'logs\studio.log') -Destination (Join-Path $Out 'studio.log') -ErrorAction SilentlyContinue
if (-not $Keep) {
  Remove-Item -LiteralPath $T -Recurse -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath $Data -Recurse -Force -ErrorAction SilentlyContinue
  if (-not $DocsBefore) { Remove-Item -LiteralPath $DefaultDocs -Recurse -Force -ErrorAction SilentlyContinue }
} else {
  Note "kept: $T and $Data"
}
Say ''
Say "Result: $($script:failures) failure(s)$(if ($Part -ne 'all') { " (-Part $Part)" })"
if ($script:failures -gt 0) { exit 1 }
exit 0
