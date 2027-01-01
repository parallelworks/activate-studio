package kb

import (
	"os"
	"path/filepath"
	"testing"
)

// LibreOffice where its Windows installer puts it, which is not on the PATH:
// Program Files, else the user's own programs.
func TestInstalledSofficeOnWindows(t *testing.T) {
	pf, local := t.TempDir(), t.TempDir()
	env := map[string]string{"ProgramFiles": pf, "LOCALAPPDATA": local}
	getenv := func(k string) string { return env[k] }
	if got := InstalledSoffice("windows", getenv); got != "" {
		t.Fatalf("found %q with none installed", got)
	}
	put := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mine := filepath.Join(local, "Programs", "LibreOffice", "program", "soffice.exe")
	put(mine)
	if got := InstalledSoffice("windows", getenv); got != mine {
		t.Errorf("got %q, want %q", got, mine)
	}
	machine := filepath.Join(pf, "LibreOffice", "program", "soffice.exe")
	put(machine)
	if got := InstalledSoffice("windows", getenv); got != machine {
		t.Errorf("got %q, want %q (Program Files first)", got, machine)
	}
	if got := InstalledSoffice("linux", getenv); got != "" {
		t.Errorf("linux: %q", got)
	}
}
