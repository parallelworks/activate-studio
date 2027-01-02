package search

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// manyLabels labels n files of l that are gone, listed before every file
// there is, and each of files, by its path.
func manyLabels(t *testing.T, e *Engine, id string, n int, files map[string][]string) {
	t.Helper()
	ents := map[string]any{}
	for i := range n {
		ents[fmt.Sprintf("aa-gone/survey-%05d.md", i)] = map[string]any{"tags": []string{"review"}, "at": "2027-01-01T00:00:00.000Z"}
	}
	for p, tags := range files {
		ents[p] = map[string]any{"tags": tags, "at": "2027-01-01T00:00:00.000Z"}
	}
	l := labelScope(t, e, id)[0]
	b, _ := json.Marshal(map[string]any{"version": 1, "indexRoot": l.IndexRoot, "entries": ents})
	f := e.Tags.Library.LabelsFile(id)
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// built is a query of the builder's over the libraries ids, its rows
// sorted and joined with "|", and its commands.
func built(t *testing.T, e *Engine, builder map[string]any, ids ...string) (rows []string, r *QueryResult, cmds []string, err error) {
	t.Helper()
	ctx, done := gufitrace.Start(context.Background(), "query")
	b, _ := json.Marshal(map[string]any{"builder": builder, "library": ids})
	r, err = e.QueryScope(ctx, b, libraries.ViewerOf(""), "kb")
	for _, c := range done() {
		cmds = append(cmds, c.Command)
	}
	if err != nil {
		return nil, nil, cmds, err
	}
	for _, row := range r.Rows {
		rows = append(rows, strings.Join(row, "|"))
	}
	slices.Sort(rows)
	return rows, r, cmds, nil
}

func labelIs(more ...map[string]any) map[string]any {
	return map[string]any{"source": "files", "groupBy": "extension", "sort": "count",
		"filters": append([]map[string]any{{"field": "label", "op": "eq", "value": "review"}}, more...)}
}

// Query's label filter keeps every labeled file, however many there are:
// it kept the first 5,000. Two conditions each keep their own, folders'
// labels hold for what they hold, and the paths are in a file that is
// gone afterwards.
func TestALabelFilterOfQueryTakesEveryLabeledFile(t *testing.T) {
	e := labelEngine(t)
	dir := t.TempDir()
	walkValuesDirFor = func(string) string { return filepath.Join(dir, "walk") }
	t.Cleanup(func() { walkValuesDirFor = walkValuesDir })
	here := map[string][]string{"deep/er": {"review"}, "deep/er/wildcat-02.md": {"review", "final"}, "logs/wildcat-00.md": {"review", "final"}, "logs/wildcat-03.md": {"Review"}, "logs/wildcat-06.md": {"final"}}
	files := labelFiles60()
	n, bytes, _ := labelSizes(files, func(p string) bool {
		return strings.HasPrefix(p, "deep/er/") || p == "logs/wildcat-00.md" || p == "logs/wildcat-03.md"
	})
	final := map[string]any{"field": "label", "op": "eq", "value": "final"}
	for _, gone := range []int{0, 9000} {
		manyLabels(t, e, "here", gone, here)
		rows, _, cmds, err := built(t, e, labelIs(), "here")
		if want := []string{fmt.Sprintf("md|%d|%d", n, bytes)}; err != nil || !slices.Equal(rows, want) {
			t.Fatalf("%d more: %q, want %q; %v", gone, rows, want, err)
		}
		if long := strings.Contains(cmds[0], "ATTACH"); len(cmds) != 1 || long != (gone > 0) || gone > 0 && len(cmds[0]) > 16<<10 {
			t.Errorf("%d more: %d commands, %d bytes, a file %v", gone, len(cmds), len(cmds[0]), long)
		}
		rows, _, _, err = built(t, e, labelIs(final), "here")
		k, size, _ := labelSizes(files, func(p string) bool { return p == "deep/er/wildcat-02.md" || p == "logs/wildcat-00.md" })
		if want := []string{fmt.Sprintf("md|%d|%d", k, size)}; err != nil || !slices.Equal(rows, want) {
			t.Errorf("%d more, two labels: %q, want %q; %v", gone, rows, want, err)
		}
	}
	// Both of two conditions with long lists, or either.
	manyLabels(t, e, "here", 9000, here)
	or := labelIs(map[string]any{"field": "label", "op": "contains", "value": "revie"})
	or["match"] = "any"
	rows, _, _, err := built(t, e, or, "here")
	if want := []string{fmt.Sprintf("md|%d|%d", n, bytes)}; err != nil || !slices.Equal(rows, want) {
		t.Errorf("either of two: %q, want %q; %v", rows, want, err)
	}
	if ents, err := os.ReadDir(filepath.Join(dir, "walk")); err != nil || len(ents) != 0 {
		t.Errorf("files left: %v %v", ents, err)
	}
}

// With another library each is asked alone, for the list is not one
// statement's; a computer that cannot be given so long a command says so,
// and how to shorten it.
func TestALongLabelFilterAcrossLibraries(t *testing.T) {
	e := labelEngine(t)
	for _, id := range []string{"here", "u-lab"} {
		manyLabels(t, e, id, 600, map[string][]string{"logs/wildcat-00.md": {"review"}})
	}
	size := len(labelFiles60()["logs/wildcat-00.md"].text)
	rows, r, _, err := built(t, e, labelIs(), "here", "u-lab")
	if want := []string{fmt.Sprintf("all|md|2|%d", 2*size)}; err != nil || !slices.Equal(rows, want) || r.Engine != "merge" || r.MergeReason != "a label is on too many files for one statement" {
		t.Fatalf("both: %q, want %q; %+v %v", rows, want, r, err)
	}
	line := remoteLine
	t.Cleanup(func() { remoteLine = line })
	remoteLine = 10000
	_, _, cmds, err := built(t, e, labelIs(), "u-lab")
	if err == nil || !strings.Contains(err.Error(), "the query is too long to run on ") || !strings.Contains(err.Error(), "label their folder instead") || len(cmds) != 0 {
		t.Errorf("there: %v, %d commands", err, len(cmds))
	}
	rows, r, _, err = built(t, e, labelIs(), "here", "u-lab")
	if want := []string{fmt.Sprintf("all|md|1|%d", size)}; err != nil || !slices.Equal(rows, want) || len(*r.Failed) != 1 || !strings.Contains((*r.Failed)[0].Error, "too long to run") {
		t.Errorf("one of both: %q, want %q; %+v %v", rows, want, r, err)
	}
}

// A full export keeps the same files as the page.
func TestALongLabelFilterIsExported(t *testing.T) {
	e, _ := exportRemoteEngine(t, 30)
	roots := kb.Roots{KBRoot: e.KBRoot, IndexBase: e.IndexBase, GufiIndex: e.GufiIndex}
	e.Tags = &kb.Tags{Roots: roots, Overlay: &kb.Overlay{Roots: roots}, Library: &kb.LibraryLabels{Roots: roots}, Runner: e.Local, GufiAvailable: func() bool { return true }}
	b, _ := json.Marshal([]map[string]any{{"id": "here", "label": "Field notes", "indexRoot": e.GufiIndex + "/d1", "sourceRoot": e.KBRoot + "/d1"}})
	os.WriteFile(filepath.Join(e.IndexBase, "libraries.json"), b, 0o644)
	manyLabels(t, e, "here", 9000, map[string][]string{"f00011.txt": {"review"}})
	manyLabels(t, e, "u-remote", 600, map[string][]string{"d1/f00011.txt": {"review"}})
	export := func(lib string) (*ExportResult, error) {
		return e.Export(context.Background(), []byte(`{"builder":{"source":"files","filters":[{"field":"label","op":"eq","value":"review"}],"groupBy":"none","sort":"size"},"library":"`+lib+`","name":"`+lib+`.tsv","format":"tsv","overwrite":true}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	}
	for _, lib := range []string{"here", "u-remote"} {
		r, err := export(lib)
		if err != nil || r.Rows != 1 {
			t.Errorf("%s: %+v %v", lib, r, err)
			continue
		}
		if b, _ := os.ReadFile(r.Path); !strings.Contains(string(b), "f00011.txt") {
			t.Errorf("%s: %q", lib, b)
		}
	}
	line := remoteLine
	t.Cleanup(func() { remoteLine = line })
	remoteLine = 10000
	if _, err := export("u-remote"); err == nil || !strings.Contains(err.Error(), "too long to run") {
		t.Errorf("there: %v", err)
	}
}

// A file of the main library whose label the Studio keeps beside it, and
// the index does not have, is found by Query's label filter.
func TestALabelFilterOfQueryReadsTheLabelsKeptBesideTheLibrary(t *testing.T) {
	e := labelEngine(t)
	if err := e.Tags.Overlay.Set("a/note.txt", []string{"review"}); err != nil {
		t.Fatal(err)
	}
	e.Tags.Invalidate(context.Background())
	rows, _, _, err := built(t, e, labelIs(), "kb")
	if want := []string{"txt|1|10"}; err != nil || !slices.Equal(rows, want) {
		t.Errorf("%q, want %q; %v", rows, want, err)
	}
}
