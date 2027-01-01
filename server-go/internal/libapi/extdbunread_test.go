package libapi

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
)

// A folder of a folder library readable when the folders with the
// Studio's own tables are listed, unreadable when the write's export walks
// the index, and readable again before the drop keeps its tables: its
// text never reached the artifact. The library's log says so, and the
// next write moves it.
func TestExtdbWriteKeepsAFolderItCouldNotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder at mode 0")
	}
	f := newBuildFixture(t)
	id := f.folderLibrary("papers", map[string]string{"a/heron.md": "# Heron\n\nnotes on the grey heron colony\n", "b/kestrel.txt": "quarterly figures for the kestrel survey"})
	index := f.extStatus(id)["index"].(string)
	var b string
	filepath.WalkDir(index, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "b" {
			b = p
		}
		return nil
	})
	if b == "" {
		t.Fatalf("no folder b in %s", index)
	}
	words := func() bool {
		tables, err := extdb.StudioTables(filepath.Join(b, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		return tables["words"]
	}
	if !words() {
		t.Fatal("folder b has no words to begin with")
	}

	f.setPreview(true)
	extWriteStep = func(step string) {
		switch step {
		case "listed":
			os.Chmod(b, 0)
		case "exported":
			os.Chmod(b, 0o755)
		}
	}
	t.Cleanup(func() { os.Chmod(b, 0o755); extWriteStep = func(string) {} })
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, r)
	}
	f.writeEnded(id)
	extWriteStep = func(string) {}
	if !words() {
		t.Fatal("the folder the write could not read lost its words")
	}
	if got := f.hits("kestrel", id); !slices.Equal(got, []string{"b/kestrel.txt"}) {
		t.Fatalf("search for kestrel: %v", got)
	}
	if log := f.s.builds.ix().Log.Tail(50); !strings.Contains(log, "1 folder keeps its text in the index's own tables: the write could not read it") {
		t.Fatalf("log: %s", log)
	}

	// The next write reads it: its text moves, and its words go.
	before := f.s.builds.extRecordOf(id).WrittenAt
	time.Sleep(1100 * time.Millisecond)
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write again: %d %v", code, r)
	}
	for i := 0; i < 600 && (f.s.builds.extRecordOf(id).WrittenAt == before || f.s.builds.extWriting(id)); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if words() {
		t.Fatal("folder b keeps its words after a write that read it")
	}
	if got := f.hits("kestrel", id); !slices.Equal(got, []string{"b/kestrel.txt"}) {
		t.Fatalf("search for kestrel after: %v", got)
	}
}
