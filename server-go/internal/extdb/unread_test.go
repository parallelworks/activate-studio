package extdb

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A folder readable when the folders with the Studio's own tables are
// listed, unreadable when the export walks the index, and readable again
// before the drop keeps its tables: its text never reached the artifact.
// The report says so, and the next conversion moves it.
func TestConvertTreeKeepsAFolderItCouldNotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder at mode 0")
	}
	bin := convertBin(t)
	files := map[string]string{
		"heron.txt":      "the heron colony nests by the river",
		"sub/budget.txt": "budget for the observatory",
	}
	src, tree := studioTree(t, bin, files, nil, nil)
	sub := filepath.Join(tree, "sub")
	lib := filepath.Join(t.TempDir(), ".extdb")
	convertStep = func(step string) {
		switch step {
		case "listed":
			os.Chmod(sub, 0)
		case "exported":
			os.Chmod(sub, 0o755)
		}
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755); convertStep = func(string) {} })
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, GufiBin: bin})
	convertStep = func(string) {}
	if err != nil {
		t.Fatalf("%v (%+v)", err, rep)
	}
	// Its words go only with text, and vectors are not moved here.
	if got := tablesOf(t, filepath.Join(sub, "db.db")); !slices.Contains(got, "words") {
		t.Errorf("the folder the export could not read lost its words: %v (%+v)", got, rep)
	}
	if got := tablesOf(t, filepath.Join(tree, "db.db")); slices.Contains(got, "words") {
		t.Errorf("the top folder keeps %v", got)
	}
	if !strings.Contains(rep.Error, "1 folder keeps the Studio's own tables: the write could not read it") {
		t.Errorf("report: %q", rep.Error)
	}
	kept := false
	for _, k := range rep.Kept {
		kept = kept || (k.Path == "sub" && strings.Contains(k.Why, "could not read"))
	}
	if !kept {
		t.Errorf("kept: %+v", rep.Kept)
	}
	// Search reads the folder's own words as well as the shards.
	lim := searchLimits()
	both := lim
	both.StudioText = true
	if got := walk(t, bin, tree, "observatory", both, nil, "fts"); len(got) != 1 || !strings.HasPrefix(got[0], "budget.txt:") {
		t.Errorf("words in the folder kept: %v", got)
	}

	// The next conversion reads it: its text moves, and its tables go.
	again, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, GufiBin: bin})
	if err != nil || again.Error != "" || again.Files != 2 {
		t.Fatalf("again: %+v %v", again, err)
	}
	if got := tablesOf(t, filepath.Join(sub, "db.db")); slices.Contains(got, "words") {
		t.Errorf("sub keeps %v", got)
	}
	if got := walk(t, bin, tree, "observatory", lim, nil, "fts"); len(got) != 1 || !strings.HasPrefix(got[0], "budget.txt:") {
		t.Errorf("words from the shards: %v", got)
	}
}
