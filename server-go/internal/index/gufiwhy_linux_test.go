package index

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// The Studio runs the loader its GUFI programs name to list what they
// load, so the setting is not turned on with a GUFI another account could
// change: the check says which file or folder, and turning it on is
// refused. Closed to others' writing again, the check says nothing of it.
func TestTurningOnWithAGufiAnotherAccountCouldChange(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may change everything")
	}
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	f.build()
	src, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no program to copy")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "bin")
	os.Mkdir(bin, 0o755)
	if err := os.WriteFile(filepath.Join(bin, "gufi_query"), b, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(filepath.Join(bin, "gufi_query"), 0o755)
	if why := posixaccess.GufiChangeable(bin); why != "" {
		t.Skipf("the system's loader is not closed to others here: %s", why)
	}
	f.ix.P.GufiBin = bin

	os.Chmod(bin, 0o777)
	t.Cleanup(func() { os.Chmod(bin, 0o755) })
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place()})
	if why, _ := body["check"].(map[string]any)["gufiWhy"].(string); code != 200 || !strings.Contains(why, "Other accounts can change "+bin) {
		t.Fatalf("the check: %d %s", code, raw)
	}
	code, _, raw = f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place(), "confirm": true})
	if code != 409 || !strings.Contains(string(raw), "Other accounts can change "+bin) {
		t.Fatalf("turned on: %d %s", code, raw)
	}
	if a := f.ix.savedAccess(); a.On {
		t.Fatal("saved on")
	}

	os.Chmod(bin, 0o755)
	code, body, raw = f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place()})
	if _, has := body["check"].(map[string]any)["gufiWhy"]; code != 200 || has {
		t.Fatalf("closed again: %d %s", code, raw)
	}
}
