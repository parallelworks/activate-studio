package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// Turned off from not known with no choice saved (a Studio launched with
// STUDIO_FOLDER_PERMISSIONS=required that had its plain index, or one whose
// setting was lost): the plain index is built at the default place, which
// is the tree in use. A build that fails or is stopped there leaves that
// tree as it was; it never removes it.
func TestTurningItOffFromNotKnownThatFailsKeepsTheIndexInUse(t *testing.T) {
	for _, step := range []string{"pending", "built"} {
		t.Run(step, func(t *testing.T) {
			f := newSignedIn(t)
			passed(filepath.Dir(f.kb))
			os.Chmod(f.kb, 0o755)
			f.build()
			plain := f.ix.P.GufiIndex
			if !exists(filepath.Join(plain, "db.db")) {
				t.Fatal("no plain index")
			}
			testEnv["STUDIO_FOLDER_PERMISSIONS"] = "required"
			defer delete(testEnv, "STUDIO_FOLDER_PERMISSIONS")
			g := f.boot(f.kb).settled()
			if g.a.FolderState() != app.FoldersNotKnown {
				t.Fatalf("required, never chosen: %v", g.a.FolderState())
			}
			if g.ix.P.GufiIndex != plain {
				t.Fatalf("the tree in use is %s, not the plain one %s", g.ix.P.GufiIndex, plain)
			}
			g.ix.accessStep = func(s string) error {
				if s == step {
					return errors.New("stopped at " + s)
				}
				return nil
			}
			code, body, raw := g.do("POST", "/api/index/access", map[string]any{"on": false, "confirm": true})
			if code == 200 {
				if job, _ := body["job"].(map[string]any); job != nil {
					if j := g.finished(int(job["id"].(float64))); j.State == "done" {
						t.Fatalf("the build did not stop at %s", step)
					}
				}
			} else if code >= 500 {
				t.Fatalf("%d %s", code, raw)
			}
			if !exists(filepath.Join(plain, "db.db")) {
				t.Fatalf("stopped at %s: the index in use at %s is gone", step, plain)
			}
			if !hasText(t, plain, "quokkafish") {
				t.Errorf("stopped at %s: the index in use lost its text", step)
			}
			// And the start after it keeps it.
			h := f.boot(f.kb).settled()
			if !exists(filepath.Join(plain, "db.db")) || h.ix.P.GufiIndex != plain {
				t.Errorf("stopped at %s, started again: the index in use is gone (%s)", step, h.ix.P.GufiIndex)
			}
		})
	}
}

// A leftover copy beside a tree outside the index folder begins with a dot;
// in the index folder itself the Studio never names one so, and a folder
// named so there is left as it is, as before the setting.
func TestADotNameInTheIndexFolderIsNotAStagingCopy(t *testing.T) {
	f := newSignedIn(t)
	dot := filepath.Join(f.ix.P.IndexDir, ".gufi.staging-99")
	plain := filepath.Join(f.ix.P.IndexDir, "gufi.staging-98")
	for _, d := range []string{dot, plain} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.ix.removeStaging()
	f.ix.removals.wg.Wait()
	if !exists(dot) {
		t.Error("a dot name in the index folder was taken for a staging copy")
	}
	if exists(plain) {
		t.Error("a staging copy no job owns is left")
	}
}

// Main folder A with the setting on, then B, then A again, where the start
// cannot reconcile the folders (B's put aside, A's brought back): the sync
// state in place is then not known to be A's, and a sync over it would seal
// it with A's tree. That start is not known: nothing is synced until the
// next start reconciles them.
func TestAStartThatCannotReconcileTheFoldersIsNotKnown(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	f := stepsFixture(t, true)
	tree := f.ix.P.GufiIndex
	other := filepath.Join(filepath.Dir(f.kb), "other")
	write(t, filepath.Join(other, "o.md"), "qzjvother\n")
	g := f.boot(other)
	if g.a.FolderState() != app.FoldersOff {
		t.Fatalf("another folder: %v", g.a.FolderState())
	}
	stash := g.ix.P.Stash
	os.MkdirAll(stash, 0o700)
	os.Chmod(stash, 0o500)
	defer os.Chmod(stash, 0o700)
	back := g.boot(f.kb)
	if back.a.FolderState() != app.FoldersNotKnown || !strings.Contains(back.ix.unknown, "folder") {
		t.Fatalf("back, not reconciled: %v %q", back.a.FolderState(), back.ix.unknown)
	}
	sealed := func() []byte { b, _ := os.ReadFile(back.ix.P.SweepState); return b }
	was := sealed()
	back.ix.Sweep(context.Background(), func(string) {})
	if string(sealed()) != string(was) {
		t.Error("a sync wrote the state it could not tell was this folder's")
	}
	os.Chmod(stash, 0o700)
	again := back.boot(f.kb)
	if again.a.FolderState() != app.FoldersOn || again.ix.P.GufiIndex != tree {
		t.Fatalf("reconciled at the next start: %v %s %q", again.a.FolderState(), again.ix.P.GufiIndex, again.ix.unknown)
	}
	safe(t, again, "reconciled")
}
