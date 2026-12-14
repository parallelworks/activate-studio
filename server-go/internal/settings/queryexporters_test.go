package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// Who runs a full query export comes from Settings, else the environment
// (QUERY_EXPORTERS), else the Studio's kind: its administrators where people
// sign in, its one person where they do not. A value it does not know is
// the Studio's kind.
func TestWhoExportsEveryRow(t *testing.T) {
	for _, c := range []struct {
		auth             bool
		env, saved, want string
	}{
		{true, "", "", "admins"},
		{false, "", "", "everyone"},
		{true, "everyone", "", "everyone"},
		{false, "admins", "", "admins"},
		{true, "nobody", "", "admins"},
		{false, "nobody", "", "everyone"},
		{true, "admins", `{"queryExporters":"everyone"}`, "everyone"},
		{false, "", `{"queryExporters":"admins"}`, "admins"},
	} {
		dir := t.TempDir()
		if c.saved != "" {
			os.WriteFile(filepath.Join(dir, "settings.json"), []byte(c.saved), 0o644)
		}
		env := map[string]string{"QUERY_EXPORTERS": c.env}
		s := Open(dir, "/somewhere/kb", c.auth, func(k string) (string, bool) { v, ok := env[k]; return v, ok && v != "" })
		if got := s.Effective().QueryExporters; got != c.want {
			t.Errorf("sign-in %v, env %q, saved %q: %q, want %q", c.auth, c.env, c.saved, got, c.want)
		}
	}
}
