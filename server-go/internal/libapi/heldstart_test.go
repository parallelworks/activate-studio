package libapi

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A Studio started with the drive inside the main folder, or the main
// folder's own, not connected holds it before its first sync: the card
// says so, an upload into it is refused, and its index is kept. Without
// the look at start, the main library's holds, kept in memory, were empty
// till the first sync, so the upload was taken and its follow replaced
// that folder's part of the index.
func TestAStartWithTheDriveGoneHoldsItBeforeTheFirstSync(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	nas := filepath.Join(f.kb, "nas")
	put(t, filepath.Join(f.kb, "root.md"), "notes on the ibex at the top\n")
	put(t, filepath.Join(nas, "n.md"), "notes on the manatee\n")
	put(t, filepath.Join(nas, "deep", "d.md"), "notes on the dugong\n")
	asMounts(t, nas)
	f.buildMain("manatee")
	f.s.ix().Sweep(context.Background(), func(string) {})
	f.s.builds.stop()

	// Stopped, the drive goes, and the Studio starts again.
	back := emptiedOut(t, nas, filepath.Join(f.dir, "nas-away"))
	g := newBuildFixtureIn(t, f.dir)
	kb.Register(g.mux, g.a)
	if l := g.library(libraries.PrimaryID); !slices.Equal(heldOn(l), []string{nas}) {
		t.Fatalf("at start: held %v", heldOn(l))
	}
	why := nas + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Update index to use the folder as it is."
	if code, b := g.upload("kb", "nas", "w.md", "notes on the wombat\n"); code != 403 || b["error"] != why {
		t.Fatalf("an upload into nas at start: %d %v", code, b)
	}
	want(t, "nas kept at start", g.hits("dugong", "kb"), []string{"nas/deep/d.md"})
	back()
	g.s.ix().Sweep(context.Background(), func(string) {})
	if l := g.library(libraries.PrimaryID); len(heldOn(l)) != 0 {
		t.Fatalf("back: held %v", heldOn(l))
	}
	g.s.builds.stop()

	// The main folder's own drive.
	emptied(t, f.kb)
	h := newBuildFixtureIn(t, f.dir)
	kb.Register(h.mux, h.a)
	if l := h.library(libraries.PrimaryID); l["empty"] != f.kb || l["emptyOther"] != true || l["writable"] != false {
		t.Fatalf("the main folder at start: empty %v, other %v, writable %v", l["empty"], l["emptyOther"], l["writable"])
	}
	if code, _ := h.upload("kb", "", "w.md", "notes on the wombat\n"); code != 403 {
		t.Fatalf("an upload at the top at start: %d", code)
	}
	want(t, "the index kept at start", h.hits("ibex", "kb"), []string{"root.md"})
}
