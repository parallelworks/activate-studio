package index

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// ownFixture is a library whose closed folder holds a folder and files
// named for a canary, one word of their text another, and a Studio's
// ordinary work over it: a build, syncs with a change, a folder job, the
// depth lowered, starts. With on, turned on after GUFI's format of the
// library was written (a stand-in, as its writer writes it).
func ownFixture(t *testing.T, on bool) (*fixture, *fixture, string) {
	f := stepsFixture(t, false)
	top := filepath.Dir(f.kb)
	tmp := filepath.Join(top, "tmp")
	os.Mkdir(tmp, 0o1777)
	os.Chmod(tmp, 0o1777)
	t.Setenv("TMPDIR", tmp)
	closed := filepath.Join(f.kb, "closed", "quillotterdir")
	write(t, filepath.Join(closed, "quillotternote.md"), "the quillotterword is here\n")
	os.Chmod(closed, 0o700)
	g := f.boot(f.kb).settled()
	if j, err := g.ix.StartBuild(); err == nil {
		g.finished(j.ID)
	}
	if on {
		os.MkdirAll(filepath.Join(f.base, "extdb", "spread"), 0o755)
		os.WriteFile(filepath.Join(f.base, "extdb", "ext-text.db"), []byte("closed/quillotterdir/quillotternote.md the quillotterword is here"), 0o644)
		g.switchAccess(true, "")
		// Closed as it is turned on, before the next start.
		entries, _ := os.ReadDir(f.base)
		for _, e := range entries {
			st, _ := os.Lstat(filepath.Join(f.base, e.Name()))
			if posixaccess.OwnNames[posixaccess.OwnName(e.Name())] && st.Mode().Perm()&0o077 != 0 {
				t.Errorf("turned on, %s is %v", e.Name(), st.Mode())
			}
		}
		g = f.boot(f.kb).settled()
	}
	g.sync()
	time.Sleep(1100 * time.Millisecond)
	write(t, filepath.Join(closed, "quillotternew.md"), "a new quillotterword\n")
	g.sync()
	g.do("POST", "/api/index/dir", map[string]any{"dir": "closed"})
	g.settled()
	g.do("PUT", "/api/index/settings", map[string]any{"depth": "names"})
	g.sync()
	g = f.boot(f.kb).settled()
	// Made anew after the start, by their writers alone: the log's folder,
	// and the sync's state.
	os.RemoveAll(filepath.Join(f.base, "logs"))
	time.Sleep(1100 * time.Millisecond)
	write(t, filepath.Join(closed, "quillotterlast.md"), "the last quillotterword\n")
	g.sync()
	g.do("POST", "/api/index/dir", map[string]any{"dir": "closed/quillotterdir"})
	g.settled()
	if !exists(filepath.Join(f.base, "logs", "indexing.log")) {
		t.Fatal("nothing logged after the start")
	}
	return f, g, tmp
}

// reachable is what in root another account can get to by the modes,
// root taken as open to it: a name its folder lets it list, or the text of
// a file it lets it read, through folders that let it pass.
func reachable(root, p string) (name, text bool) {
	for q := filepath.Dir(p); ; q = filepath.Dir(q) {
		st, err := os.Stat(q)
		if err != nil || st.Mode().Perm()&0o011 == 0 {
			return false, false
		}
		if q == root || q == "/" {
			break
		}
	}
	dir, _ := os.Stat(filepath.Dir(p))
	st, _ := os.Stat(p)
	return dir.Mode().Perm()&0o044 != 0, st.Mode().Perm()&0o044 != 0
}

