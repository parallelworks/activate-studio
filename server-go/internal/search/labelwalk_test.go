package search

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Files of the label tests: far is the one the search ranks last by name,
// by words and by meaning, among many that match better.
const (
	labelFar   = "logs/it's \"late\" 100% é wildcat-far-from-the-first-of-all-by-its-long-name.md"
	labelOther = "deep/er/wildcat-in-a-folder-of-its-own-with-a-long-name.md"
)

// labelFiles60 is a library of 60 files that match "wildcat" in every way
// and the two that match it least.
func labelFiles60() map[string]passageFile {
	files := map[string]passageFile{}
	for i := 0; i < 60; i++ {
		dir := []string{"logs", "deep", "deep/er"}[i%3]
		files[fmt.Sprintf("%s/wildcat-%02d.md", dir, i)] = passageFile{strings.Repeat("wildcat ", 20) + fmt.Sprintf("seen on day %d.\n", i), []float64{float64(5 + i%30)}}
	}
	long := "The season's notes: " + strings.Repeat("snow, wind and a broken gate by the creek. ", 15) + "One wildcat.\n"
	files[labelFar] = passageFile{long, []float64{80}}
	files[labelOther] = passageFile{long, []float64{85}}
	return files
}

// labelEngine is passagesEngineOf with label stores.
func labelEngine(t *testing.T) *Engine {
	t.Helper()
	e, _ := passagesEngineOf(t, labelFiles60())
	roots := kb.Roots{KBRoot: e.KBRoot, IndexBase: e.IndexBase, GufiIndex: e.GufiIndex}
	e.Tags = &kb.Tags{Roots: roots, Overlay: &kb.Overlay{Roots: roots}, Library: &kb.LibraryLabels{Roots: roots}, Runner: e.Local, GufiAvailable: func() bool { return true }}
	return e
}

func labelScope(t *testing.T, e *Engine, ids ...string) []libraries.Library {
	t.Helper()
	libs, _, err := e.Reg.Scope(context.Background(), ids, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != len(ids) {
		t.Fatalf("scope %v: %v %v", ids, libs, err)
	}
	return libs
}

func setLabel(t *testing.T, e *Engine, l libraries.Library, rel string, labels ...string) {
	t.Helper()
	if _, err := e.Tags.Library.Set(kb.Library{ID: l.ID, IndexRoot: l.IndexRoot}, rel, labels); err != nil {
		t.Fatal(err)
	}
}

// limited is a search held to labels, its files as "library:path", what
// was left out, and its commands.
func limited(e *Engine, libs []libraries.Library, q string, limit int, o ScopeOpts) (found []string, left []libraries.Omission, cmds []string) {
	ctx, done := gufitrace.Start(context.Background(), "search")
	om := &libraries.Omissions{}
	o.Omitted = om
	for _, h := range e.SearchScope(ctx, libs, q, limit, o) {
		found = append(found, h.Library.ID+":"+h.Path)
	}
	slices.Sort(found)
	for _, c := range done() {
		cmds = append(cmds, c.Command)
	}
	return found, om.Items(), cmds
}

// A search held to a label finds every labeled file however low it ranks,
// by its own label or a folder's, here and on another computer, in every
// way of searching; and no other.
func TestASearchHeldToALabelFindsTheLowestRankedFile(t *testing.T) {
	e := labelEngine(t)
	libs := labelScope(t, e, "here", "u-lab")
	for _, l := range libs {
		setLabel(t, e, l, labelFar, "review")
		setLabel(t, e, l, labelOther, "other")
	}
	setLabel(t, e, libs[1], "deep/er", "season")
	both := []string{"here:" + labelFar, "u-lab:" + labelFar}
	for name, c := range map[string]struct {
		q string
		o ScopeOpts
	}{
		"words and names":   {"wildcat", ScopeOpts{}},
		"meaning":           {"wildcat", ScopeOpts{Semantic: true}},
		"meaning alone":     {"bobcat", ScopeOpts{Semantic: true}},
		"passages":          {"wildcat", ScopeOpts{Semantic: true, Passages: 5}},
		"an excluded word":  {"wildcat -day", ScopeOpts{Semantic: true}},
		"name and text":     {"", ScopeOpts{Semantic: true, Refine: &gufi.RefineSpec{Name: "wildcat", Text: "wildcat", Match: "all"}}},
		"refined, either":   {"", ScopeOpts{Semantic: true, Refine: &gufi.RefineSpec{Name: "wildcat", Text: "wildcat", Match: "any"}}},
		"the gufi_vt way":   {"wildcat", ScopeOpts{}},
		"two labels, one's": {"wildcat", ScopeOpts{Labels: []string{"Review ", "nobody's"}}},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "the gufi_vt way" {
				was := e.SearchEngine
				e.SearchEngine = func() string { return "gufi_vt" }
				defer func() { e.SearchEngine = was }()
			}
			if c.o.Labels == nil {
				c.o.Labels = []string{"review"}
			}
			c.o.NameLimit = 5
			got, left, _ := limited(e, libs, c.q, 5, c.o)
			if !slices.Equal(got, both) || len(left) != 0 {
				t.Errorf("found %q, left out %+v", got, left)
			}
			c.o.Labels = nil
			if got, _, _ := limited(e, libs, c.q, 5, c.o); name != "an excluded word" && slices.Contains(got, both[0]) {
				t.Errorf("without the label the file is found too: it does not rank low (%q)", got)
			}
		})
	}
	// A folder's label covers its files, and is that library's own.
	got, left, _ := limited(e, libs, "wildcat", 50, ScopeOpts{Semantic: true, Labels: []string{"season"}})
	if len(got) != 21 || len(left) != 0 || slices.ContainsFunc(got, func(s string) bool { return !strings.HasPrefix(s, "u-lab:deep/er/") }) {
		t.Errorf("a folder's label: %d files %q, left out %+v", len(got), got, left)
	}
	// A label no path has needs no walk.
	if got, left, cmds := limited(e, libs, "wildcat", 5, ScopeOpts{Semantic: true, Labels: []string{"nobody's"}}); len(got)+len(left)+len(cmds) != 0 {
		t.Errorf("a label nothing has: %q %+v, %d commands", got, left, len(cmds))
	}
	// One that can be no label finds nothing: it is no search without one.
	if got, _, _ := limited(e, libs, "wildcat", 5, ScopeOpts{Labels: []string{"!!"}}); len(got) != 0 {
		t.Errorf("a limit that is no label: %q", got)
	}
}

