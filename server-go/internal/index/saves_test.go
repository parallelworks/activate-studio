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

func newSavesBed(t *testing.T, takes bool, before ...func(kb string)) *savesBed {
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
	for _, fn := range before {
		fn(f.kb)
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
		b.said("alpha/a.txt", "label plan", "closed since")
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

// A folder closed since before the first build, as one person's own in a
// shared library, says nothing against a save.
func TestALabelStaysBesideAFolderAlwaysClosed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs a folder this account cannot list")
	}
	b := newSavesBed(t, true, func(kb string) {
		write(t, filepath.Join(kb, "private", "in", "own.txt"), "own\n")
		os.Chmod(filepath.Join(kb, "private"), 0)
		t.Cleanup(func() { os.Chmod(filepath.Join(kb, "private"), 0o755) })
	})
	b.label("alpha/a.txt", "plan")
	b.writeOver("alpha/a.txt", "saved\n")
	b.sync()
	b.want("alpha/a.txt", "plan")
}

// A folder that closed since the last sync may have the old file. One
// closed already at that sync does not, though the index has its files, and
// that is known over a restart.
func TestOnlyAFolderClosedSinceTheLastSyncHoldsALabelBack(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs a folder this account cannot list")
	}
	b := newSavesBed(t, true)
	b.label("alpha/a.txt", "plan")
	b.label("alpha/b.txt", "draft")
	os.Chmod(b.at("beta"), 0)
	t.Cleanup(func() { os.Chmod(b.at("beta"), 0o755) })
	b.writeOver("alpha/a.txt", "saved\n")
	// The index does not answer, so this sync decides nothing, and the next
	// still takes beta for closed since.
	ctx, stop := context.WithCancel(context.Background())
	kb.PathsAsked = stop
	t.Cleanup(func() { kb.PathsAsked = nil })
	time.Sleep(5 * time.Millisecond)
	b.ix.Sweep(ctx, b.ix.Log.Write)
	kb.PathsAsked = nil
	b.sync()
	b.want("alpha/a.txt", "")
	b.said("alpha/a.txt", "label plan", "closed since")

	b.writeOver("alpha/b.txt", "saved\n")
	b.sync()
	b.want("alpha/b.txt", "draft")
	b.restart()
	b.writeOver("alpha/b.txt", "saved again\n")
	b.sync()
	b.want("alpha/b.txt", "draft")
}

// A whole build leaves a closed folder out of the index. One closed since the
// last sync may have the old file all the same.
func TestAFolderClosedBeforeABuildHoldsALabelBack(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs a folder this account cannot list")
	}
	b := newSavesBed(t, true)
	b.label("alpha/a.txt", "plan")
	b.rename("alpha/a.txt", "beta/a.txt")
	os.Chmod(b.at("beta"), 0)
	t.Cleanup(func() { os.Chmod(b.at("beta"), 0o755) })
	write(t, b.at("alpha/a.txt"), "another\n")
	if j := b.finished(mustBuild(t, b.ix).ID); j.State != "done" {
		t.Fatalf("build %s", *j.Error)
	}
	if b.ix.hadFiles("beta") {
		t.Fatal("the build kept the closed folder's files, so this tests nothing")
	}
	b.sync()
	b.want("alpha/a.txt", "")
	b.said("alpha/a.txt", "label plan", "closed since")
}

// A person's change of labels waits for no decision, whenever it comes
// between a save and the sync, and is what the file has after. Where the old
// label was not added to theirs, the log says so.
func TestAPersonsLabelWaitsForNothingAndStays(t *testing.T) {
	said := []string{"alpha/a.txt", "given label own meanwhile", "label plan was not added"}
	change := func(b *savesBed, add, remove []string) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			_, err := b.m.Tags.Apply(context.Background(), []string{"alpha/a.txt"}, add, remove)
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the change of labels waits for the sync")
		}
	}
	saved := func(t *testing.T, folder bool) *savesBed {
		b := newSavesBed(t, true)
		b.label("alpha/a.txt", "plan")
		b.writeOver("alpha/a.txt", "saved\n")
		if folder {
			if _, err := b.ix.IndexDir(context.Background(), "alpha"); err != nil {
				t.Fatal(err)
			}
		}
		return b
	}
	for name, folder := range map[string]bool{"before the folder is indexed": false, "after it": true} {
		t.Run(name, func(t *testing.T) {
			b := saved(t, folder)
			change(b, []string{"own"}, nil)
			b.restart()
			b.sync()
			b.want("alpha/a.txt", "own")
			b.said(said...)
		})
	}
	t.Run("while it is decided", func(t *testing.T) {
		b := saved(t, false)
		asked, go_ := make(chan bool), make(chan bool)
		kb.PathsAsked = func() { asked <- true; <-go_ }
		t.Cleanup(func() { kb.PathsAsked = nil })
		ended := make(chan bool)
		go func() { b.sync(); close(ended) }()
		<-asked
		change(b, []string{"own"}, nil)
		go_ <- true
		<-ended
		b.want("alpha/a.txt", "own")
		kb.PathsAsked = nil
		b.sync()
		b.want("alpha/a.txt", "own")
		b.said(said...)
	})
	t.Run("added and taken off while it is decided", func(t *testing.T) {
		b := saved(t, false)
		kb.PathsAsked = func() {
			change(b, []string{"own"}, nil)
			change(b, nil, []string{"own"})
		}
		b.sync()
		kb.PathsAsked = nil
		b.sync()
		b.want("alpha/a.txt", "")
	})
	t.Run("while the folder's indexes are compared", func(t *testing.T) {
		b := saved(t, false)
		c := &jobCtx{ix: b.ix, ctx: context.Background(), rec: &jobRec{}}
		b.label("alpha/b.txt", "draft")
		b.writeOver("alpha/b.txt", "saved\n")
		d := c.compareSaves("alpha", "", true)
		d.paths["alpha/b.txt"] = d.left["alpha/b.txt"].oldFile()
		delete(d.gone, "alpha/b.txt")
		if _, err := b.m.Tags.Apply(context.Background(), []string{"alpha/b.txt"}, nil, []string{"draft"}); err != nil {
			t.Fatal(err)
		}
		c.noteSaves(d)()
		if o := b.ix.saves.n.Paths["alpha/b.txt"]; o == nil || !o.Changed {
			t.Fatalf("the change is not noted: %+v", o)
		}
		if len(b.ix.saves.said.paths) > 0 {
			t.Fatal("what was said is kept")
		}
	})
}