// With the folders' permissions on: nothing under INDEX_BASE, the place,
// the config folder or the temp folder that another account can get to
// holds a name in the closed folder or a word of its files (the tree's
// own folders open as their sources do); every name at the top of
// INDEX_BASE is on posixaccess.OwnNames, and those it closes are the
// Studio account's alone; GUFI's format from before is gone; and
// INDEX_BASE itself is as it was.
func TestTheStudiosOwnFilesWithTheSetting(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	defer posixaccess.SetOwnClosed(false)
	f, g, tmp := ownFixture(t, true)
	if g.a.FolderState() != app.FoldersOn {
		t.Fatalf("not on: %s", g.ix.unknown)
	}
	if exists(filepath.Join(f.base, "extdb")) {
		t.Error("GUFI's format from before the setting is left")
	}
	if st, _ := os.Stat(f.base); st.Mode().Perm() != 0o755 {
		t.Errorf("INDEX_BASE itself changed: %v", st.Mode())
	}
	entries, _ := os.ReadDir(f.base)
	for _, e := range entries {
		n := posixaccess.OwnName(e.Name())
		if n == "" {
			t.Errorf("%s is at the top of INDEX_BASE and on no list (posixaccess.OwnNames)", e.Name())
			continue
		}
		st, _ := os.Lstat(filepath.Join(f.base, e.Name()))
		if posixaccess.OwnNames[n] && st.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: %v, with the setting on", e.Name(), st.Mode())
		}
	}
	for _, root := range []string{f.base, f.place(), os.Getenv("INDEX_TEST_CONFIG"), tmp} {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == root {
				return nil
			}
			hasName := strings.Contains(d.Name(), "quillotter")
			hasText := false
			if d.Type().IsRegular() {
				b, _ := os.ReadFile(p)
				hasText = bytes.Contains(b, []byte("quillotterword"))
				hasName = hasName || bytes.Contains(b, []byte("quillotter"))
			}
			if !hasName && !hasText {
				return nil
			}
			name, text := reachable(root, p)
			if strings.HasPrefix(p, g.ix.P.GufiIndex+"/") {
				// The tree's folders open as their sources: its own test
				// (safe) says so. Its text is never open.
				name = false
			}
			if hasName && (name && strings.Contains(d.Name(), "quillotter") || text) || hasText && text {
				t.Errorf("%s: another account can get to the closed folder's names or text", p)
			}
			return nil
		})
	}
	safe(t, g, "on")
}

// Never on, every mode is as without the setting, to the bit; and turned
// off again, what is made from then is too.
func TestTheStudiosOwnFilesWithoutTheSetting(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	mask := fs.FileMode(syscall.Umask(0))
	syscall.Umask(int(mask))
	main := func(name string, dir bool) fs.FileMode {
		switch {
		case name == "extract":
			return 0o700
		case name == "index-access.json" || name == "index-access-groups.json" || name == "library-links.json" || name == "sync-seal.json":
			return 0o600
		case dir:
			return 0o755 &^ mask
		}
		return 0o644 &^ mask
	}
	check := func(t *testing.T, base string, only map[string]bool) {
		t.Helper()
		entries, _ := os.ReadDir(base)
		n := 0
		for _, e := range entries {
			if posixaccess.OwnName(e.Name()) == "" {
				t.Errorf("%s is at the top of INDEX_BASE and on no list", e.Name())
			}
			if only != nil && !only[e.Name()] {
				continue
			}
			st, _ := os.Lstat(filepath.Join(base, e.Name()))
			if posixaccess.OwnNames[e.Name()] {
				n++
				if want := main(e.Name(), st.IsDir()); st.Mode().Perm() != want {
					t.Errorf("%s: %v, %v without the setting", e.Name(), st.Mode().Perm(), want)
				}
			}
		}
		if n == 0 {
			t.Error("none of the Studio's own files checked")
		}
	}
	t.Run("never on", func(t *testing.T) {
		f, g, _ := ownFixture(t, false)
		if g.a.FolderState() != app.FoldersOff || posixaccess.OwnClosed() {
			t.Fatalf("%v %v", g.a.FolderState(), posixaccess.OwnClosed())
		}
		check(t, f.base, nil)
		if st, _ := os.Stat(filepath.Join(f.base, "logs", "indexing.log")); st == nil || st.Mode().Perm() != 0o644&^mask {
			t.Errorf("the index log: %v", st)
		}
	})
	t.Run("turned off again", func(t *testing.T) {
		f, g, _ := ownFixture(t, true)
		g.switchAccess(false, "")
		g = f.boot(f.kb).settled()
		if g.a.FolderState() != app.FoldersOff || posixaccess.OwnClosed() {
			t.Fatalf("%v %v", g.a.FolderState(), posixaccess.OwnClosed())
		}
		for _, n := range []string{"index-runs.json", "sweep-state.json", "sweep-state-ctime.json", "sweep-state-ino.json", "index-depth.json"} {
			os.Remove(filepath.Join(f.base, n))
		}
		time.Sleep(1100 * time.Millisecond)
		write(t, filepath.Join(f.kb, "open", "after.md"), "x\n")
		g.sync()
		check(t, f.base, map[string]bool{"index-runs.json": true, "sweep-state.json": true, "sweep-state-ctime.json": true, "sweep-state-ino.json": true, "index-depth.json": true})
	})
}