// A walk here starts at the labeled folders, and finds what a walk of the
// whole index finds: also in an index rolled up, and with a label on a
// file at its top, one gone from the index, and a folder in a labeled one.
func TestALimitedWalkFromTheLabeledFoldersFindsTheSame(t *testing.T) {
	e := labelEngine(t)
	libs := labelScope(t, e, "here", "u-lab")
	for _, l := range libs {
		setLabel(t, e, l, "deep", "review")
		setLabel(t, e, l, "deep/er", "review")
		setLabel(t, e, l, labelFar, "review")
		setLabel(t, e, l, "gone/for/good.md", "review")
	}
	o := ScopeOpts{Semantic: true, Labels: []string{"review"}}
	same := func(step string) {
		t.Helper()
		var got [2][]string
		for i, l := range libs {
			// The one on another computer walks its whole index.
			found, left, cmds := limited(e, []libraries.Library{l}, "wildcat", 50, o)
			if len(left) != 0 {
				t.Errorf("%s: left out %+v", step, left)
			}
			for _, f := range found {
				got[i] = append(got[i], strings.TrimPrefix(f, l.ID+":"))
			}
			if here := strings.Contains(strings.Join(cmds, "\n"), filepath.Join(l.IndexRoot, "deep")); i == 0 && !here {
				t.Errorf("%s: the walk here does not start at deep: %q", step, cmds)
			}
		}
		// A walk from the top of an index rolled up has the names of the
		// folders below, not their words, which each folder keeps.
		miss := slices.ContainsFunc(got[1], func(p string) bool { return !slices.Contains(got[0], p) })
		if miss || step != "rolled up" && !slices.Equal(got[0], got[1]) || len(got[0]) < 31 || !slices.Contains(got[0], labelFar) {
			t.Errorf("%s: %d from the folders, %d from the top:\n%q\n%q", step, len(got[0]), len(got[1]), got[0], got[1])
		}
	}
	same("as built")
	if out, err := exec.Command(filepath.Join(realGufi, "gufi_rollup"), libs[0].IndexRoot).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	same("rolled up")
	// A label on a file at the top walks the whole index here too.
	for _, l := range libs {
		setLabel(t, e, l, "ridge-map.txt", "review")
	}
	for _, l := range libs {
		if got, _, _ := limited(e, []libraries.Library{l}, "ridge", 5, ScopeOpts{Labels: o.Labels}); !slices.Equal(got, []string{l.ID + ":ridge-map.txt"}) {
			t.Errorf("a file at the top of %s: %q", l.ID, got)
		}
	}
}

