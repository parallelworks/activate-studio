package libapi

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// The Search page with a label chip on finds the labeled file of each
// library though a hundred others match better, and with the labels of
// one not readable says so and gives the other's.
func TestTheSearchPageFindsALabeledFileHoweverLowItRanks(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	f.s.Engine.Tags = kb.Default.Tags
	last := "lynx-the-one-with-the-label-and-the-longest-name.md"
	folder := filepath.Join(t.TempDir(), "field")
	for _, root := range []string{f.kb, folder} {
		for i := range 100 {
			put(t, filepath.Join(root, "notes", fmt.Sprintf("lynx-%02d.md", i)), "lynx lynx lynx\n")
		}
		put(t, filepath.Join(root, "notes", last), "one lynx among many other words of a long report\n")
	}
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		t.Fatalf("index main: %d %v", code, b)
	}
	eventually(t, "the main library's build", func() bool { return !f.s.ix().Indexing() && len(f.hits("lynx", "kb")) > 40 })
	id := f.addLocal(folder, false)
	for _, lib := range []string{"", id} {
		body := map[string]any{"paths": []string{"notes/" + last}, "add": []string{"review"}}
		if lib != "" {
			body["library"] = lib
		}
		if code, b := f.call("POST", "/api/kb/tags", body); code != 200 {
			t.Fatalf("label in %q: %d %v", lib, code, b)
		}
	}
	both := []string{id + ":notes/" + last, "kb:notes/" + last}
	if both[0] > both[1] {
		both[0], both[1] = both[1], both[0]
	}
	want(t, "every library", f.hitsOf("lynx", "all&tags=review&limit=10"), both)
	want(t, "the main library", f.hitsOf("lynx", "kb&tags=review&limit=10"), []string{"kb:notes/" + last})
	want(t, "the other", f.hitsOf("lynx", id+"&tags=review&limit=10"), []string{id + ":notes/" + last})

	lib, err := f.s.Reg.Get(t.Context(), id, "kb", nil)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f.s.Engine.Tags.Library.LabelsFile(kb.StateKey(lib.ID, lib.IndexRoot)), []byte("{"), 0o644)
	want(t, "one's labels not read", f.hitsOf("lynx", "all&tags=review&limit=10"), []string{"kb:notes/" + last})
	_, b := f.call("GET", "/api/search?q=lynx&library=all&tags=review", nil)
	om, _ := b["omitted"].([]any)
	if len(om) != 1 || om[0].(map[string]any)["id"] != id || om[0].(map[string]any)["partial"] != false {
		t.Fatalf("left out: %v", om)
	}
}
