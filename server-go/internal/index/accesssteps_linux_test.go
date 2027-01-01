package index

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// The steps of turning the index's permissions on or off (startAccess).
var accessSteps = []string{"pending", "built", "saved", "closed"}

// stepsFixture is a library with a folder closed to others and a file only
// its owner reads, its plain index built, and with on, its index built with
// the folders' permissions and in use.
func stepsFixture(t *testing.T, on bool) *fixture {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	passed(filepath.Dir(f.ix.P.GufiIndex))
	os.Chmod(f.kb, 0o755)
	write(t, filepath.Join(f.kb, "open", "note.md"), "qzjvopen\n")
	write(t, filepath.Join(f.kb, "open", "secret.md"), "qzjvsecret\n")
	os.Chmod(filepath.Join(f.kb, "open", "secret.md"), 0o600)
	write(t, filepath.Join(f.kb, "closed", "c.md"), "qzjvclosed\n")
	os.Chmod(filepath.Join(f.kb, "open"), 0o755)
	os.Chmod(filepath.Join(f.kb, "closed"), 0o700)
	f.build()
	if on {
		f.setAccess(true, "")
	}
	return f
}

// protectedNow checks what a start left: the App says the index in use is
// protected exactly where it is the tree built with the folders'
// permissions, which opens no folder wider than its source and holds no
// text of a file its folder's readers cannot read; and any other tree on
// disk is closed to other accounts or is the plain one in use, as without
// the setting.
func protectedNow(t *testing.T, g *fixture, what string) {
	t.Helper()
	tree, plain := filepath.Join(g.place(), "kb"), g.ix.defaultTree()
	switch g.a.FolderState() {
	case app.FoldersNotKnown:
		t.Errorf("%s: not known: %s", what, g.ix.unknown)
		return
	case app.FoldersOn:
		if g.ix.P.GufiIndex != tree || !g.ix.FollowsFiles() {
			t.Errorf("%s: protected, with the index at %s", what, g.ix.P.GufiIndex)
		}
		if got := access(t, filepath.Join(tree, "closed")); got != closed {
			t.Errorf("%s: the closed folder's index: %s", what, got)
		}
		if hasText(t, tree, "qzjvsecret") {
			t.Errorf("%s: the protected index holds the text of a file its folder's readers cannot read", what)
		}
		if !hasText(t, tree, "qzjvopen") {
			t.Errorf("%s: the protected index lacks the open file's text", what)
		}
		if st, err := os.Stat(plain); err == nil && st.Mode().Perm() != 0o700 {
			t.Errorf("%s: the plain index beside the one in use is %o", what, st.Mode().Perm())
		}
	default:
		if g.ix.P.GufiIndex != plain || g.ix.FollowsFiles() {
			t.Errorf("%s: not protected, with the index at %s", what, g.ix.P.GufiIndex)
		}
		src, _ := os.Stat(g.kb)
		if st, err := os.Stat(plain); err != nil || st.Mode().Perm() != src.Mode().Perm() {
			t.Errorf("%s: the plain index in use: %v %v", what, st, err)
		}
		if st, err := os.Stat(tree); err == nil && st.Mode().Perm() != 0o700 {
			t.Errorf("%s: a protected index not in use is %o", what, st.Mode().Perm())
		}
	}
}

// closedBeside checks the disk as a stop left it, before a start: a tree
// that is not the one f had in use is closed to other accounts.
func closedBeside(t *testing.T, f *fixture, what string) {
	t.Helper()
	for _, p := range []string{filepath.Join(f.place(), "kb"), f.ix.defaultTree()} {
		if p == f.ix.P.GufiIndex {
			continue
		}
		if st, err := os.Stat(p); err == nil && st.Mode().Perm() != 0o700 {
			t.Errorf("%s: %s, not in use, is %o", what, p, st.Mode().Perm())
		}
	}
}

// hasText reports whether a database of the tree at root holds word.
func hasText(t *testing.T, root, word string) bool {
	found := false
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" && raw(t, p, word) {
			found = true
		}
		return nil
	})
	return found
}

// A failure at each step of turning it on and of turning it off, and the
// Studio killed at each, followed by a start and by a sync after it: the
// index in use is protected exactly where the App says so.
func TestTurningItOnOrOffStoppedAtEachStep(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	for _, on := range []bool{true, false} {
		for _, step := range accessSteps {
			for _, kill := range []bool{false, true} {
				name := map[bool]string{true: "on", false: "off"}[on] + ", " + step + ", " + map[bool]string{true: "killed", false: "failed"}[kill]
				t.Run(name, func(t *testing.T) {
					f := stepsFixture(t, !on)
					if kill {
						cmd := exec.Command(os.Args[0], "-test.run", "^TestAccessStepChild$")
						cmd.Env = append(os.Environ(), "INDEX_ACCESS_CHILD="+step, "INDEX_ACCESS_KB="+f.kb, "INDEX_ACCESS_BASE="+f.base, "INDEX_ACCESS_ON="+map[bool]string{true: "1", false: ""}[on])
						out, err := cmd.CombinedOutput()
						var ee *exec.ExitError
						if !errors.As(err, &ee) || ee.ExitCode() != -1 {
							t.Fatalf("the child was not killed: %v %s", err, out)
						}
					} else {
						f.ix.accessStep = func(s string) error {
							if s == step {
								return errors.New("failed at " + s)
							}
							return nil
						}
						code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": on, "place": f.place(), "confirm": true})
						if code != 200 {
							t.Fatalf("%d %s", code, raw)
						}
						if j := f.finished(int(body["job"].(map[string]any)["id"].(float64))); j.State != "error" {
							t.Fatalf("%+v", j)
						}
					}
					closedBeside(t, f, "before a start")
					g := f.started()
					protectedNow(t, g, "after a start")
					g.ix.Sweep(context.Background(), func(string) {})
					protectedNow(t, g, "after a sync")
					protectedNow(t, g.started(), "after another start")
				})
			}
		}
	}
}

// TestAccessStepChild is the Studio TestTurningItOnOrOffStoppedAtEachStep
// kills: it turns it on or off and is killed at the step named.
func TestAccessStepChild(t *testing.T) {
	step := os.Getenv("INDEX_ACCESS_CHILD")
	if step == "" {
		t.Skip("run by TestTurningItOnOrOffStoppedAtEachStep")
	}
	f := (&fixture{t: t, kb: os.Getenv("INDEX_ACCESS_KB"), base: os.Getenv("INDEX_ACCESS_BASE")}).againSignedIn()
	f.ix.accessStep = func(s string) error {
		if s == step {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
		return nil
	}
	on := os.Getenv("INDEX_ACCESS_ON") == "1"
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": on, "place": f.place(), "confirm": true})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	f.finished(int(body["job"].(map[string]any)["id"].(float64)))
	t.Fatal("not killed")
}
