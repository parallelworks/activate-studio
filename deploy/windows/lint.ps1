# The checks of the Windows app's PowerShell scripts, which the windows-app
# workflow runs (in PowerShell 7, on any system):
#   - each one parses;
#   - each one is plain ASCII, since Windows PowerShell 5.1 reads a script
#     without a byte order mark in the computer's own code page;
#   - PSScriptAnalyzer finds nothing at warning level or above. Write-Host is
#     allowed: these scripts talk to the person at the console.
#
#   pwsh -NoProfile -File deploy/windows/lint.ps1
$ErrorActionPreference = 'Stop'
$failed = 0
$files = @(Get-ChildItem -Path $PSScriptRoot -Filter '*.ps1' | Sort-Object Name)
foreach ($f in $files) {
  $tokens = $null
  $errors = $null
  [void][Management.Automation.Language.Parser]::ParseFile($f.FullName, [ref]$tokens, [ref]$errors)
  foreach ($e in @($errors)) {
    if ($e) { Write-Output "$($f.Name):$($e.Extent.StartLineNumber): $($e.Message)"; $failed++ }
  }
  $n = 0
  foreach ($line in [IO.File]::ReadAllLines($f.FullName)) {
    $n++
    if ($line -match '[^\x00-\x7F]') { Write-Output "$($f.Name):${n}: not ASCII"; $failed++ }
  }
}
Write-Output "parsed: $($files.Name -join ', ')"

# PSScriptAnalyzer: the runner's own copy, else this pinned one from the
# PowerShell Gallery.
$version = '1.25.0'
if (-not (Get-Module -ListAvailable -Name PSScriptAnalyzer)) {
  Install-Module -Name PSScriptAnalyzer -RequiredVersion $version -Scope CurrentUser -Force -Repository PSGallery
}
Import-Module PSScriptAnalyzer
Write-Output "PSScriptAnalyzer $((Get-Module PSScriptAnalyzer).Version)"
$found = @(Invoke-ScriptAnalyzer -Path $PSScriptRoot -Severity Warning, Error -ExcludeRule PSAvoidUsingWriteHost)
foreach ($d in $found) {
  Write-Output "$($d.ScriptName):$($d.Line): $($d.Severity) $($d.RuleName): $($d.Message)"
  $failed++
}
if ($failed -gt 0) {
  Write-Output "$failed problem(s)"
  exit 1
}
Write-Output 'no problems'
