package pikoinstall

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// WindowsDir is where pw goes on Windows: the folder of the platform's
// documented install, so one installed by hand and the Studio's are one.
const WindowsDir = `%LOCALAPPDATA%\Programs\pw`

var cliBase = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?/cli$`)

// OfficialWindowsFrom is the first pw whose platform serves its own
// installer for Windows (<base>/install.ps1).
const OfficialWindowsFrom = "v8.6.0"

// WindowsOfficial is whether the release man names is OfficialWindowsFrom
// or newer; a pre-release of it is not.
func WindowsOfficial(man *Manifest) bool {
	if man == nil || OlderThan(man.ReleaseVersion, OfficialWindowsFrom) {
		return false
	}
	return OlderThan(OfficialWindowsFrom, man.ReleaseVersion) || !strings.Contains(man.ReleaseVersion, "-")
}

// WindowsByHand is the PowerShell command that installs pw on Windows, for
// a person to run, from base (https://<platform>/cli). Where the signed
// manifest man names OfficialWindowsFrom or newer it is the platform's own
// installer, as install.sh is on macOS and Linux: irm <base>/install.ps1 |
// iex (Official). Before it, the Studio's own: this machine's file (arm64
// or amd64, by the machine, a 32-bit PowerShell's included) kept only where
// its SHA-256, taken with .NET and not Get-FileHash (missing from a Windows
// PowerShell started from PowerShell 7), is the one man gives, else
// deleted; then pw.exe in %LOCALAPPDATA%\Programs\pw, and that folder added
// to the person's own Path (not the machine's), its registry type kept
// (REG_EXPAND_SZ stays that), with the change told to programs started
// after it.
func WindowsByHand(base string, man *Manifest) (ByHand, error) {
	if !cliBase.MatchString(base) {
		return ByHand{}, fmt.Errorf("%q is not a platform's CLI address", base)
	}
	if man == nil || !versionRe.MatchString(man.ReleaseVersion) {
		return ByHand{}, errors.New("the platform's CLI manifest names no release version")
	}
	if WindowsOfficial(man) {
		return ByHand{Command: "irm " + base + "/install.ps1 | iex", Official: true}, nil
	}
	amd, err := man.For(BinaryName("windows", "amd64"))
	if err != nil {
		return ByHand{}, err
	}
	arm, err := man.For(BinaryName("windows", "arm64"))
	if err != nil {
		return ByHand{}, err
	}
	host := strings.TrimSuffix(strings.TrimPrefix(base, "https://"), "/cli")
	return ByHand{Command: strings.Join([]string{
		"# pw " + man.ReleaseVersion + " from " + host + ", kept only if its SHA-256 is the one the platform signed",
		"$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'",
		"$arch = if (@($env:PROCESSOR_ARCHITEW6432, $env:PROCESSOR_ARCHITECTURE) -contains 'ARM64') { 'arm64' } else { 'amd64' }",
		"$sum = @{ amd64 = '" + amd.SHA256 + "'; arm64 = '" + arm.SHA256 + "' }[$arch]",
		`$dir = Join-Path $env:LOCALAPPDATA 'Programs\pw'`,
		"New-Item -ItemType Directory -Force -Path $dir | Out-Null",
		"$part = Join-Path $dir 'pw.exe.download'",
		`Invoke-WebRequest -UseBasicParsing -Uri "` + base + `/pw-windows-$arch.exe" -OutFile $part`,
		"$file = [IO.File]::OpenRead($part); try { $got = -join ([Security.Cryptography.SHA256]::Create().ComputeHash($file) | ForEach-Object { $_.ToString('x2') }) } finally { $file.Dispose() }",
		"if ($got -ne $sum) { Remove-Item -LiteralPath $part; throw 'The download is not the file the platform signed, so it was deleted.' }",
		"Move-Item -Force -LiteralPath $part -Destination (Join-Path $dir 'pw.exe')",
		"# Your own Path, not the machine's, with its type kept",
		`$reg = Get-Item -LiteralPath 'HKCU:\Environment'`,
		"$path = $reg.GetValue('Path', '', 'DoNotExpandEnvironmentNames')",
		"if (($path -split ';') -notcontains $dir) {",
		"  $kind = if ($reg.GetValueNames() -contains 'Path') { $reg.GetValueKind('Path') } else { 'ExpandString' }",
		`  Set-ItemProperty -LiteralPath 'HKCU:\Environment' -Name Path -Type $kind -Value ((@($path -split ';' | Where-Object { $_ }) + $dir) -join ';')`,
		"  [Environment]::SetEnvironmentVariable('PW_INSTALL_PATH_CHANGED', $null, 'User')",
		"}",
		`"pw is in $dir. A terminal opened from now on finds it."`,
	}, "\n")}, nil
}