// Where the labels of a library cannot be read, or not within the search's
// time, it is left out and named, never searched without the limit, and
// the others answer.
func TestALibraryWhoseLabelsAreNotReadIsLeftOut(t *testing.T) {
	e := labelEngine(t)
	libs := labelScope(t, e, "kb", "here", "u-lab")
	setLabel(t, e, libs[1], labelFar, "review")
	setLabel(t, e, libs[2], labelFar, "review")
	o := ScopeOpts{Semantic: true, Labels: []string{"review"}}
	check := func(step, out, why string, want ...string) {
		t.Helper()
		got, left, cmds := limited(e, libs, "wildcat", 5, o)
		if !slices.Equal(got, want) {
			t.Errorf("%s: found %q, want %q", step, got, want)
		}
		if len(left) != 1 || left[0].ID != out || left[0].Partial || !strings.Contains(left[0].Reason, why) {
			t.Errorf("%s: left out %+v, want %s: %s", step, left, out, why)
		}
		for _, l := range libs {
			if l.ID == out && strings.Contains(strings.Join(cmds, "\n"), l.IndexRoot+" ") {
				t.Errorf("%s: %s was searched", step, out)
			}
		}
	}
	for _, id := range []string{"here", "u-lab"} {
		f := e.Tags.Library.LabelsFile(id)
		good, _ := os.ReadFile(f)
		other := map[string]string{"here": "u-lab:", "u-lab": "here:"}[id] + labelFar
		os.WriteFile(f, []byte(`{"version": 1, "entr`), 0o644)
		check(id+"'s labels file cut short", id, "its labels could not be read", other)
		if os.Geteuid() != 0 {
			os.WriteFile(f, good, 0o644)
			os.Chmod(f, 0)
			check(id+"'s labels file closed", id, "its labels could not be read", other)
			os.Chmod(f, 0o644)
		}
		os.WriteFile(f, good, 0o644)
	}
	both := []string{"here:" + labelFar, "u-lab:" + labelFar}
	// The main library's: the file of labels kept beside its files, and
	// its index.
	overlay := filepath.Join(e.IndexBase, "tags-overlay.json")
	os.WriteFile(overlay, []byte("{not json"), 0o644)
	e.Tags.Invalidate(context.Background())
	check("the overlay not read", "kb", "its labels could not be read", both...)
	os.Remove(overlay)
	e.Tags.Invalidate(context.Background())
	was := e.Tags.Runner
	e.Tags.Runner, e.Tags.Roots.GufiIndex = gufi.NewRunner(gufi.NewLocal(filepath.Join(e.IndexBase, "no-gufi")), nil, gufi.RunnerOptions{}), filepath.Join(e.IndexBase, "no-index")
	check("its index not read", "kb", "its labels could not be read", both...)
	e.Tags.Runner, e.Tags.Roots.GufiIndex = was, e.GufiIndex
	e.Tags.Invalidate(context.Background())

	// Labels still being read at the time limit.
	hold := make(chan struct{})
	e.Tags.HoldReadsForTests(func() { <-hold })
	o.DeadlineMs = 1500
	check("labels late", "kb", "did not answer within 2 s", both...)
	close(hold)
	e.Tags.HoldReadsForTests(nil)

	// No label store at all: none is searched.
	tags := e.Tags
	e.Tags = nil
	if got, left, _ := limited(e, libs, "wildcat", 5, o); len(got) != 0 || len(left) != 3 {
		t.Errorf("no label store: %q %+v", got, left)
	}
	e.Tags = tags

	// Read for the walk, then not for the second look at the hits.
	om := &libraries.Omissions{}
	hits := e.SearchScope(context.Background(), libs[1:], "wildcat", 5, o)
	os.WriteFile(e.Tags.Library.LabelsFile("here"), []byte("{"), 0o644)
	hits = e.AnnotateOmitting(context.Background(), hits, o.Labels, om, time.Now())
	if len(hits) != 1 || hits[0].Library.ID != "u-lab" || len(om.Items()) != 1 || om.Items()[0].ID != "here" {
		t.Errorf("not read at the second look: %+v, left out %+v", hits, om.Items())
	}
}

