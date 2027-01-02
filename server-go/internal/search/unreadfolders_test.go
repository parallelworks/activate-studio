package search

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

const (
	hereShut = "the account on this computer may not open a folder of its index, such as deep; the rest was searched"
	labShut  = "the account on me@lab-index may not open a folder of its index, such as deep; the rest was searched"
	damaged  = "the database of a folder of its index is damaged: logs; the rest was searched"
)

// shutFolder closes a folder of an index to everyone, and gives the way to
// open it again.
func shutFolder(t *testing.T, dir string) (open func()) {
	t.Helper()
	open = func() { os.Chmod(dir, 0o755) }
	t.Cleanup(open)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("this account opens every folder")
	}
	return open
}

// damageFolder makes the db.db of a folder of an index one no reader opens.
func damageFolder(t *testing.T, dir string) (mend func()) {
	t.Helper()
	f := filepath.Join(dir, "db.db")
	was, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f, bytes.Repeat([]byte("x"), 4096), 0o644)
	return func() { os.WriteFile(f, was, 0o644) }
}

func inPart(id, reason string) string { return id + " in part: " + reason }

// leftOut is a list of omissions as lines, in order.
func leftOut(om []libraries.Omission) (out []string) {
	for _, o := range om {
		s := o.ID + ": " + o.Reason
		if o.Partial {
			s = inPart(o.ID, o.Reason)
		}
		if o.Quiet != (o.Partial && strings.Contains(o.Reason, "may not open a folder")) {
			s += " (quiet wrong)"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// A search says of a library here, as of one on another computer, that a
// folder of its index is closed or its database damaged, with the rest's
// files found, and it walks no index twice for it.
func TestASearchNamesAFolderOfTheIndexItCouldNotRead(t *testing.T) {
	e := labelEngine(t)
	libs := labelScope(t, e, "here", "u-lab")
	idx := libs[0].IndexRoot
	for _, engine := range []string{"parallel", "gufi_vt"} {
		e.SearchEngine = func() string { return engine }
		_, om, whole := limited(e, libs, "wildcat", 10, ScopeOpts{})
		if len(om) != 0 {
			t.Fatalf("%s: a whole index: %+v", engine, om)
		}
		open := shutFolder(t, filepath.Join(idx, "deep"))
		found, om, cmds := limited(e, libs, "wildcat", 100, ScopeOpts{})
		if got := leftOut(om); !slices.Equal(got, []string{inPart("here", hereShut), inPart("u-lab", labShut)}) || len(found) == 0 {
			t.Errorf("%s: closed: %d found, %q", engine, len(found), got)
		}
		if len(cmds) != len(whole) {
			t.Errorf("%s: %d commands, %d with the folder open", engine, len(cmds), len(whole))
		}
		open()

		mend := damageFolder(t, filepath.Join(idx, "logs"))
		found, om, _ = limited(e, libs, "wildcat", 100, ScopeOpts{})
		if got := leftOut(om); !slices.Equal(got, []string{inPart("here", damaged), inPart("u-lab", damaged)}) || len(found) == 0 {
			t.Errorf("%s: damaged: %d found, %q", engine, len(found), got)
		}
		mend()

		open = shutFolder(t, idx)
		found, om, _ = limited(e, libs[:1], "wildcat", 100, ScopeOpts{})
		if got := leftOut(om); len(got) != 1 || om[0].Partial || len(found) != 0 {
			t.Errorf("%s: the top closed: %d found, %q", engine, len(found), got)
		}
		open()
	}
}

// Query says it too, asked of one library or several, in one statement or
// merged, and of a canned query with more than one walk; a query of an
// index none of which opens is refused.
func TestAQueryNamesAFolderOfTheIndexItCouldNotRead(t *testing.T) {
	e := labelEngine(t)
	idx := labelScope(t, e, "here")[0].IndexRoot
	ask := func(name string, body map[string]any, want ...string) {
		t.Helper()
		b, _ := json.Marshal(body)
		r, err := e.QueryScope(context.Background(), b, libraries.ViewerOf(""), "kb")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		if got := leftOut(r.Omitted); !slices.Equal(got, want) || len(r.Rows) == 0 {
			t.Errorf("%s (%s): %d rows, %q, want %q", name, r.Engine, len(r.Rows), got, want)
		}
	}
	all := func(here, lab string) {
		t.Helper()
		ask("here", map[string]any{"canned": "largest", "library": "here"}, here)
		ask("there", map[string]any{"canned": "largest", "library": "u-lab"}, lab)
		ask("words", map[string]any{"builder": map[string]any{"source": "words", "text": "wildcat"}, "library": "here"}, here)
		both := map[string]any{"canned": "largest", "library": []string{"here", "u-lab"}}
		ask("both", both, here, lab)
		vtOff(t, func() { ask("merged", both, here, lab) })
	}
	open := shutFolder(t, filepath.Join(idx, "deep"))
	all(inPart("here", hereShut), inPart("u-lab", labShut))
	open()
	mend := damageFolder(t, filepath.Join(idx, "logs"))
	all(inPart("here", damaged), inPart("u-lab", damaged))
	mend()

	shutFolder(t, idx)
	for _, id := range []string{"here", "u-lab"} {
		if _, err := e.QueryScope(context.Background(), []byte(`{"canned":"largest","library":"`+id+`"}`), libraries.ViewerOf(""), "kb"); err == nil || !strings.Contains(err.Error(), "cannot be queried") {
			t.Errorf("%s, the top closed: %v", id, err)
		}
	}
}

// An export says it in omitted, here and on another computer, kept or
// downloaded, with no warning beside it.
func TestAnExportNamesAFolderTheAccountMayNotOpen(t *testing.T) {
	e, _ := exportRemoteEngine(t, 40)
	shutFolder(t, filepath.Join(e.GufiIndex, "d3"))
	for _, c := range []struct{ lib, host string }{{"kb", "this computer"}, {"u-remote", "me@host"}} {
		for _, dl := range []bool{false, true} {
			body := map[string]any{"builder": map[string]any{"source": "files"}, "library": c.lib, "name": "most.tsv", "format": "tsv", "overwrite": true}
			if dl {
				body["destination"] = "download"
			}
			b, _ := json.Marshal(body)
			var res *ExportResult
			var err error
			if dl {
				var d *ExportDownloadResult
				if d, err = e.ExportDownload(context.Background(), b, libraries.ViewerOf(""), "kb", ExportAccess{Admin: true}); err == nil {
					defer d.Cleanup()
					res = d.ExportResult
				}
			} else {
				res, err = e.Export(context.Background(), b, libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
			}
			if err != nil {
				t.Errorf("%s, download %v: %v", c.lib, dl, err)
				continue
			}
			want := "the account on " + c.host + " may not open a folder of its index, such as d3; the rest was searched"
			if got := leftOut(res.Omitted); res.Rows != 36 || res.Warning != "" || len(got) != 1 || res.Omitted[0].Reason != want || !res.Omitted[0].Partial {
				t.Errorf("%s, download %v: %d rows, warning %q, %q", c.lib, dl, res.Rows, res.Warning, got)
			}
		}
	}
}

// Labels of the main library read in part: said once, in the words of the
// labels, by a search and a query.
func TestMainLibraryLabelsReadInPart(t *testing.T) {
	e := labelEngine(t)
	main := labelScope(t, e, "kb")
	if err := e.Tags.Overlay.Set("mid.dat", []string{"review"}); err != nil {
		t.Fatal(err)
	}
	shutFolder(t, filepath.Join(e.GufiIndex, "a"))
	want := []string{inPart("kb", "the labels of a folder of its index could not be read, such as a, so a labeled file there may be missing")}
	found, om, _ := limited(e, main, "mid", 10, ScopeOpts{Labels: []string{"review"}})
	if got := leftOut(om); !slices.Equal(got, want) || !slices.Equal(found, []string{"kb:mid.dat"}) {
		t.Errorf("search: %q %q", found, got)
	}
	rows, om, _, err := queried(t, e, map[string]any{"canned": "largest", "library": "kb"}, "review")
	if got := leftOut(om); err != nil || !slices.Equal(got, want) || len(rows) != 1 {
		t.Errorf("query: %q %q %v", rows, got, err)
	}
}

// A line on gufi_query's error output that is not about a folder leaves the
// answer whole, whatever words it has.
func TestAWarningOfNoFolderLeavesAnAnswerWhole(t *testing.T) {
	e := labelEngine(t)
	pool := remote.New(remote.Options{Getenv: e.Getenv, IndexBase: e.IndexBase, Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", "( "+command+"\n); c=$?; echo 'Warning: a file named \"/x/Permission denied\" has no type: Permission denied' >&2; exit $c")
	}})
	t.Cleanup(pool.Close)
	e.Pool, e.Remote = pool, &remote.Runners{Pool: pool}
	if found, om, _ := limited(e, labelScope(t, e, "u-lab"), "wildcat", 10, ScopeOpts{}); len(found) == 0 || len(om) != 0 {
		t.Errorf("search: %d found, %+v", len(found), om)
	}
	for _, lib := range []any{"u-lab", []string{"here", "u-lab"}} {
		b, _ := json.Marshal(map[string]any{"canned": "largest", "library": lib})
		r, err := e.QueryScope(context.Background(), b, libraries.ViewerOf(""), "kb")
		if err != nil || len(r.Rows) == 0 || len(r.Omitted) != 0 {
			t.Errorf("query of %v: %+v %v", lib, r, err)
		}
	}
}

// Nothing is said of a folder closed to the person in the shared library
// read as them, by a walk or by what puts its lines in words.
func TestAPersonIsNotToldOfAClosedFolder(t *testing.T) {
	const said = "Error: Could not open directory \"/ix/payroll\": Permission denied (13)\n"
	e := &Engine{}
	u := gufi.UnreadOf(said, false)
	if u.None() {
		t.Fatal("the line names no folder")
	}
	if om := e.unreadIn(libraries.Library{ID: "kb", Label: "Shared", IndexRoot: libraries.RemotePrefix + "p1:" + libraries.PrimaryID}, u, []string{"/ix/gone"}); om != nil {
		t.Errorf("said: %+v", om)
	}
	if w := exportWarning(gufi.Result{Stderr: said}); w != "" {
		t.Errorf("an export's warning: %q", w)
	}
	if w := exportWarning(gufi.Result{Stderr: "en directory \"/ix/payroll\": Permission denied (13)\n" + said, StderrCut: true}); w != "" {
		t.Errorf("an export's warning from a line cut in two: %q", w)
	}
}
