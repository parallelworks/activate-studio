package mainlib

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// A new Studio that people sign in to starts with its administrators
// changing the main library, or as MAIN_LIBRARY_START says. Every other
// keeps what it has.
func TestWhoChangesFilesInANewStudio(t *testing.T) {
	defer func() { Getenv = getenv0 }()
	mkdir := func(p string) func(t *testing.T, ix string) {
		return func(t *testing.T, ix string) { os.MkdirAll(filepath.Join(ix, p), 0o755) }
	}
	file := func(p, body string) func(t *testing.T, ix string) {
		return func(t *testing.T, ix string) {
			os.MkdirAll(filepath.Dir(filepath.Join(ix, p)), 0o755)
			if err := os.WriteFile(filepath.Join(ix, p), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	launched := func(t *testing.T, ix string) {
		mkdir("models/minilm-l6")(t, ix)
		file("index-on-launch", "")(t, ix)
	}
	signIn := map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:1/jwks", "PW_USER": "owner"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range signIn {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	all, add, admins := startRules["everyone"], startRules["add"], startRules["admins"]
	for _, c := range []struct {
		name  string
		env   map[string]string
		was   func(t *testing.T, ix string)
		want  Rule
		saved bool
	}{
		{"nothing there", signIn, nil, admins, true},
		{"an empty folder", signIn, mkdir(""), admins, true},
		{"what a launch puts there", signIn, launched, admins, true},
		{"the form says everyone", with("MAIN_LIBRARY_START", "everyone"), launched, all, true},
		{"the form says add", with("MAIN_LIBRARY_START", "add"), launched, add, true},
		{"the form says nonsense", with("MAIN_LIBRARY_START", "anyone"), launched, admins, true},
		{"administrators named, no owner", map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:1/jwks", "STUDIO_ADMINS": "ada"}, nil, admins, true},

		{"nobody signs in", map[string]string{"PW_USER": "owner"}, nil, all, false},
		{"no administrator named", map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:1/jwks"}, nil, all, false},
		{"the environment sets it", with("MAIN_LIBRARY_EDITORS", "everyone"), nil, all, false},
		// Studios that ran before, launched again from the new form.
		{"one that never saved a setting", with("MAIN_LIBRARY_START", "admins"), file("state-format.json", `{"format":1}`), all, false},
		{"one from before the state's mark", signIn, mkdir("gufi"), all, false},
		{"one with chats only", signIn, mkdir("users/abc"), all, false},
		{"one with other settings", with("MAIN_LIBRARY_START", "admins"), file("settings.json", `{"appName":"Tide"}`), all, false},
		{"one with snapshots kept apart", with("STUDIO_DATA_DIR", "DATA"), nil, all, false},
		{"one with its index kept apart", with("STUDIO_INDEX_DIR", "INDEX"), nil, all, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			ix := filepath.Join(dir, "ix")
			env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": ix}
			for k, v := range c.env {
				env[k] = v
			}
			switch {
			case env["STUDIO_DATA_DIR"] != "":
				env["STUDIO_DATA_DIR"] = filepath.Join(dir, "data")
				os.MkdirAll(filepath.Join(dir, "data/updates/state-snapshots"), 0o755)
				t.Setenv("STUDIO_DATA_DIR", env["STUDIO_DATA_DIR"])
			case env["STUDIO_INDEX_DIR"] != "":
				env["STUDIO_INDEX_DIR"] = filepath.Join(dir, "apart")
				os.MkdirAll(filepath.Join(dir, "apart/gufi/kb"), 0o755)
			}
			if c.was != nil {
				c.was(t, ix)
			}
			Getenv = func(k string) string { return env[k] }
			cfg, err := config.Load(func(k string) string { return env[k] })
			if err != nil {
				t.Fatal(err)
			}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			look := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
			Start(cfg, log)
			s := settings.Open(cfg.IndexBase, cfg.KBRoot, cfg.AuthEnabled(), look)
			e := s.Effective()
			if got := (Rule{e.MainLibraryAdders, e.MainLibraryEditors}); got != c.want {
				t.Errorf("%+v, want %+v", got, c.want)
			}
			if _, saved := s.Saved()["mainLibraryAdders"]; saved != c.saved {
				t.Errorf("saved: %v, want %v", saved, c.saved)
			}
			// What an administrator sets stands at the next start.
			s.Update(map[string]any{"mainLibraryAdders": "everyone", "mainLibraryEditors": "admins"})
			Start(cfg, log)
			e = settings.Open(cfg.IndexBase, cfg.KBRoot, cfg.AuthEnabled(), look).Effective()
			if got := (Rule{e.MainLibraryAdders, e.MainLibraryEditors}); got != add {
				t.Errorf("started again: %+v", got)
			}
		})
	}
}
