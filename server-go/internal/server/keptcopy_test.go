package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A kept copy of a file of the shared library, read as the person, is
// that person's own: another whose account answers the question of the
// file's size and time as it likes, with what ls -l shows them of a file
// they may not read, is still refused it, before anyone opened it and
// after.
func TestAKeptCopyOfTheSharedLibraryIsEachPersonsOwn(t *testing.T) {
	lies := `#!/bin/bash
case "$2" in *'"%s %Y"'*) for l; do :; done; stat -c '%s %Y' "$l" ;; *) exec /bin/bash "$@" ;; esac
`
	for _, bash := range []string{"#!/bin/bash\nexec /bin/bash \"$@\"\n", lies} {
		b := labelledBed(t, bash)
		name := "zqshut.html"
		q := "/api/kb/html?path=open/" + name
		os.WriteFile(filepath.Join(b.kbRoot, "open", name), []byte("<html><body><p>"+closedFileWord+"</p></body></html>\n"), 0o600)
		c0, before := b.get("nob", q)
		c1, boss := b.get("boss", q)
		c2, after := b.get("nob", q)
		if c0 == 200 || strings.Contains(before, closedFileWord) || c2 == 200 || strings.Contains(after, closedFileWord) {
			t.Errorf("nob, answering for itself %v: before %d %.120s; after %d %.120s", bash == lies, c0, before, c2, after)
		}
		if c1 != 200 || !strings.Contains(boss, closedFileWord) {
			t.Errorf("boss: %d %.120s", c1, boss)
		}
		var kept []string
		filepath.WalkDir(filepath.Join(b.ix, "remote-previews"), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, name) {
				rel, _ := filepath.Rel(filepath.Join(b.ix, "remote-previews"), p)
				kept = append(kept, rel)
			}
			return nil
		})
		want := filepath.Join(kb.StateKey(libraries.PrimaryID, libraries.RemoteRootOf("boss", libraries.PrimaryID)), "open", name)
		if len(kept) != 1 || kept[0] != want {
			t.Errorf("kept copies %v, want boss's alone (%s)", kept, want)
		}
	}
}

// Every library on another system a Studio with sign-in reads is kept
// for under its owner (kb StateKey): a person's own libraries and folders
// shared with them, which they add as libraries of their own, and the
// shared library read as them. Two people's copies, labels and settings
// of a library of one id are never one place.
func TestRemoteLibrariesAreKeptForByOwner(t *testing.T) {
	for _, id := range []string{libraries.PrimaryID, "notes", "space"} {
		a := kb.StateKey(id, libraries.RemoteRootOf("ada", id))
		e := kb.StateKey(id, libraries.RemoteRootOf("eve", id))
		if a == e || a == id || !strings.HasPrefix(a, id+"@") {
			t.Errorf("%s: ada's %q, eve's %q", id, a, e)
		}
	}
}
