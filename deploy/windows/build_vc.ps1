# Copy Microsoft's Visual C++ runtime DLLs (msvcp140, vcruntime140 and the
# rest of the CRT) out of Visual Studio's redistributable folder, for the
# app to carry beside its programs: a computer without the Visual C++
# redistributable can then load ONNX Runtime, and with it search by meaning.
# Windows does not allow the redistributable's own installer to be bundled,
# but these DLLs may be shipped beside the program that loads them.
#
#   powershell -ExecutionPolicy Bypass -File build_vc.ps1 [-Arch amd64|arm64] [-Out FOLDER]
#
# -Out defaults to deploy/windows/out/vc; build_app.sh takes the folder as
# VC_DIR (or a zip of it, as vc/, as VC_ZIP).
param(
  [ValidateSet('amd64', 'arm64')][string]$Arch = 'amd64',
  [string]$Out = ''
)
$ErrorActionPreference = 'Stop'
if (-not $Out) { $Out = Join-Path $PSScriptRoot 'out\vc' }
$Out = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Out)

$vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
if (-not (Test-Path -LiteralPath $vswhere)) { throw "no vswhere at $vswhere; install Visual Studio's C++ build tools" }
# Any Visual Studio whose C++ redistributable files are installed: on an
# ARM64 machine that is the ARM64 image's VS, which has no x86.x64 toolset.
$root = $null
foreach ($vs in @(& $vswhere -products * -property installationPath)) {
  $candidate = Join-Path $vs 'VC\Redist\MSVC'
  if (Test-Path -LiteralPath $candidate) { $root = $candidate; break }
}
if (-not $root) { throw 'no Visual Studio with the C++ redistributable files; install the C++ build tools' }
# The redistributable names the architecture x64 and arm64 (not amd64), under
# a version folder (14.44..., or v145 in Visual Studio 2026) and then the
# architecture; the onecore variant is not what a desktop program loads. The
# newest folder that holds the architecture asked for, since an install can
# carry a newer one without every architecture.
$dirName = switch ($Arch) { 'amd64' { 'x64' } 'arm64' { 'arm64' } }
$dir = @(Get-ChildItem -LiteralPath $root -Directory -Recurse -Filter 'Microsoft.VC*.CRT' -ErrorAction SilentlyContinue |
  Where-Object {
    $_.FullName -match [regex]::Escape("\$dirName\") -and
    $_.FullName -notmatch '\\onecore\\' -and
    (Test-Path -LiteralPath (Join-Path $_.FullName 'msvcp140.dll'))
  } | Sort-Object FullName -Descending) | Select-Object -First 1
if (-not $dir) {
  $all = @(Get-ChildItem -LiteralPath $root -Directory -Recurse -Filter 'Microsoft.VC*.CRT' -ErrorAction SilentlyContinue |
    ForEach-Object { $_.FullName })
  throw "no $dirName Visual C++ runtime under $root; the runtime folders found: $($all -join '; ')"
}

New-Item -ItemType Directory -Force -Path $Out | Out-Null
# The machine a program is for, from its PE header: Visual Studio 2026's
# arm64 folder holds an x64 vcruntime140_1.dll, which no ARM64 program loads
# (the ARM64 CRT's programs import VCRUNTIME140.dll alone).
function Get-Machine([string]$Path) {
  $b = [IO.File]::ReadAllBytes($Path)
  if ($b.Length -lt 0x40 -or $b[0] -ne 0x4d -or $b[1] -ne 0x5a) { return 0 }
  $off = [BitConverter]::ToInt32($b, 0x3c)
  if ($off + 6 -gt $b.Length) { return 0 }
  return [BitConverter]::ToUInt16($b, $off + 4)
}
$want = switch ($Arch) { 'amd64' { 0x8664 } 'arm64' { 0xAA64 } }
$copied = @(Get-ChildItem -LiteralPath $dir.FullName -Filter '*.dll' -File)
foreach ($f in $copied) {
  $machine = Get-Machine $f.FullName
  if ($machine -ne $want) {
    Write-Output ("dropped {0}: machine {1:x4}, not $dirName" -f $f.Name, $machine)
    continue
  }
  Copy-Item -LiteralPath $f.FullName -Destination (Join-Path $Out $f.Name) -Force
}
# VCRUNTIME140_1.dll is the x64 programs' exception-handling runtime; the
# ARM64 ones import it from VCRUNTIME140.dll.
$need = @('msvcp140.dll', 'msvcp140_1.dll', 'vcruntime140.dll')
if ($Arch -eq 'amd64') { $need += 'vcruntime140_1.dll' }
foreach ($n in $need) {
  if (-not (Test-Path -LiteralPath (Join-Path $Out $n))) { throw "the $dirName runtime has no $n in $($dir.FullName)" }
}
foreach ($f in @(Get-ChildItem -LiteralPath $Out -Filter '*.dll' -File | Sort-Object Name)) {
  $hash = (Get-FileHash -LiteralPath $f.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
  Write-Output ("{0} {1} {2}" -f $f.Name, $f.Length, $hash)
}
Write-Output "Visual C++ $dirName runtime: $($copied.Count) DLLs from $($dir.FullName) in $Out"
