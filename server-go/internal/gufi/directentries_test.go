package gufi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The walk's own reading of the entries gives vrpentries' rows, on the
// fixture as built and rolled up, where the top folder's database holds the
// entries of every folder below it.
func TestWalkEntriesReadAsVrpentries(t *testing.T) {
	bin := gufiBin(t)
	root := buildFixture(t, bin, t.TempDir())
	c := load[walkCases](t, "testdata/walk-cases.json")
	c.Walks = append(c.Walks,
		walkCase{Q: "budget", Lim: c.Walks[0].Lim, Refine: &RefineSpec{Name: "*.md OR reports/*", Text: "budget", Match: "all"}},
		walkCase{Q: "budget", Lim: c.Walks[0].Lim, Refine: &RefineSpec{Name: "*.txt", Text: "forecast", Match: "any"}})
	runner := NewRunner(NewLocal(bin), nil, RunnerOptions{Concurrency: 2, Threads: 2})
	walk := func(w walkCase, direct bool) string {
		lim := w.Lim
		lim.DirectEntries = direct
		args := append(append([]string{"-n", "2", "-d", Delim}, OnePassStages(w.Q, lim, []string{root}, nil, w.Refine)...), root)
		res, err := runner.Run(t.Context(), Command{Tool: ToolQuery, Args: args})
		if err != nil || res.Stderr != "" {
			t.Fatalf("%q direct=%v: %v %s", w.Q, direct, err, res.Stderr)
		}
		return withoutGateLines(string(res.Stdout))
	}
	check := func(label string) {
		rows := 0
		for _, w := range c.Walks {
			view, direct := walk(w, false), walk(w, true)
			if view != direct {
				t.Errorf("%s %q %+v: vrpentries gave\n%s\nthe walk's own reading gave\n%s", label, w.Q, w.Refine, view, direct)
			}
			rows += strings.Count(view, "\n")
		}
		if rows == 0 {
			t.Fatalf("%s: no rows at all", label)
		}
	}
	check("as built")

	rollup := filepath.Join(bin, "gufi_rollup")
	if _, err := os.Stat(rollup); err != nil {
		t.Skipf("no gufi_rollup in %s", bin)
	}
	if out, err := exec.Command(rollup, root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	res, err := NewLocal(bin).Exec(t.Context(), Command{Tool: ToolSQLite3, Args: []string{filepath.Join(root, "db.db"), "SELECT count(*) FROM pentries_rollup;"}})
	if err != nil || strings.TrimSpace(string(res.Stdout)) == "0" {
		t.Fatalf("not rolled up: %v %q", err, res.Stdout)
	}
	check("rolled up")
}

// withoutGateLines drops the empty line the files gate (-S) prints for each
// folder it lets through; every reader of a walk skips them.
func withoutGateLines(out string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(out, "\n") {
		if l != "\n" {
			b.WriteString(l)
		}
	}
	return b.String()
}
