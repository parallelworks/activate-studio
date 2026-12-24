//go:build windows

package pikoinstall

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// The command runs as a person would run it, in Windows PowerShell, against
// a stand-in release on this machine: pw.exe in the folder, the folder once
// in the person's own Path with its type kept, and a file that is not the
// signed one deleted, the pw.exe there kept. The runner's Path is put back
// as it was.
func TestWindowsByHandRuns(t *testing.T) {
	good := bytes.Repeat([]byte("pw.exe "), 1000)
	served := good
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cli/pw-windows-amd64.exe" || r.URL.Path == "/cli/pw-windows-arm64.exe" {
			w.Write(served)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	b := Binary{SHA256: digest(good), Size: int64(len(good))}
	m := &Manifest{SchemaVersion: 1, ReleaseVersion: "v8.5.0", Binaries: map[string]Binary{"pw-windows-amd64.exe": b, "pw-windows-arm64.exe": b}}
	cmd, err := WindowsByHand(srv.URL+"/cli", m)
	if err != nil {
		t.Fatal(err)
	}

	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	was, wasKind, wasErr := key.GetStringValue("Path")
	t.Cleanup(func() {
		if wasErr != nil {
			key.DeleteValue("Path")
		} else if wasKind == registry.EXPAND_SZ {
			key.SetExpandStringValue("Path", was)
		} else {
			key.SetStringValue("Path", was)
		}
	})
	// A Path of the expanding kind, with a variable in it, as Windows makes
	// one.
	if err := key.SetExpandStringValue("Path", `%USERPROFILE%\AppData\Local\Microsoft\WindowsApps;`); err != nil {
		t.Fatal(err)
	}

	local := t.TempDir()
	run := func() (string, error) {
		// Only the test trusts the stand-in's certificate, with a callback
		// compiled for .NET: a script block one does not run on the thread
		// Invoke-WebRequest checks the certificate on.
		ps := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", standTrust+cmd)
		ps.Env = append(windowsPowerShellEnv(os.Environ()), "LOCALAPPDATA="+local)
		out, err := ps.CombinedOutput()
		return string(out), err
	}
	dir := filepath.Join(local, "Programs", "pw")
	if out, err := run(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "pw.exe")); !bytes.Equal(got, good) {
		t.Fatalf("pw.exe: %d bytes", len(got))
	}
	want := `%USERPROFILE%\AppData\Local\Microsoft\WindowsApps;` + dir
	if p, kind, _ := key.GetStringValue("Path"); p != want || kind != registry.EXPAND_SZ {
		t.Errorf("Path %q (kind %d), not %q", p, kind, want)
	}
	if out, err := run(); err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if p, _, _ := key.GetStringValue("Path"); p != want {
		t.Errorf("again, Path %q", p)
	}

	served = bytes.Repeat([]byte("not pw "), 1000)
	out, err := run()
	if err == nil || !strings.Contains(out, "not the file the platform signed") {
		t.Fatalf("a file not signed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "pw.exe.download")); !os.IsNotExist(err) {
		t.Error("the file not signed was kept")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "pw.exe")); !bytes.Equal(got, good) {
		t.Error("the pw.exe there was changed")
	}
}

// standTrust has Windows PowerShell trust any certificate, for the stand-in
// alone: the test's own prelude, never part of the command a person runs.
const standTrust = `[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
Add-Type -TypeDefinition @"
using System.Net;
using System.Net.Security;
public static class StandTrust {
    public static void On() { ServicePointManager.ServerCertificateValidationCallback = delegate { return true; }; }
}
"@
[StandTrust]::On()
`

// windowsPowerShellEnv is env without PSModulePath, which Windows
// PowerShell 5.1 then makes again as its own. A runner started from
// PowerShell 7 (GitHub Actions) points it at 7's module folders, where 5.1
// finds no Get-FileHash; a person's Windows PowerShell has its own.
func windowsPowerShellEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); strings.EqualFold(k, "PSModulePath") {
			continue
		}
		out = append(out, kv)
	}
	return out
}
