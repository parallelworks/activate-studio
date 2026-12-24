package pikoinstall

import (
	"strings"
	"testing"
)

// The command to install pw on Windows by hand: this machine's file from
// the platform's own address, checked against the SHA-256 the signed
// manifest gives (Get-FileHash) and deleted where it differs, in
// %LOCALAPPDATA%\Programs\pw, and that folder added to the person's own
// Path with its registry type kept, never $env:Path (the machine's and the
// person's together) written into it. On the Windows runner it is run
// (TestWindowsByHandRuns).
func TestWindowsByHandCommand(t *testing.T) {
	raw := []byte(`{"schemaVersion":1,"keyId":"dc7f1681d4a41c8f","payload":"` + releaseManifest + `","signature":"` + releaseSignature + `"}`)
	m, err := Verify(raw, TrustedKeys())
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := WindowsByHand("https://activate.parallel.works/cli", m)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# pw v8.3.0 from activate.parallel.works,",
		"amd64 = '9a317658ee83a37351ce1e99d496c12372a0ec4660157b614c222af259839902'",
		"arm64 = 'dfe9ac6018ce43074e479c743a2f11e3dd74a6c33e3fdadfa88c2df789dfe6da'",
		`-Uri "https://activate.parallel.works/cli/pw-windows-$arch.exe"`,
		"(Get-FileHash -Algorithm SHA256 -LiteralPath $part).Hash -ne $sum) { Remove-Item -LiteralPath $part; throw",
		`Join-Path $env:LOCALAPPDATA 'Programs\pw'`,
		"$reg.GetValue('Path', '', 'DoNotExpandEnvironmentNames')",
		"-Type $kind",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("no %q in\n%s", want, cmd)
		}
	}
	// The file is put in place only after its check.
	if strings.Index(cmd, "Get-FileHash") > strings.Index(cmd, "Move-Item") {
		t.Error("moved before it was checked")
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
