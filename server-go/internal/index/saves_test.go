package index

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// savesBed is an indexed library with labels, whose disk takes them
// (takes) or not.
type savesBed struct {
	*fixture
	m *kb.Module
}

func newSavesBed(t *testing.T, takes bool) *savesBed {
	t.Helper()
	if runtime.GOOS != "linux" {
		takes = false
	}
	f := newFixture(t)
	kb.RefuseXattrs.Store(!takes)
	was := kb.Default
	b := &savesBed{fixture: f, m: kb.New(f.a)}
	b.m.Tags.GufiAvailable = func() bool { return true }
	kb.Default = b.m
	t.Cleanup(func() { kb.Default = was; kb.RefuseXattrs.Store(false) })
	for _, n := range []string{"alpha/a.txt", "alpha/b.txt", "beta/c.txt"} {
		write(t, filepath.Join(f.kb, n), "the first "+n+"\n")
	}
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s", *j.Error)
	}
	b.sync()
	return b
}

func (b *savesBed) at(rel string) string { return filepath.Join(b.kb, filepath.FromSlash(rel)) }

func (b *savesBed) sync() []string {
	// The scan's times are whole milliseconds.
	time.Sleep(5 * time.Millisecond)
	return b.ix.Sweep(context.Background(), b.ix.Log.Write)
}

func (b *savesBed) label(rel string, tags ...string) {
	b.t.Helper()
	if _, err := b.m.Tags.Apply(context.Background(), []string{rel}, tags, nil); err != nil {
		b.t.Fatal(err)
	}
	b.sync()
}

// restart is the Studio started again on what it left.
func (b *savesBed) restart() { b.ix.saves = saves{} }

func (b *savesBed) want(rel, tags string) {
	b.t.Helper()
	own := strings.Join(b.m.Tags.ReadBatch([]string{b.at(rel)})[b.at(rel)], ",")
	in := strings.Join(b.m.Tags.LabelsFor(context.Background(), []string{rel})[0], ",")
	if own != tags || in != tags {
		b.t.Errorf("%s has %q, and %q in the index, not %q\n%s", rel, own, in, tags, b.ix.Log.Tail(60))
	}
}

func (b *savesBed) said(parts ...string) {
	b.t.Helper()
	if !slices.ContainsFunc(strings.Split(b.ix.Log.Tail(1000), "\n"), func(l string) bool {
		return !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(l, p) })
	}) {
		b.t.Errorf("not in the log: %q\n%s", parts, b.ix.Log.Tail(60))
	}
}

func (b *savesBed) rename(from, to string) {
	b.t.Helper()
	if err := os.Rename(b.at(from), b.at(to)); err != nil {
		b.t.Fatal(err)
	}
}

// hold keeps the number of the file at rel in use. Given to a new file in the
// same second, as no save by hand does, it would be the same file to the
// index, which has the second a file was made.
func (b *savesBed) hold(rel string) {
	if f, err := os.Open(b.at(rel)); err == nil {
		b.t.Cleanup(func() { f.Close() })
	}
}

// writeOver is LibreOffice's save, and renameAway Word's and vim's.
func (b *savesBed) writeOver(rel, text string) {
	b.hold(rel)
	write(b.t, b.at(rel+".tmp"), text)
	b.rename(rel+".tmp", rel)
}

func (b *savesBed) renameAway(rel, text string) {
	b.hold(rel)
	write(b.t, b.at(rel+".new"), text)
	b.rename(rel, rel+".old")
	b.rename(rel+".new", rel)
	os.Remove(b.at(rel + ".old"))
}

func bothDisks(t *testing.T, fn func(t *testing.T, b *savesBed)) {
	for name, takes := range map[string]bool{"a disk that takes labels": true, "a disk that does not": false} {
		t.Run(name, func(t *testing.T) { fn(t, newSavesBed(t, takes)) })
	}
}

// A label stays on a file that LibreOffice, Word or vim saves, one save
// after the other, and the next sync reads nothing again for it.
func TestALabelStaysOverASave(t *testing.T) {
	bothDisks(t, func(t *testing.T, b *savesBed) {
		b.label("alpha/a.txt", "plan")
		ways := map[string]func(){
			"written beside and renamed over": func() { b.writeOver("alpha/a.txt", "the second\n") },
			"the old one renamed away":        func() { b.renameAway("alpha/a.txt", "the third\n") },
			"two saves between two syncs": func() {
				b.writeOver("alpha/a.txt", "the fourth\n")
				b.renameAway("alpha/a.txt", "the fifth\n")
			},
			"vim": func() {
				vim, err := exec.LookPath("vim")
				if err != nil {
					return
				}
				c := exec.Command(vim, "-u", "NONE", "-N", "-es", "-c", "set backupcopy=no writebackup", "-c", "%s/the/a/", "-c", "wq", b.at("alpha/a.txt"))
				if out, err := c.CombinedOutput(); err != nil {
					t.Fatalf("%v %s", err, out)
				}
			},
		}
		for name, save := range ways {
			was, _ := kb.Identify(b.at("alpha/a.txt"))
			b.hold("alpha/a.txt")
			save()
			if now, _ := kb.Identify(b.at("alpha/a.txt")); now == was && name != "vim" {
				t.Fatalf("%s: the same file", name)
			}
			b.sync()
			b.want("alpha/a.txt", "plan")
			if again := b.sync(); len(again) > 0 {
				t.Errorf("%s: read again for the label: %v", name, again)
			}
		}
		b.want("alpha/b.txt", "")
	})
}

