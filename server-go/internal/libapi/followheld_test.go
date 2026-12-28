package libapi

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A write lands on a drive inside a library, and the drive goes before the
// write's own sync follows it: that sync finds the folder empty with
// another inode than the one recorded, and holds it as the timed sync
// does. Its part of the index is kept, its inode is not recorded, so the
// next sync holds it too, and nothing more is written in it. Back, the
// file written is indexed. The same for the library's own folder.
func TestAWriteFollowedAfterItsDriveWentIsHeld(t *testing.T) {
	was := followWait
	followWait = time.Second
	t.Cleanup(func() { followWait = was })
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "drive")
	nas := filepath.Join(src, "nas")
	put(t, filepath.Join(src, "a.md"), "alpha notes\n")
	put(t, filepath.Join(nas, "b.md"), "beta notes on the okapi\n")
	put(t, filepath.Join(nas, "deep", "c.md"), "gamma notes on the tapir\n")
	asMounts(t, nas)
	id := f.addLocal(src, true)
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	why := nas + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is."

	// The write, then the drive gone before its follow.
	if code, b := f.upload(id, "nas", "w.md", "notes on the wombat\n"); code != 200 {
		t.Fatalf("the write: %d %v", code, b)
	}
	back := emptiedOut(t, nas, filepath.Join(f.dir, "nas-away"))
	f.s.builds.followed(id)
	l := f.library(id)
	if !slices.Equal(heldOn(l), []string{nas}) || l["empty"] != nil {
		t.Fatalf("after the follow: held %v, empty %v", heldOn(l), l["empty"])
	}
	want(t, "nas kept after the follow", f.hits("okapi", id), []string{"nas/b.md"})
	want(t, "nas/deep kept after the follow", f.hits("tapir", id), []string{"nas/deep/c.md"})
	if code, b := f.upload(id, "nas", "x.md", "x"); code != 403 || b["error"] != why {
		t.Fatalf("an upload into nas after the follow: %d %v", code, b)
	}
	// The next timed sync holds it too: the inode recorded is the drive's.
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); !slices.Equal(heldOn(l), []string{nas}) {
		t.Fatalf("the next sync: held %v", heldOn(l))
	}
	want(t, "nas kept at the next sync", f.hits("okapi", id), []string{"nas/b.md"})

	// Back: the file written is indexed, and nothing is held.
	back()
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); len(heldOn(l)) != 0 {
		t.Fatalf("back: held %v", heldOn(l))
	}
	want(t, "back, the file written", f.hits("wombat", id), []string{"nas/w.md"})
	want(t, "back, nas", f.hits("okapi", id), []string{"nas/b.md"})

	// A write in nas, then the library's whole drive gone before its follow.
	if code, b := f.upload(id, "nas", "v.md", "notes on the vole\n"); code != 200 {
		t.Fatalf("the second write: %d %v", code, b)
	}
	backAll := emptiedOut(t, src, filepath.Join(f.dir, "drive-gone"))
	f.s.builds.followed(id)
	l = f.library(id)
	if l["empty"] != src || l["emptyOther"] != true {
		t.Fatalf("after the follow of nas with the drive gone: empty %v, other %v, held %v", l["empty"], l["emptyOther"], heldOn(l))
	}
	want(t, "nas kept with the drive gone", f.hits("okapi", id), []string{"nas/b.md"})
	want(t, "the top kept with the drive gone", f.hits("alpha", id), []string{"a.md"})
	backAll()
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); l["empty"] != nil || len(heldOn(l)) != 0 {
		t.Fatalf("back again: empty %v, held %v", l["empty"], heldOn(l))
	}
	want(t, "back again, the file written", f.hits("vole", id), []string{"nas/v.md"})

	// The library's own folder: a write at its top, then the drive gone.
	if code, b := f.upload(id, "", "top.md", "notes on the quokka\n"); code != 200 {
		t.Fatalf("the write at the top: %d %v", code, b)
	}
	emptiedOut(t, src, filepath.Join(f.dir, "drive-away"))
	f.s.builds.followed(id)
	l = f.library(id)
	if l["empty"] != src || l["emptyOther"] != true || l["writable"] != false {
		t.Fatalf("after the follow at the top: empty %v, other %v, writable %v", l["empty"], l["emptyOther"], l["writable"])
	}
	want(t, "the library kept after the follow", f.hits("alpha", id), []string{"a.md"})
	want(t, "nas kept with it", f.hits("okapi", id), []string{"nas/b.md"})
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); l["emptyOther"] != true {
		t.Fatalf("the next sync at the top: other %v", l["emptyOther"])
	}
}

