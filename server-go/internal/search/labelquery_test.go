package search

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// queried is a canned query held to labels: its rows joined with "|", what
// was left out, and its commands.
func queried(t *testing.T, e *Engine, body map[string]any, labels ...string) (rows []string, left []libraries.Omission, cmds []string, err error) {
	t.Helper()
	ctx, done := gufitrace.Start(context.Background(), "query")
	b, _ := json.Marshal(body)
	r, err := e.QueryLabeled(ctx, b, libraries.ViewerOf(""), "kb", labels)
	for _, c := range done() {
		cmds = append(cmds, c.Command)
	}
	if err != nil {
		return nil, nil, cmds, err
	}
	for _, row := range r.Rows {
		rows = append(rows, strings.Join(row, "|"))
	}
	return rows, r.Omitted, cmds, nil
}

// labelSizes is the labeled files of a test library with their sizes, the
// totals a query has to give.
func labelSizes(files map[string]passageFile, has func(string) bool) (n, bytes int, dirs map[string][2]int) {
	dirs = map[string][2]int{}
	for p, f := range files {
		if has(p) {
			n++
			bytes += len(f.text)
			d := dirs[parentOf(p)]
			dirs[parentOf(p)] = [2]int{d[0] + 1, d[1] + len(f.text)}
		}
	}
	return n, bytes, dirs
}

// A canned query held to a label counts the labeled files alone: each
// file, its type's total and its folder's, by its own label and a
// folder's, here and on another computer, in one walk or several.
func TestACannedQueryHeldToALabelCountsTheLabeledFiles(t *testing.T) {
	e := labelEngine(t)
	files := labelFiles60()
	libs := labelScope(t, e, "here", "u-lab")
	has := func(p string) bool {
		return p == labelFar || p == "logs/wildcat-00.md" || strings.HasPrefix(p, "deep/er/")
	}
	for _, l := range libs {
		setLabel(t, e, l, labelFar, "review")
		setLabel(t, e, l, "logs/wildcat-00.md", "review")
		for p := range files {
			// On the other computer one by one, so the list is long.
			if l.ID == "u-lab" && strings.HasPrefix(p, "deep/er/") {
				setLabel(t, e, l, p, "review")
			}
		}
	}
	setLabel(t, e, libs[0], "deep/er", "Review")
	n, bytes, dirs := labelSizes(files, has)
	line, least := remoteLine, labelPartMin
	t.Cleanup(func() { remoteLine, labelPartMin = line, least })
	for _, c := range []struct {
		lib   string
		parts bool
	}{{"here", false}, {"u-lab", false}, {"u-lab", true}} {
		remoteLine, labelPartMin = line, least
		if c.parts {
			remoteLine, labelPartMin = 0, 500
		}
		what := fmt.Sprintf("%s, several walks %v", c.lib, c.parts)
		for _, canned := range []string{"largest", "newest", "oldest", "recent"} {
			rows, left, cmds, err := queried(t, e, map[string]any{"canned": canned, "n": 100, "days": 3650, "library": c.lib}, "review")
			if err != nil || len(left) != 0 || len(rows) != n {
				t.Fatalf("%s %s: %d rows, want %d; %+v %v", what, canned, len(rows), n, left, err)
			}
			for _, r := range rows {
				p, _, _ := strings.Cut(r, "|")
				if !has(p) {
					t.Errorf("%s %s: %s", what, canned, r)
				}
			}
			if (len(cmds) > 1) != c.parts {
				t.Errorf("%s %s: %d commands", what, canned, len(cmds))
			}
		}
		rows, _, _, err := queried(t, e, map[string]any{"canned": "by_extension", "library": c.lib}, "review")
		if want := fmt.Sprintf("md|%d|%d", n, bytes); err != nil || !slices.Equal(rows, []string{want}) {
			t.Errorf("%s: %q, want %q; %v", what, rows, want, err)
		}
		rows, _, _, err = queried(t, e, map[string]any{"canned": "big_directories", "library": c.lib}, "review")
		var want []string
		for d, v := range dirs {
			want = append(want, fmt.Sprintf("%s|%d|%d", d, v[0], v[1]))
		}
		slices.Sort(want)
		got := slices.Sorted(slices.Values(rows))
		if err != nil || !slices.Equal(got, want) || !strings.HasPrefix(rows[0], "deep/er|") {
			t.Errorf("%s: %q, want %q; %v", what, rows, want, err)
		}
		// In a folder: inside the labeled one, above it, beside it.
		for sub, k := range map[string]int{"deep/er": dirs["deep/er"][0], "deep": dirs["deep/er"][0], "logs/": 2, "dee": 0} {
			rows, _, _, err := queried(t, e, map[string]any{"canned": "largest", "n": 100, "subtree": sub, "library": c.lib}, "review")
			if err != nil || len(rows) != k {
				t.Errorf("%s in %s: %d rows, want %d; %v", what, sub, len(rows), k, err)
			}
		}
		if _, _, cmds, err := queried(t, e, map[string]any{"canned": "largest", "subtree": "../x", "library": c.lib}, "review"); err == nil || len(cmds) != 0 {
			t.Errorf("%s: a folder outside the index: %v %q", what, err, cmds)
		}
		// Nothing carries it: no walk.
		if rows, left, cmds, err := queried(t, e, map[string]any{"canned": "largest", "library": c.lib}, "draft"); err != nil || len(rows)+len(left)+len(cmds) != 0 {
			t.Errorf("%s, no labeled file: %q %+v %q %v", what, rows, left, cmds, err)
		}
	}
	// Both libraries: totals added up, files each in its library.
	remoteLine, labelPartMin = line, least
	both := []string{"here", "u-lab"}
	rows, _, _, err := queried(t, e, map[string]any{"canned": "by_extension", "library": both}, "review")
	if want := fmt.Sprintf("all|md|%d|%d", 2*n, 2*bytes); err != nil || !slices.Equal(rows, []string{want}) {
		t.Errorf("both: %q, want %q; %v", rows, want, err)
	}
	rows, _, _, err = queried(t, e, map[string]any{"canned": "largest", "n": 100, "library": both}, "review")
	if err != nil || len(rows) != 2*n {
		t.Errorf("both: %d rows, want %d; %v", len(rows), 2*n, err)
	}
}