// A save whose folder was indexed by itself keeps its label over a stop
// before the sync that decides, and so does one made while the Studio was
// closed.
func TestALabelStaysOverASaveAndAStop(t *testing.T) {
	bothDisks(t, func(t *testing.T, b *savesBed) {
		b.label("alpha/a.txt", "plan")
		b.writeOver("alpha/a.txt", "the second\n")
		if _, err := b.ix.IndexDir(context.Background(), "alpha"); err != nil {
			t.Fatal(err)
		}
		b.restart()
		b.sync()
		b.want("alpha/a.txt", "plan")

		b.restart()
		b.writeOver("alpha/a.txt", "the third\n")
		reapplyOverlay(context.Background(), "", false)
		b.sync()
		b.want("alpha/a.txt", "plan")
	})
}

// A label goes with the file that has it, and never to a file that is not,
// or may not be, a save of it.
func TestALabelGoesToNoOtherFile(t *testing.T) {
	bothDisks(t, func(t *testing.T, b *savesBed) {
		b.label("alpha/a.txt", "plan")
		b.label("alpha/b.txt", "draft")

		// Swapped by name.
		b.rename("alpha/a.txt", "alpha/x")
		b.rename("alpha/b.txt", "alpha/a.txt")
		b.rename("alpha/x", "alpha/b.txt")
		b.sync()
		b.want("alpha/a.txt", "draft")
		b.want("alpha/b.txt", "plan")

		// Moved to another folder, a new file in its place.
		b.rename("alpha/a.txt", "beta/a.txt")
		write(t, b.at("alpha/a.txt"), "another\n")
		b.sync()
		b.want("beta/a.txt", "draft")
		b.want("alpha/a.txt", "")
		b.said("alpha/a.txt", "label draft", "at beta/a.txt")

		// Kept beside as a backup.
		b.rename("alpha/b.txt", "alpha/b.txt~")
		write(t, b.at("alpha/b.txt"), "another\n")
		b.sync()
		b.want("alpha/b.txt", "")
		b.want("alpha/b.txt~", "plan")

		// Another file of the library moved over it.
		b.rename("beta/c.txt", "beta/a.txt")
		b.sync()
		b.want("beta/a.txt", "")
		b.said("beta/a.txt", "before, at beta/c.txt")

		// The same where each folder was indexed by itself first, the one it
		// left before the one it is in.
		b.label("alpha/a.txt", "plan")
		b.rename("beta/a.txt", "alpha/a.txt")
		for _, d := range []string{"beta", "alpha"} {
			if _, err := b.ix.IndexDir(context.Background(), d); err != nil {
				t.Fatal(err)
			}
		}
		b.sync()
		b.want("alpha/a.txt", "")

		// Nothing at its path at a sync in between.
		b.label("alpha/a.txt", "plan")
		b.hold("alpha/a.txt")
		os.Remove(b.at("alpha/a.txt"))
		b.sync()
		write(t, b.at("alpha/a.txt"), "another\n")
		b.sync()
		b.want("alpha/a.txt", "")
	})
}

// What is noted is not carried over where it may be another person's file,
// a part of the library was not read, a person changed the labels
// meanwhile, or the library was last looked at long ago.
func TestALabelNotCarriedOverIsSaid(t *testing.T) {
	b := newSavesBed(t, true)
	noted := func() {
		b.label("alpha/a.txt", "plan")
		b.writeOver("alpha/a.txt", "saved\n")
		if _, err := b.ix.IndexDir(context.Background(), "alpha"); err != nil {
			t.Fatal(err)
		}
		if b.ix.saves.n.Paths["alpha/a.txt"] == nil {
			t.Fatal("nothing noted")
		}
	}
	noted()
	b.ix.saves.n.Paths["alpha/a.txt"].UID++
	b.sync()
	b.want("alpha/a.txt", "")
	b.said("alpha/a.txt", "label plan", "another owner")

	noted()
	if _, err := b.m.Tags.Apply(context.Background(), []string{"alpha/a.txt"}, nil, []string{"plan"}); err != nil {
		t.Fatal(err)
	}
	b.restart()
	b.sync()
	b.want("alpha/a.txt", "")

	if os.Geteuid() != 0 {
		noted()
		os.Chmod(b.at("beta"), 0)
		b.sync()
		os.Chmod(b.at("beta"), 0o755)
		b.want("alpha/a.txt", "")
		b.said("alpha/a.txt", "label plan", "could not be read")
		b.sync()
	}

	// With the folders' permissions on nothing is carried over, or kept.
	noted()
	b.ix.protected = true
	b.ix.settleSaves(context.Background(), Scan{}, true, b.ix.Log.Write)
	b.ix.protected = false
	if exists(b.ix.savesFile()) {
		t.Error("the notes are left with the folders' permissions on")
	}
	b.sync()
	b.want("alpha/a.txt", "")

	b.label("alpha/a.txt", "plan")
	long := time.Now().Add(-8 * 24 * time.Hour)
	b.ix.saves.n.Looked = long
	os.Chtimes(b.ix.P.SweepState, long, long)
	b.writeOver("alpha/a.txt", "weeks later\n")
	b.sync()
	b.want("alpha/a.txt", "")
	b.said("alpha/a.txt", "label plan", "more than 7 days ago")
}
