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

// WindowsByHand is the PowerShell command that installs pw on Windows, for
// a person to run: this machine's file (arm64 or amd64, by the machine)
// from base (https://<platform>/cli), kept only where its SHA-256 is the
// one the signed manifest man gives, else deleted; then pw.exe in
// %LOCALAPPDATA%\Programs\pw, and that folder added to the person's own
// Path (not the machine's), its registry type kept (REG_EXPAND_SZ stays
// that), with the change told to programs started after it.
func WindowsByHand(base string, man *Manifest) (string, error) {
	if !cliBase.MatchString(base) {
		return "", fmt.Errorf("%q is not a platform's CLI address", base)
	}
	if man == nil || !versionRe.MatchString(man.ReleaseVersion) {
		return "", errors.New("the platform's CLI manifest names no release version")
	}
	amd, err := man.For(BinaryName("windows", "amd64"))
	if err != nil {
		return "", err
	}
	arm, err := man.For(BinaryName("windows", "arm64"))
	if err != nil {
		return "", err
	}
	host := strings.TrimSuffix(strings.TrimPrefix(base, "https://"), "/cli")
	return strings.Join([]string{
		"# pw " + man.ReleaseVersion + " from " + host + ", kept only if its SHA-256 is the one the platform signed",
		"$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'",
		"$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }",
		"$sum = @{ amd64 = '" + amd.SHA256 + "'; arm64 = '" + arm.SHA256 + "' }[$arch]",
		`$dir = Join-Path $env:LOCALAPPDATA 'Programs\pw'`,
		"New-Item -ItemType Directory -Force -Path $dir | Out-Null",
		"$part = Join-Path $dir 'pw.exe.download'",
		`Invoke-WebRequest -UseBasicParsing -Uri "` + base + `/pw-windows-$arch.exe" -OutFile $part`,
		"if ((Get-FileHash -Algorithm SHA256 -LiteralPath $part).Hash -ne $sum) { Remove-Item -LiteralPath $part; throw 'The download is not the file the platform signed, so it was deleted.' }",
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
	}, "\n"), nil
}
