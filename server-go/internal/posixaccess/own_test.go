package posixaccess

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every name the Studio's code joins onto INDEX_BASE or STUDIO_INDEX_DIR is
// on OwnNames, which says whether it is closed with the folders'
// permissions: a new one fails here until it is placed there.
func TestEveryNameOnTheList(t *testing.T) {
	join := regexp.MustCompile(`Join\(([A-Za-z_.()]*)\.(IndexBase|IndexDir), "([^"/]+)"`)
	n := 0
	filepath.WalkDir("../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range join.FindAllStringSubmatch(string(b), -1) {
			// A built library's own folder, not INDEX_BASE.
			if strings.HasSuffix(m[1], "bd") || strings.HasSuffix(m[1], "Build") {
				continue
			}
			n++
			if _, ok := OwnNames[m[3]]; !ok {
				t.Errorf("%s: %q is not on OwnNames", p, m[3])
			}
		}
		return nil
	})
	if n < 20 {
		t.Fatalf("only %d names found: the search is wrong", n)
	}
}

func TestCloseOwn(t *testing.T) {
	base := t.TempDir()
	os.Chmod(base, 0o755)
	mk := func(name string, dir bool) string {
		p := filepath.Join(base, name)
		if dir {
			os.Mkdir(p, 0o755)
			os.WriteFile(filepath.Join(p, "in"), nil, 0o644)
		} else {
			os.WriteFile(p, []byte("x"), 0o644)
		}
		return p
	}
	closed := []string{mk("sweep-state.json", false), mk("history", true), mk("tags-overlay.json.123.tmp", false),
		mk(".sync-seal.json.456", false), mk("logs", true)}
	open := []string{mk("gufi", true), mk("libraries", true), mk("settings.json", false), mk("not-listed", false)}
	os.Symlink(filepath.Join(base, "settings.json"), filepath.Join(base, "denied.json"))
	if err := CloseOwn(base, base); err != nil {
		t.Fatal(err)
	}
	for _, p := range closed {
		st, _ := os.Stat(p)
		want := fs.FileMode(0o600)
		if st.IsDir() {
			want = 0o700
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s: %v", p, st.Mode())
		}
	}
	for _, p := range append(open, filepath.Join(base, "history", "in")) {
		st, _ := os.Stat(p)
		if st.Mode().Perm()&0o044 == 0 {
			t.Errorf("%s closed: %v", p, st.Mode())
		}
	}
	if st, _ := os.Stat(base); st.Mode().Perm() != 0o755 {
		t.Errorf("INDEX_BASE itself changed: %v", st.Mode())
	}
}

// Off, every mode is as without the setting, to the bit.
func TestOwnModes(t *testing.T) {
	defer SetOwnClosed(false)
	for _, m := range []fs.FileMode{0o644, 0o666, 0o755, 0o600, 0o700, 0o640, 0o2775} {
		SetOwnClosed(false)
		if OwnFile(m) != m || OwnDir(m) != m {
			t.Errorf("off: %v became %v, %v", m, OwnFile(m), OwnDir(m))
		}
		SetOwnClosed(true)
		if OwnFile(m)&0o077 != 0 || OwnFile(m)&0o700 != m&0o700 {
			t.Errorf("on: %v became %v", m, OwnFile(m))
		}
	}
	f := filepath.Join(t.TempDir(), "embed-cache.db")
	if err := OwnEmpty(f); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f, []byte("kept"), 0o600)
	OwnEmpty(f)
	if b, _ := os.ReadFile(f); string(b) != "kept" {
		t.Error("OwnEmpty changed a file that was there")
	}
}