// On another computer no file can be sent, so a long list of labeled
// files goes in several walks, each a command that computer takes, and
// together they find what one would.
func TestALongListOfLabeledFilesGoesInSeveralWalks(t *testing.T) {
	e := labelEngine(t)
	libs := labelScope(t, e, "u-lab")
	want := []string{"u-lab:" + labelFar}
	setLabel(t, e, libs[0], labelFar, "review")
	for i := 0; i < 60; i += 2 {
		p := fmt.Sprintf("%s/wildcat-%02d.md", []string{"logs", "deep", "deep/er"}[i%3], i)
		setLabel(t, e, libs[0], p, "review")
		want = append(want, "u-lab:"+p)
	}
	slices.Sort(want)
	line, least := remoteLine, labelPartMin
	t.Cleanup(func() { remoteLine, labelPartMin = line, least })
	remoteLine, labelPartMin = 0, 700
	got, left, cmds := limited(e, libs, "wildcat", 50, ScopeOpts{Semantic: true, Labels: []string{"review"}})
	if !slices.Equal(got, want) || len(left) != 0 {
		t.Errorf("found %d %q, want %d; left out %+v", len(got), got, len(want), left)
	}
	if len(cmds) < 2 {
		t.Errorf("%d walks", len(cmds))
	}
}

// Every path is in one part, and each part is within its size as the
// shell there is given it, whatever the names hold.
func TestLabelPartsKeepToTheirSize(t *testing.T) {
	var paths []string
	for i := 0; i < 20000; i++ {
		paths = append(paths, fmt.Sprintf("open/d%03d/it's \"f%05d\"/report-%05d-%02d.md", i/1000, i/10, i/10, i%10))
	}
	slices.Sort(paths)
	most := 80 * 1024
	parts := labelParts([]gufi.LabeledRoot{{Root: "/data/index/a", Paths: paths[:7]}, {Root: "/data/index/b", Paths: paths[7:]}}, most)
	n := 0
	for _, p := range parts {
		s := &gufi.LabelSet{Roots: p}
		for _, r := range p {
			n += len(r.Paths)
		}
		if got := len(remote.ShellWord(s.Init())); got > most+200 {
			t.Errorf("a part of %d bytes", got)
		}
	}
	if n != len(paths) || len(parts) < 2 || len(parts) > 20 {
		t.Errorf("%d paths of %d in %d parts", n, len(paths), len(parts))
	}
	t.Logf("%d parts", len(parts))
}

// A list too long for the command here, and any on Windows, is read from a
// file made for the walk, gone when it ends; no label or path is in the
// command, which keeps to Windows' limits with everything a search asks.
func TestALongListOfLabeledFilesIsReadFromAFile(t *testing.T) {
	e := labelEngine(t)
	libs := labelScope(t, e, "here")
	setLabel(t, e, libs[0], labelFar, "review")
	dir := t.TempDir()
	walkValuesDirFor = func(string) string { return filepath.Join(dir, "walk") }
	wasLine, wasArg := commandLineMax, argMax
	t.Cleanup(func() { walkValuesDirFor, commandLineMax, argMax = walkValuesDir, wasLine, wasArg })
	o := ScopeOpts{Semantic: true, Passages: 5, Labels: []string{"review"}}
	want := []string{"here:" + labelFar}
	if got, _, cmds := limited(e, libs, "wildcat", 5, o); !slices.Equal(got, want) || len(cmds) != 1 || !strings.Contains(cmds[0], "far-from-the-first") {
		t.Fatalf("in the command: %q %.400q", got, cmds)
	}
	commandLineMax, argMax = 32767, 8000
	got, left, cmds := limited(e, libs, "wildcat", 5, o)
	if !slices.Equal(got, want) || len(left) != 0 || len(cmds) != 1 {
		t.Fatalf("from a file: %q, left out %+v, %d commands", got, left, len(cmds))
	}
	if strings.Contains(cmds[0], "far-from-the-first") || !strings.Contains(cmds[0], "AS studio_l") {
		t.Errorf("the list is in the command: %.600s", cmds[0])
	}
	if ents, err := os.ReadDir(filepath.Join(dir, "walk")); err != nil || len(ents) != 0 {
		t.Errorf("files left after the walk: %v %v", ents, err)
	}
	// Where the file cannot be made, the library is left out.
	os.WriteFile(filepath.Join(dir, "a-file"), nil, 0o600)
	walkValuesDirFor = func(string) string { return filepath.Join(dir, "a-file") }
	if got, left, _ := limited(e, libs, "wildcat", 5, o); len(got) != 0 || len(left) != 1 || left[0].Partial || !strings.Contains(left[0].Reason, "labeled paths") {
		t.Errorf("the file not made: %q, left out %+v", got, left)
	}
}