// The same for the main library, whose write is followed by an index job
// of the top folder it is in, or of the files at its top, which can wait
// behind another job.
func TestAWriteFollowedAfterTheMainDriveWentIsHeld(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	nas := filepath.Join(f.kb, "nas")
	put(t, filepath.Join(f.kb, "root.md"), "notes on the ibex at the top\n")
	put(t, filepath.Join(f.kb, "projects", "gear.md"), "the gear ratio is odd\n")
	put(t, filepath.Join(nas, "n.md"), "notes on the narwhal\n")
	put(t, filepath.Join(nas, "deep", "d.md"), "notes on the dugong\n")
	asMounts(t, nas)
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		t.Fatalf("index main: %d %v", code, b)
	}
	eventually(t, "the main library's build", func() bool { return !f.s.ix().Indexing() && len(f.hits("narwhal", "kb")) > 0 })
	sweep := func() { f.s.ix().Sweep(context.Background(), func(string) {}) }
	sweep()
	ctx := context.Background()

	// A write in nas, then the drive gone before its follow.
	put(t, filepath.Join(nas, "w.md"), "notes on the wombat\n")
	back := emptiedOut(t, nas, filepath.Join(f.dir, "nas-away"))
	if _, err := f.s.ix().IndexDir(ctx, "nas"); err != nil {
		t.Fatalf("the follow: %v", err)
	}
	if l := f.library(libraries.PrimaryID); !slices.Equal(heldOn(l), []string{nas}) {
		t.Fatalf("after the follow: held %v", heldOn(l))
	}
	want(t, "nas kept after the follow", f.hits("narwhal", "kb"), []string{"nas/n.md"})
	want(t, "nas/deep kept after the follow", f.hits("dugong", "kb"), []string{"nas/deep/d.md"})
	sweep()
	if l := f.library(libraries.PrimaryID); !slices.Equal(heldOn(l), []string{nas}) {
		t.Fatalf("the next sync: held %v", heldOn(l))
	}
	want(t, "nas kept at the next sync", f.hits("dugong", "kb"), []string{"nas/deep/d.md"})
	back()
	sweep()
	if l := f.library(libraries.PrimaryID); len(heldOn(l)) != 0 {
		t.Fatalf("back: held %v", heldOn(l))
	}
	want(t, "back, the file written", f.hits("wombat", "kb"), []string{"nas/w.md"})

	// The main folder itself: a write at its top, then the drive gone.
	put(t, filepath.Join(f.kb, "top.md"), "notes on the quokka\n")
	emptied(t, f.kb)
	if _, err := f.s.ix().IndexRootDb(ctx); err != nil {
		t.Fatalf("the follow at the top: %v", err)
	}
	if l := f.library(libraries.PrimaryID); l["empty"] != f.kb || l["emptyOther"] != true {
		t.Fatalf("after the follow at the top: empty %v, other %v", l["empty"], l["emptyOther"])
	}
	want(t, "the files at the top kept", f.hits("ibex", "kb"), []string{"root.md"})
	want(t, "the rest kept", f.hits("gear", "kb"), []string{"projects/gear.md"})
	// A write in a top folder followed after the whole drive went.
	if _, err := f.s.ix().IndexDir(ctx, "projects"); err != nil {
		t.Fatalf("the follow of projects: %v", err)
	}
	if l := f.library(libraries.PrimaryID); l["empty"] != f.kb || l["emptyOther"] != true {
		t.Fatalf("after the follow of projects: empty %v, other %v", l["empty"], l["emptyOther"])
	}
	want(t, "projects kept", f.hits("gear", "kb"), []string{"projects/gear.md"})
}
