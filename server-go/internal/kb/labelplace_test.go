package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// A label goes on the file of the library the request names, also where the
// main library has a folder named as another library's id and that library
// has the same path. With library=all the first part of a path is the
// library, and the labels come back under the paths as they were asked.
func TestALabelGoesToTheLibraryNamed(t *testing.T) {
	b := newPartsBed(t)
	other := t.TempDir()
	for _, f := range []string{filepath.Join(b.root, "exports", "a.csv"), filepath.Join(other, "a.csv"), filepath.Join(other, "exports", "a.csv")} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte("a"), 0o644)
	}
	defs, _ := json.Marshal([]map[string]any{{"id": "exports", "label": "Exports", "indexRoot": filepath.Join(b.ix, "idx-exports"), "sourceRoot": other}})
	os.WriteFile(filepath.Join(b.ix, "libraries.json"), defs, 0o644)

	os.MkdirAll(filepath.Join(b.ix, "idx-exports"), 0o755)

	own := func(library, path string) string {
		t.Helper()
		c, o := b.do("ada", "GET", "/api/kb/tags?library="+library+"&path="+path, nil)
		if c != 200 {
			t.Fatalf("read %s in %s: %d %v", path, library, c, o)
		}
		v, _ := json.Marshal(o["own"])
		return string(v)
	}
	set := func(body, want string) {
		t.Helper()
		c, o := b.do("ada", "POST", "/api/kb/tags", strings.NewReader(body))
		if v, _ := json.Marshal(o["updated"]); c != 200 || string(v) != want {
			t.Fatalf("%s: %d %v", body, c, o)
		}
	}
	set(`{"library":"kb","paths":["exports/a.csv"],"add":["main"]}`, `{"exports/a.csv":["main"]}`)
	if a, c := own("exports", "a.csv"), own("exports", "exports/a.csv"); a != "[]" || c != "[]" {
		t.Fatalf("a label of the main library is on the other's files: %s %s", a, c)
	}
	set(`{"library":"exports","paths":["exports/a.csv"],"add":["deep"]}`, `{"exports/a.csv":["deep"]}`)
	set(`{"library":"all","paths":["kb/exports/a.csv","exports/a.csv"],"add":["both"]}`,
		`{"exports/a.csv":["both"],"kb/exports/a.csv":["main","both"]}`)
	if a, c := own("exports", "a.csv"), own("exports", "exports/a.csv"); a != `["both"]` || c != `["deep"]` {
		t.Fatalf("the other library's: %s %s", a, c)
	}
	if a := own("all", "exports/a.csv"); a != `["both"]` {
		t.Fatalf("read across all: %s", a)
	}

	// A selection with a file of a library this person may only read says
	// so as before, and labels none of it.
	was := MainWriter
	t.Cleanup(func() { MainWriter = was })
	MainWriter = func(*http.Request) (bool, string) { return false, "the main library is read only" }
	c, o := b.do("ada", "POST", "/api/kb/tags", strings.NewReader(`{"library":"all","paths":["exports/a.csv","kb/exports/a.csv"],"add":["late"]}`))
	if c != 403 || o["error"] != "the main library is read only" || own("exports", "a.csv") != `["both"]` {
		t.Fatalf("with a read only one: %d %v", c, o)
	}
}

// labelRows answers the index's labels: one file's.
type labelRows struct{ row string }

func (l labelRows) Exec(context.Context, gufi.Command) (gufi.Result, error) {
	return gufi.Result{Stdout: []byte(l.row)}, nil
}

// Labels taken from the index at a first run are said as that; a warning is
// for a label file that was there and is gone, or cannot be read.
func TestLabelsTakenFromTheIndexAreAWarningOnlyWhereTheFileWasThere(t *testing.T) {
	for name, c := range map[string]struct {
		before func(ix string)
		want   string
	}{
		"first run": {func(string) {}, "level=INFO"},
		"no label kept in it": {func(ix string) {
			os.WriteFile(filepath.Join(ix, "tags-overlay.json"), []byte(`{"version":2,"entries":{}}`), 0o644)
		}, "level=INFO"},
		"gone, with its copy left": {func(ix string) {
			os.WriteFile(filepath.Join(ix, "tags-overlay.json.bak"), []byte(`{"version":2,"entries":{}}`), 0o644)
		}, "level=WARN msg=\"the label file is gone"},
		"cannot be read": {func(ix string) {
			os.WriteFile(filepath.Join(ix, "tags-overlay.json"), []byte(`{"version":2,`), 0o644)
		}, "level=WARN msg=\"the label file cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newPartsBed(t)
			os.WriteFile(filepath.Join(b.root, "a.txt"), []byte("a"), 0o644)
			c.before(b.ix)
			var log bytes.Buffer
			b.m.A.Log = slog.New(slog.NewTextHandler(&log, nil))
			b.m.Tags.GufiAvailable = func() bool { return true }
			b.m.Tags.Runner = gufi.NewRunner(labelRows{"f" + tagDelim + filepath.Join(b.m.Tags.Roots.GufiIndex, "a.txt") + tagDelim + "kept\n"}, nil, gufi.RunnerOptions{})
			b.m.recoverOverlay(context.Background())
			if got, _ := b.m.Tags.Overlay.Get("a.txt"); len(got) != 1 || got[0] != "kept" {
				t.Fatalf("not taken: %v", got)
			}
			if s := log.String(); strings.Count(s, "\n") != 1 || !strings.Contains(s, c.want) {
				t.Fatalf("said: %s", s)
			}
		})
	}
}
