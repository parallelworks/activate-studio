package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// Who changes the main library comes from Settings, else the environment
// (MAIN_LIBRARY_EDITORS, MAIN_LIBRARY_ADDERS), else everyone; a value it
// does not know is everyone.
func TestWhoChangesTheMainLibraryFromTheEnvironment(t *testing.T) {
	for _, c := range []struct {
		env, saved, want string
	}{
		{"", "", "everyone"},
		{"admins", "", "admins"},
		{"nobody", "", "everyone"},
		{"admins", `{"mainLibraryEditors":"everyone"}`, "everyone"},
		{"", `{"mainLibraryEditors":"admins"}`, "admins"},
	} {
		dir := t.TempDir()
		if c.saved != "" {
			os.WriteFile(filepath.Join(dir, "settings.json"), []byte(c.saved), 0o644)
		}
		env := map[string]string{"MAIN_LIBRARY_EDITORS": c.env}
		s := Open(dir, "/somewhere/kb", true, func(k string) (string, bool) { v, ok := env[k]; return v, ok && v != "" })
		if got := s.Effective().MainLibraryEditors; got != c.want {
			t.Errorf("env %q, saved %q: %q, want %q", c.env, c.saved, got, c.want)
		}
	}
}