// A library whose labels are not read is not counted: refused alone, left
// out and named among others; a list too long for the command is read
// from a file, gone after.
func TestACannedQueryWithLabelsNotReadIsNotAnswered(t *testing.T) {
	e := labelEngine(t)
	libs := labelScope(t, e, "here", "u-lab")
	setLabel(t, e, libs[0], labelFar, "review")
	setLabel(t, e, libs[1], labelFar, "review")
	f := e.Tags.Library.LabelsFile("here")
	good, _ := os.ReadFile(f)
	os.WriteFile(f, []byte("{"), 0o644)
	if _, _, cmds, err := queried(t, e, map[string]any{"canned": "largest", "library": "here"}, "review"); err == nil || !strings.Contains(err.Error(), "cannot be queried: its labels could not be read") || len(cmds) != 0 {
		t.Errorf("alone: %v %q", err, cmds)
	}
	rows, left, cmds, err := queried(t, e, map[string]any{"canned": "largest", "library": []string{"here", "u-lab"}}, "review")
	if err != nil || len(rows) != 1 || !strings.Contains(rows[0], labelFar) || len(left) != 1 || left[0].ID != "here" || left[0].Partial || len(cmds) != 1 {
		t.Errorf("with another: %q %+v %q %v", rows, left, cmds, err)
	}
	os.WriteFile(f, good, 0o644)

	dir := t.TempDir()
	walkValuesDirFor = func(string) string { return filepath.Join(dir, "walk") }
	wasArg := argMax
	t.Cleanup(func() { walkValuesDirFor, argMax = walkValuesDir, wasArg })
	argMax = 8000
	rows, _, cmds, err = queried(t, e, map[string]any{"canned": "largest", "library": "here"}, "review")
	if err != nil || len(rows) != 1 || len(cmds) != 1 || !strings.Contains(cmds[0], "AS studio_l") || strings.Contains(cmds[0], "far-from") {
		t.Errorf("from a file: %q %q %v", rows, cmds, err)
	}
	if ents, err := os.ReadDir(filepath.Join(dir, "walk")); err != nil || len(ents) != 0 {
		t.Errorf("files left: %v %v", ents, err)
	}
}

// With no label a query is the one plan gufi's golden test holds, sent as
// it is, at the top of the index; no label is read for it.
func TestACannedQueryWithNoLabelIsAsBefore(t *testing.T) {
	e := labelEngine(t)
	e.Tags.HoldReadsForTests(func() { t.Error("labels read") })
	defer e.Tags.HoldReadsForTests(nil)
	for _, l := range labelScope(t, e, "here", "u-lab") {
		for _, canned := range []string{"largest", "newest", "oldest", "by_extension", "big_directories"} {
			body := map[string]any{"canned": canned, "library": l.ID}
			b, _ := json.Marshal(body)
			p, plan, err := e.planFor(context.Background(), l, b)
			if err != nil {
				t.Fatal(err)
			}
			want, err := e.planCommand(p, l, plan)
			if err != nil {
				t.Fatal(err)
			}
			_, _, got, err := queried(t, e, body)
			if err != nil || len(got) != 1 || !l.Remote() && got[0] != want.Command || strings.Contains(got[0], " lf") {
				t.Errorf("%s %s: %q, want %q; %v", l.ID, canned, got, want.Command, err)
			}
			if l.Remote() && !strings.Contains(got[0], gufi.ShellQuote(plan.Stages.E)) {
				t.Errorf("%s %s: %q, want %q in it", l.ID, canned, got, plan.Stages.E)
			}
		}
	}
}

// As the person, a held query's labeled paths are in values no argument
// shows, and the query run with them counts the labeled file alone.
func TestAPersonsHeldQueryHidesItsLabeledPaths(t *testing.T) {
	e := labelEngine(t)
	l := labelScope(t, e, "here")[0]
	p, err := e.planner(context.Background(), l, false)
	if err != nil {
		t.Fatal(err)
	}
	for canned, want := range map[string]string{"largest": labelFar, "by_extension": "md", "big_directories": "logs"} {
		b, _ := json.Marshal(map[string]any{"canned": canned})
		q, plan, err := planOnly(p, b, &gufi.LabelSet{Roots: []gufi.LabeledRoot{{Root: l.IndexRoot, Paths: []string{labelFar}}}}, false)
		if err != nil {
			t.Fatal(err)
		}
		hidden, vals := gufi.HideValues(plan.Args())
		if strings.Contains(strings.Join(hidden, " "), "far-from") {
			t.Errorf("%s: the path is in an argument: %q", canned, hidden)
		}
		db, err := hiddenValuesDB(vals)
		if err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(t.TempDir(), "q.db")
		os.WriteFile(f, db, 0o600)
		var args []string
		for _, a := range hidden {
			args = append(args, strings.ReplaceAll(a, gufi.HiddenPlace, f))
		}
		out, err := exec.Command(filepath.Join(realGufi, "gufi_query"), append(args, l.IndexRoot)...).CombinedOutput()
		rows := planRows(q, plan, string(out))
		if err != nil || len(rows) != 1 || rows[0][0] != want {
			t.Errorf("%s: %q %v %.400s", canned, rows, err, out)
		}
	}
}
