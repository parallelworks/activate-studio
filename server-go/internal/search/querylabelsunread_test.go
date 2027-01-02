package search

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// breakLabels makes the file l's labels are kept in one that cannot be
// read, and gives what puts it right.
func breakLabels(t *testing.T, e *Engine, id string) func() {
	t.Helper()
	f := filepath.Join(e.IndexBase, "tags-overlay.json")
	if id != "kb" {
		f = e.Tags.Library.LabelsFile(id)
	}
	good, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	put := func(b []byte) {
		if err := os.WriteFile(f, b, 0o644); err != nil {
			t.Fatal(err)
		}
		e.Tags.Invalidate(context.Background())
	}
	put([]byte("{"))
	return func() { put(good) }
}

// A library whose labels cannot be read is not asked a query with a label
// condition: alone it is refused, and so are its SQL and its export; among
// others it is left out and named. It answered as if nothing had a label.
// A query with no such condition is asked as ever.
func TestAQueryOfLabelsThatCannotBeReadSaysSo(t *testing.T) {
	e := labelEngine(t)
	e.Getenv = func(k string) string {
		return map[string]string{"STUDIO_EXPORT_DIR": filepath.Join(e.IndexBase, "out")}[k]
	}
	libs := labelScope(t, e, "here", "u-lab")
	for _, l := range libs {
		setLabel(t, e, l, labelFar, "review")
	}
	if err := e.Tags.Overlay.Set("a/note.txt", []string{"review"}); err != nil {
		t.Fatal(err)
	}
	e.Tags.Invalidate(context.Background())
	single := libraries.ViewerOf("")
	for _, id := range []string{"here", "u-lab", "kb"} {
		other := "here"
		if id == other {
			other = "u-lab"
		}
		body, _ := json.Marshal(map[string]any{"builder": labelIs(), "library": id})
		both, _ := json.Marshal(map[string]any{"builder": labelIs(), "library": []string{id, other}})
		export, _ := json.Marshal(map[string]any{"builder": labelIs(), "library": id, "name": id + ".tsv", "format": "tsv"})
		mend := breakLabels(t, e, id)
		refused := func(what string, err error) {
			t.Helper()
			if err == nil || status(err) != 409 || !strings.Contains(err.Error(), " cannot be queried: its labels could not be read: the file the Studio keeps ") {
				t.Errorf("%s, %s: %v", id, what, err)
			}
		}
		_, _, cmds, err := built(t, e, labelIs(), id)
		refused("alone", err)
		if len(cmds) != 0 {
			t.Errorf("%s, alone: asked %q", id, cmds)
		}
		_, err = e.QuerySQL(context.Background(), body, single, "kb")
		refused("its SQL", err)
		_, err = e.Export(context.Background(), export, single, "kb", ExportAccess{Admin: true})
		refused("its export", err)
		rows, r, _, err := built(t, e, labelIs(), id, other)
		if err != nil || len(rows) != 1 || !strings.Contains(rows[0], "|md|1|") || len(r.Omitted) != 1 || r.Omitted[0].ID != id || r.Omitted[0].Partial || !strings.HasPrefix(r.Omitted[0].Reason, "its labels could not be read: ") || r.Failed == nil || len(*r.Failed) != 1 {
			t.Errorf("%s with another: %q %+v %v", id, rows, r, err)
		}
		if s, err := e.QuerySQL(context.Background(), both, single, "kb"); err != nil || len(s.Commands) != 1 || len(s.Stages) == 0 {
			t.Errorf("%s with another, the SQL: %+v %v", id, s, err)
		}
		plain := map[string]any{"source": "files", "groupBy": "extension", "sort": "count"}
		if rows, r, _, err := built(t, e, plain, id); err != nil || len(rows) == 0 || len(r.Omitted) != 0 {
			t.Errorf("%s, no label asked for: %q %+v %v", id, rows, r, err)
		}
		mend()
		if rows, r, _, err := built(t, e, labelIs(), id); err != nil || len(rows) != 1 || len(r.Omitted) != 0 {
			t.Errorf("%s, put right: %q %+v %v", id, rows, r, err)
		}
	}
}

// Where a part of the main library's labels was not read, its answer and
// its export carry the sentence a search does.
func TestAQueryOfLabelsReadInPartSaysSo(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder its account cannot read, and a script")
	}
	e := labelEngine(t)
	e.Getenv = func(k string) string {
		return map[string]string{"STUDIO_EXPORT_DIR": filepath.Join(e.IndexBase, "out")}[k]
	}
	e.Tags.Overlay.Set("mid.dat", []string{"review"})
	e.Tags.Invalidate(context.Background())
	// A gufi_query that ends as one that could not read all of the index.
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "gufi_query"), []byte("#!/bin/sh\n'"+filepath.Join(realGufi, "gufi_query")+"' \"$@\"\necho \"d\"\nexit 1\n"), 0o755)
	e.Tags.Runner = gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
	shut := filepath.Join(e.GufiIndex, "a")
	os.Chmod(shut, 0)
	t.Cleanup(func() { os.Chmod(shut, 0o755) })
	_, part, err := e.Tags.MainCarrying(context.Background(), kb.WantedLabels([]string{"review"}))
	os.Chmod(shut, 0o755)
	if err != nil || part == "" {
		t.Fatalf("labels read whole: %q %v", part, err)
	}
	rows, r, _, err := built(t, e, labelIs(), "kb")
	if err != nil || len(rows) != 1 || rows[0] != "dat|1|2000" || len(r.Omitted) != 1 || !r.Omitted[0].Partial || r.Omitted[0].Reason != part {
		t.Errorf("%q %+v %v", rows, r, err)
	}
	b, _ := json.Marshal(map[string]any{"builder": labelIs(), "library": "kb", "name": "part.tsv", "format": "tsv"})
	x, err := e.Export(context.Background(), b, libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil || x.Rows != 1 || len(x.Omitted) != 1 || x.Omitted[0].Reason != part {
		t.Errorf("export: %+v %v", x, err)
	}
}
