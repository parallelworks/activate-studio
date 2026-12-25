package index

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A page of another site cannot open the index, with an administrator's
// sign-in in the browser.
func TestAnotherSiteCannotChangeTheAccess(t *testing.T) {
	f := newSignedIn(t)
	f.build()
	for _, from := range []map[string]string{{"Sec-Fetch-Site": "cross-site"}, {"Origin": "https://elsewhere.example"}} {
		for _, confirm := range []bool{false, true} {
			b, _ := json.Marshal(map[string]any{"on": true, "confirm": confirm})
			r := httptest.NewRequest("POST", "/api/index/access", strings.NewReader(string(b)))
			r.Header.Set("Content-Type", "text/plain")
			for k, v := range from {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			f.mux.ServeHTTP(w, r)
			if w.Code != 403 || f.ix.Running() {
				t.Errorf("%v, confirm %v: %d %s", from, confirm, w.Code, w.Body)
			}
		}
	}
	f.setAccess(true, "")
}

// A pass over the index and a job putting a folder in it wait for each
// other: what the pass read of a folder is not given to the one in its place.
func TestAPassAndASwapDoNotOverlap(t *testing.T) {
	apart(t)
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	jobs := map[string]func(c *jobCtx) error{
		"a folder":       func(c *jobCtx) error { return c.indexSubtree("alpha") },
		"a folder alone": func(c *jobCtx) error { return c.indexAlone("alpha") },
		"the whole":      func(c *jobCtx) error { return c.buildWholeFolder() },
	}
	for name, run := range jobs {
		os.Chmod(filepath.Join(f.kb, "alpha"), 0o755)
		f.ix.Sweep(context.Background(), func(string) {})
		done := make(chan error, 1)
		overlapped := false
		f.ix.passing = func() {
			os.Chmod(filepath.Join(f.kb, "alpha"), 0o700)
			go func() { done <- f.job(run) }()
			select {
			case err := <-done:
				overlapped = true
				done <- err
			case <-time.After(700 * time.Millisecond):
			}
		}
		f.ix.mirrorAll(context.Background(), func(string) {})
		f.ix.passing = nil
		if err := <-done; err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if overlapped {
			t.Errorf("%s was put in place while a pass went over the index", name)
		}
		for _, p := range []string{"alpha", "alpha/db.db"} {
			if got := access(t, filepath.Join(f.ix.P.GufiIndex, p)); got != closed {
				t.Errorf("%s: %s is %s", name, p, got)
			}
		}
	}
}

// eveIn has the system know an account eve, 54321, in this process's group
// and no other account. Its answer is the file it returns: eve's groups, and
// no answer while that is gone.
func eveIn(t *testing.T) string {
	t.Helper()
	const eve = 54321
	bin := t.TempDir()
	member := filepath.Join(bin, "groups")
	write(t, member, fmt.Sprintf("%d %d\n", eve, os.Getgid()))
	write(t, filepath.Join(bin, "getent"), "#!/bin/sh\n[ -e "+member+" ] || exit 1\n[ \"$2\" = 54321 ] && echo eve:x:54321:54321::/:/bin/sh || exit 2\n")
	write(t, filepath.Join(bin, "id"), "#!/bin/sh\ncat "+member+"\n")
	for _, p := range []string{"getent", "id"} {
		os.Chmod(filepath.Join(bin, p), 0o755)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return member
}

// A label put on a file in the Studio, where a group alone lets a named
// account read that file: it goes as the text does once the account is out.
func TestALabelReadByAGroupLeftBehind(t *testing.T) {
	member := eveIn(t)
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	alpha := filepath.Join(f.kb, "alpha")
	os.Chmod(f.kb, 0o755)
	// Not the Studio's to write, so the label is not on the file, and no sync
	// sees it change.
	os.Chmod(filepath.Join(alpha, "note.md"), 0o440)
	os.Chmod(alpha, 0o750)
	if b, err := exec.Command("setfacl", "-m", "u:54321:rx", alpha).CombinedOutput(); err != nil {
		t.Skipf("%s", b)
	}
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "names"}); err != nil {
		t.Fatal(err)
	}
	f.build()
	f.setAccess(true, "")
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	r := kb.Roots{KBRoot: f.kb, IndexBase: f.base, IndexDir: f.ix.P.IndexDir, GufiIndex: f.ix.P.GufiIndex}
	tags := &kb.Tags{Roots: r, Overlay: &kb.Overlay{Roots: r}, Indexer: kb.NoIndexer{}}
	if _, err := tags.Apply(context.Background(), []string{"alpha/note.md"}, []string{"wqjvlabel"}, nil); err != nil {
		t.Fatal(err)
	}
	if !raw(t, db, "wqjvlabel") {
		t.Fatal("eve is in the group, and the label is not in the index")
	}
	write(t, member, "54321\n")
	f.ix.Sweep(context.Background(), func(string) {})
	if raw(t, db, "wqjvlabel") || !strings.Contains(access(t, db), "user:54321:r--") {
		t.Errorf("out of the group, the label is in a database that is %s", access(t, db))
	}
}

// Text that an account could read by a group it is in goes from the
// folder's database once it is out of the group, which changes no file.
func TestTextReadByAGroupLeftBehind(t *testing.T) {
	member := eveIn(t)
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	alpha := filepath.Join(f.kb, "alpha")
	os.Chmod(f.kb, 0o755)
	os.Chmod(filepath.Join(alpha, "note.md"), 0o640)
	write(t, filepath.Join(alpha, "open.md"), "for everyone\n")
	os.Chmod(filepath.Join(alpha, "open.md"), 0o644)
	os.Chmod(alpha, 0o750)
	if b, err := exec.Command("setfacl", "-m", "u:54321:rx", alpha).CombinedOutput(); err != nil {
		t.Skipf("%s", b)
	}
	f.build()
	f.setAccess(true, "")
	ctx := context.Background()
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	names := func() string {
		s := ""
		for _, w := range words(t, db) {
			s += w[1] + " "
		}
		return s
	}
	reads := func() bool { return strings.Contains(access(t, db), "user:54321:r--") }
	if names() != "note.md open.md " || !reads() {
		t.Fatalf("to begin with: %q, %s", names(), access(t, db))
	}
	sync := func() { f.ix.Sweep(ctx, func(string) {}) }
	inode := func() uint64 { st, _ := os.Stat(db); return inodeOf(db, st) }
	was := inode()
	sync()
	if inode() != was {
		t.Error("read again with nothing changed")
	}
	// The system cannot say who is in which group for now.
	os.Rename(member, member+".away")
	sync()
	if inode() != was || !reads() || names() != "note.md open.md " {
		t.Errorf("with the groups not known: %q, %s", names(), access(t, db))
	}
	os.Rename(member+".away", member)
	// Out of the group while the Studio was stopped, then started again.
	write(t, member, "54321\n")
	f = f.again()
	if st := f.ix.mirrorAll(ctx, func(string) {}); !st["alpha"] || access(t, db) != closed {
		t.Errorf("out of the group, before it is read again: %v, %s", st, access(t, db))
	}
	sync()
	if names() != "open.md " || raw(t, db, "wombatfish") || !reads() {
		t.Errorf("out of the group: %q, %s", names(), access(t, db))
	}
	was = inode()
	sync()
	if inode() != was {
		t.Error("read again at every sync")
	}
}
