# Build the per-user installer (ACTIVATE-Studio-Setup.exe) from the app folder
# a build made, with Inno Setup 7's ISCC.exe:
#
#   powershell -ExecutionPolicy Bypass -File build_installer.ps1 -Payload ..\out
#
#   -Payload  the folder holding "ACTIVATE Studio" (build_app.sh's OUT_DIR)
#   -Out      where the setup exe goes (default: a setup folder beside it)
#   -VcDlls   a folder of msvcp140/vcruntime140 DLLs to ship with it (optional)
#   -ISCC     ISCC.exe (default: Inno Setup 7's install folder, else PATH)
#
# The windows-app workflow installs the same Inno Setup 7.1.1 and runs this
# script, so a release's exe is built the way a person's is.
param(
  [Parameter(Mandatory = $true)][string]$Payload,
  [string]$Out = '',
  [string]$VcDlls = '',
  [string]$ISCC = ''
)
$ErrorActionPreference = 'Stop'
$Name = 'ACTIVATE Studio'
$Payload = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Payload).TrimEnd('\')
$App = Join-Path $Payload $Name
if (-not (Test-Path -LiteralPath (Join-Path $App "$Name.exe"))) {
  throw "$Payload holds no $Name folder: give the OUT_DIR a build made."
}
$manifest = Get-Content -Raw -LiteralPath (Join-Path $App 'manifest.json') | ConvertFrom-Json
$version = $manifest.version
if (-not $version) { throw "$App\manifest.json names no version" }
$architectures = switch ("$($manifest.platform)") {
  'windows-x64' { 'x64' }
  'windows-arm64' { 'arm64' }
  default { throw "$App\manifest.json names platform $($manifest.platform), not windows-x64 or windows-arm64" }
}
# The payload's own vcdlls (build_app.sh's), unless the caller names another.
if (-not $VcDlls -and (Test-Path -LiteralPath (Join-Path $App 'vcdlls'))) { $VcDlls = Join-Path $App 'vcdlls' }
if (-not $Out) { $Out = Join-Path $Payload 'setup' }
$Out = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Out)
New-Item -ItemType Directory -Force -Path $Out | Out-Null
if (-not $ISCC) {
  foreach ($c in @('C:\Program Files (x86)\Inno Setup 7\ISCC.exe', 'C:\Program Files\Inno Setup 7\ISCC.exe')) {
    if (Test-Path -LiteralPath $c) { $ISCC = $c; break }
  }
  if (-not $ISCC) {
    $found = Get-Command 'ISCC.exe' -ErrorAction SilentlyContinue
    if ($found) { $ISCC = $found.Source }
  }
}
if (-not $ISCC -or -not (Test-Path -LiteralPath $ISCC)) {
  throw 'ISCC.exe not found: install Inno Setup 7 (https://jrsoftware.org/isdl.php) or give -ISCC.'
}
$defines = @("/DAppVersion=$version", "/DPayloadDir=$Payload", "/DOutDir=$Out", "/DArchitectures=$architectures")
if ($VcDlls) {
  $VcDlls = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($VcDlls).TrimEnd('\')
  $defines += "/DVcDllsDir=$VcDlls"
}
Write-Output "ISCC: $ISCC"
Write-Output "Payload: $Payload ($version)"
& $ISCC @defines (Join-Path $PSScriptRoot 'installer.iss')
if ($LASTEXITCODE -ne 0) { throw "ISCC exited $LASTEXITCODE" }
$setup = Join-Path $Out 'ACTIVATE-Studio-Setup.exe'
if (-not (Test-Path -LiteralPath $setup)) { throw "ISCC wrote no $setup" }
$sha = (Get-FileHash -Algorithm SHA256 -LiteralPath $setup).Hash.ToLowerInvariant()
# LF, as the other platforms' .sha256 files, which sha256sum -c reads.
[IO.File]::WriteAllText("$setup.sha256", "$sha  ACTIVATE-Studio-Setup.exe`n", (New-Object Text.UTF8Encoding $false))
Write-Output "Setup: $setup ($([math]::Round((Get-Item -LiteralPath $setup).Length / 1MB, 1)) MB)"
Write-Output "SHA-256: $sha"
