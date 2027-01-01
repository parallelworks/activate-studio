package pikoinstall

import (
	"strings"
	"testing"
)

// The command to install pw on Windows by hand, on a platform before its
// own installer: this machine's file from the platform's own address (a
// 32-bit PowerShell's machine read too), checked against the SHA-256 the
// signed manifest gives, taken with .NET and not Get-FileHash, and deleted
// where it differs, in %LOCALAPPDATA%\Programs\pw, and that folder added to
// the person's own Path with its registry type kept, never $env:Path (the
// machine's and the person's together) written into it. On the Windows
// runner it is run (TestWindowsByHandRuns).
func TestWindowsByHandCommand(t *testing.T) {
	raw := []byte(`{"schemaVersion":1,"keyId":"dc7f1681d4a41c8f","payload":"` + releaseManifest + `","signature":"` + releaseSignature + `"}`)
	m, err := Verify(raw, TrustedKeys())
	if err != nil {
		t.Fatal(err)
	}
	by, err := WindowsByHand("https://activate.parallel.works/cli", m)
	if err != nil {
		t.Fatal(err)
	}
	if by.Official {
		t.Error("v8.3.0 given the platform's installer")
	}
	cmd := by.Command
	for _, want := range []string{
		"# pw v8.3.0 from activate.parallel.works,",
		"amd64 = '9a317658ee83a37351ce1e99d496c12372a0ec4660157b614c222af259839902'",
		"arm64 = 'dfe9ac6018ce43074e479c743a2f11e3dd74a6c33e3fdadfa88c2df789dfe6da'",
		`-Uri "https://activate.parallel.works/cli/pw-windows-$arch.exe"`,
		"@($env:PROCESSOR_ARCHITEW6432, $env:PROCESSOR_ARCHITECTURE) -contains 'ARM64'",
		"$file = [IO.File]::OpenRead($part); try { $got = -join ([Security.Cryptography.SHA256]::Create().ComputeHash($file)",
		"finally { $file.Dispose() }",
		"if ($got -ne $sum) { Remove-Item -LiteralPath $part; throw",
		`Join-Path $env:LOCALAPPDATA 'Programs\pw'`,
		"$reg.GetValue('Path', '', 'DoNotExpandEnvironmentNames')",
		"-Type $kind",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("no %q in\n%s", want, cmd)
		}
	}
	// The file is put in place only after its check.
	if strings.Index(cmd, "$got -ne $sum") > strings.Index(cmd, "Move-Item") {
		t.Error("moved before it was checked")
	}
	if strings.Contains(cmd, "Get-FileHash") {
		t.Error("Get-FileHash, which a Windows PowerShell started from PowerShell 7 has not")
	}
	if strings.Contains(strings.ToLower(cmd), "$env:path") {
		t.Errorf("the machine's Path read:\n%s", cmd)
	}
	for _, base := range []string{"http://activate.parallel.works/cli", "https://a.example/cli'; calc; '", "https://a.example/other", "https://a b/cli", "https://user@a.example/cli"} {
		if _, err := WindowsByHand(base, m); err == nil {
			t.Errorf("%q taken", base)
		}
	}
	one := *m
	one.Binaries = map[string]Binary{"pw-windows-amd64.exe": m.Binaries["pw-windows-amd64.exe"]}
	if _, err := WindowsByHand("https://activate.parallel.works/cli", &one); err == nil {
		t.Error("a release without the arm64 file")
	}
}

// From v8.6.0 the platform serves its own installer for Windows, and the
// command is that, as install.sh is on macOS and Linux: from the same
// address, held to the same check. A pre-release of v8.6.0 and anything
// before it get the Studio's command.
func TestWindowsByHandOfficial(t *testing.T) {
	b := Binary{SHA256: strings.Repeat("ab", 32), Size: 6}
	for v, official := range map[string]bool{
		"v8.6.0": true, "v8.6.1": true, "v8.10.0": true, "v9.0.0": true, "v8.6.1-rc.1": true,
		"v8.6.0-rc.1": false, "v8.5.9": false, "v8.3.0": false,
	} {
		m := &Manifest{SchemaVersion: 1, ReleaseVersion: v, Binaries: map[string]Binary{"pw-windows-amd64.exe": b, "pw-windows-arm64.exe": b}}
		by, err := WindowsByHand("https://activate.parallel.works/cli", m)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if by.Official != official {
			t.Errorf("%s: official %v", v, by.Official)
		}
		if official && by.Command != "irm https://activate.parallel.works/cli/install.ps1 | iex" {
			t.Errorf("%s: %q", v, by.Command)
		}
		if !official && !strings.Contains(by.Command, "# pw "+v+" from activate.parallel.works,") {
			t.Errorf("%s: %q", v, by.Command)
		}
	}
	m := &Manifest{SchemaVersion: 1, ReleaseVersion: "v8.6.0"}
	if by, err := WindowsByHand("https://activate.parallel.works:8443/cli", m); err != nil || by.Command != "irm https://activate.parallel.works:8443/cli/install.ps1 | iex" {
		t.Errorf("with a port: %q %v", by.Command, err)
	}
	for _, base := range []string{"http://activate.parallel.works/cli", "https://a.example/cli'; calc; '", "https://a.example/cli | iex; calc #", "https://a.example/other", "https://a b/cli", "https://user@a.example/cli"} {
		if by, err := WindowsByHand(base, m); err == nil {
			t.Errorf("%q taken: %q", base, by.Command)
		}
	}
}
