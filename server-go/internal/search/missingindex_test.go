package search

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// An index deleted (or moved) on the other computer: GUFI says so and
// exits 0, and the search found nothing there. The library is left out,
// and the search says why, never that it was searched; by either engine.
func TestADeletedIndexIsLeftOutAndSaysWhy(t *testing.T) {
	e, idx, _ := onLabIndex(t)
	for _, eng := range []string{"parallel", "vt"} {
		e.SearchEngine = func() string { return eng }
		if got, om := labSearch(t, e, "lynx"); len(got) != 2 || len(om) != 0 {
			t.Fatalf("%s, all there: %q %+v", eng, got, om)
		}
		if err := os.Rename(idx, idx+".away"); err != nil {
			t.Fatal(err)
		}
		got, om := labSearch(t, e, "lynx")
		os.Rename(idx+".away", idx)
		if len(got) != 0 || len(om) != 1 || om[0].Partial || om[0].Label != "Lab index" ||
			om[0].Reason != "its index is not there on me@lab-index:2222 (deleted or moved), so none of it was searched" {
			t.Fatalf("%s, the index gone: %q %+v", eng, got, om)
		}
	}
}

// A library on this computer whose index was deleted is left out too, as
// its index not found.
func TestADeletedIndexHereIsLeftOut(t *testing.T) {
	e := vtEngine(t)
	dir := filepath.Dir(e.IndexBase)
	idx := filepath.Join(dir, "cluster", "idx", "proj")
	b, _ := json.Marshal([]any{map[string]any{"id": "here", "label": "Here", "indexRoot": idx, "sourceRoot": filepath.Join(dir, "cluster", "proj")}})
	if err := os.WriteFile(filepath.Join(e.IndexBase, "libraries.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, eng := range []string{"parallel", "vt"} {
		e.SearchEngine = func() string { return eng }
		if err := os.Rename(idx, idx+".away"); err != nil {
			t.Fatal(err)
		}
		libs, _, err := e.Reg.Scope(context.Background(), []string{"here"}, libraries.ViewerOf(""), "kb")
		om := &libraries.Omissions{}
		hits := e.SearchScope(context.Background(), libs, "tiny", 10, ScopeOpts{Omitted: om})
		os.Rename(idx+".away", idx)
		if err != nil || len(hits) != 0 || len(om.Items()) != 1 || om.Items()[0].Reason != "index not found" {
			t.Fatalf("%s: %v %d hits %+v", eng, err, len(hits), om.Items())
		}
	}
}

// The Library tree of a library on another computer says why a folder
// lists nothing, where GUFI said why: its index deleted or moved, a folder
// not in it, or the account there not allowed to open it. A folder that is
// there and empty lists nothing and says nothing.
func TestTheTreeSaysWhyAFolderListsNothing(t *testing.T) {
	e, idx, _ := onLabIndex(t)
	libs, _, err := e.Reg.Scope(context.Background(), []string{"u-lab"}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 1 {
		t.Fatalf("scope %v %v", libs, err)
	}
	tree := func(rel string) (int, string) {
		t.Helper()
		es, err := e.RemoteTree(context.Background(), libs[0].IndexRoot, rel)
		if err == nil {
			return len(es), ""
		}
		var ae *apierr.Error
		if !errors.As(err, &ae) {
			t.Fatalf("%q: %v", rel, err)
		}
		return ae.Status, ae.Message
	}
	if n, said := tree(""); n != 2 || said != "" {
		t.Fatalf("all there: %d %q", n, said)
	}
	os.MkdirAll(filepath.Join(idx, "empty"), 0o755)
	if n, said := tree("empty"); n != 0 || said != "" {
		t.Fatalf("an empty folder: %d %q", n, said)
	}
	if code, said := tree("nowhere"); code != 404 || said != "nowhere is not in its index on me@lab-index:2222" {
		t.Fatalf("a folder not in it: %d %q", code, said)
	}
	os.Chmod(filepath.Join(idx, "shut"), 0)
	code, said := tree("shut")
	os.Chmod(filepath.Join(idx, "shut"), 0o755)
	if code != 403 || said != "the account on me@lab-index:2222 may not open shut in its index" {
		t.Fatalf("a folder shut: %d %q", code, said)
	}
	os.Chmod(idx, 0)
	code, said = tree("")
	os.Chmod(idx, 0o755)
	if code != 403 || said != "the account on me@lab-index:2222 may not open its index" {
		t.Fatalf("the index shut: %d %q", code, said)
	}
	os.Rename(idx, idx+".away")
	code, said = tree("")
	os.Rename(idx+".away", idx)
	if code != 404 || said != "its index is not there on me@lab-index:2222 (deleted or moved)" {
		t.Fatalf("the index gone: %d %q", code, said)
	}
}
