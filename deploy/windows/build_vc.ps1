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
$VCDlls = @('msvcp140.dll', 'msvcp140_1.dll', 'vcruntime140.dll', 'vcruntime140_1.dll')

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
# The newest redistributable; each holds every architecture.
$crt = Get-ChildItem -LiteralPath $root -Directory | Sort-Object Name -Descending | Select-Object -First 1
$dir = Get-ChildItem -LiteralPath (Join-Path $crt.FullName $Arch) -Directory -Filter 'Microsoft.VC*.CRT' -ErrorAction SilentlyContinue |
  Select-Object -First 1
if (-not $dir) { throw "no $Arch Visual C++ runtime in $($crt.FullName)" }

New-Item -ItemType Directory -Force -Path $Out | Out-Null
$copied = @(Get-ChildItem -LiteralPath $dir.FullName -Filter '*.dll' -File)
foreach ($f in $copied) { Copy-Item -LiteralPath $f.FullName -Destination (Join-Path $Out $f.Name) -Force }
foreach ($n in $VCDlls) {
  if (-not (Test-Path -LiteralPath (Join-Path $Out $n))) { throw "the $Arch runtime has no $n in $($dir.FullName)" }
}
foreach ($f in @(Get-ChildItem -LiteralPath $Out -Filter '*.dll' -File | Sort-Object Name)) {
  $hash = (Get-FileHash -LiteralPath $f.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
  Write-Output ("{0} {1} {2}" -f $f.Name, $f.Length, $hash)
}
Write-Output "Visual C++ $Arch runtime: $($copied.Count) DLLs from $($dir.FullName) in $Out"