// As the person: their own reading of the labels alone, in values no
// argument shows, whatever the Studio keeps.
func TestAPersonsLimitedWalkHidesItsLabeledPaths(t *testing.T) {
	var paths []string
	for i := 0; i < 20000; i++ {
		paths = append(paths, fmt.Sprintf("finance/f%05d/memo.md", i))
	}
	lim := gufi.WalkLimits{Names: 5, Paths: 5, Words: 45, WordsPerDir: 15, StudioText: true, DirectEntries: true,
		Labels: &gufi.LabelSet{Roots: []gufi.LabeledRoot{{Root: "/data/index/shared", Paths: paths}}}}
	hidden, vals := gufi.HideValues(gufi.OnePassStages("memo", lim, []string{"/data/index/shared"}, nil, nil))
	for _, a := range hidden {
		if len(a) > 16*1024 || strings.Contains(a, "finance") {
			t.Errorf("an argument of %d bytes: %.200s", len(a), a)
		}
	}
	if b, _ := json.Marshal(vals); !strings.Contains(string(b), "finance/f19999") {
		t.Error("the paths are not among the values")
	}
}

// That walk as gufi_query runs it there, its values read from their file,
// finds the labeled file and no other.
func TestAPersonsLimitedWalkFindsTheLabeledFile(t *testing.T) {
	e := labelEngine(t)
	root := labelScope(t, e, "here")[0].IndexRoot
	lim := gufi.WalkLimits{Names: 5, Paths: 5, Words: 45, WordsPerDir: 15, StudioText: true, DirectEntries: true,
		Labels: &gufi.LabelSet{Roots: []gufi.LabeledRoot{{Root: root, Paths: []string{labelFar}}}}}
	hidden, vals := gufi.HideValues(gufi.OnePassStages("wildcat", lim, []string{root}, nil, nil))
	db, err := hiddenValuesDB(vals)
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "q.db")
	os.WriteFile(f, db, 0o600)
	args := []string{"-n", "2", "-d", Delim}
	for _, a := range hidden {
		args = append(args, strings.ReplaceAll(a, gufi.HiddenPlace, f))
	}
	out, err := exec.Command(filepath.Join(realGufi, "gufi_query"), append(args, root)...).CombinedOutput()
	if err != nil {
		t.Fatalf("gufi_query: %v %s", err, out)
	}
	rows := gufi.WalkRows(string(out), []string{root}, []string{root})
	for _, r := range rows {
		if r.Path != labelFar {
			t.Errorf("found %s", r.Path)
		}
	}
	if len(rows) == 0 {
		t.Errorf("nothing found: %q", out)
	}
}

// A walk here whose folders to start from make its line too long starts
// at the top, and finds the same.
func TestALimitedWalkTooLongForItsFoldersStartsAtTheTop(t *testing.T) {
	e := labelEngine(t)
	l := labelScope(t, e, "here")
	setLabel(t, e, l[0], "deep/er", "review")
	setLabel(t, e, l[0], labelFar, "review")
	o := ScopeOpts{Semantic: true, Labels: []string{"review"}}
	dir, wasLine := t.TempDir(), commandLineMax
	walkValuesDirFor = func(string) string { return dir }
	t.Cleanup(func() { commandLineMax, walkValuesDirFor = wasLine, walkValuesDir })
	commandLineMax = 32767
	want, left, cmds := limited(e, l, "wildcat", 50, o)
	starts := filepath.Join(l[0].IndexRoot, "deep/er")
	if len(want) < 20 || len(left) != 0 || len(cmds) != 1 || !strings.Contains(cmds[0], starts) {
		t.Fatalf("from its folders: %d found, left out %+v, %.300q", len(want), left, cmds)
	}
	argv := 0
	for commandLineMax = 32000; commandLineMax > 4000; commandLineMax -= 20 {
		got, left, cmds := limited(e, l, "wildcat", 50, o)
		if !slices.Equal(got, want) || len(left) != 0 {
			t.Fatalf("a line of %d: %d found, left out %+v", commandLineMax, len(got), left)
		}
		if argv++; !strings.Contains(strings.Join(cmds, "\n"), starts) {
			return
		}
	}
	t.Errorf("%d walks, none from the top", argv)
}

// The statement -I makes for labeled paths holds them as data: quotes end
// no literal, and a name that is not UTF-8 is a literal of its own.
func TestLabeledPathsAreData(t *testing.T) {
	s := (&gufi.LabelSet{Roots: []gufi.LabeledRoot{{Root: "/ix/o'neil", Paths: []string{"", "a'); DROP TABLE t; --", "b\xff/c.md"}}}}).Init()
	rest := regexp.MustCompile(`'(?:[^']|'')*'`).ReplaceAllString(s, "?")
	if strings.Contains(rest, "DROP") || strings.Contains(rest, "'") || strings.Count(rest, ";") != 3 {
		t.Errorf("%s\n%s", rest, s)
	}
}
