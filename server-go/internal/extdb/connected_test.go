package extdb

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// An index the Studio only reads, built in GUFI's common external database
// format by other tools: each folder's ext_assets, ext_bm25 and ext_vectors
// in its shards, and no words, gchunks, gvec or gvecmodel in any db.db.

var connectedFiles = map[string]string{"heron.txt": "the heron colony nests by the river", "kestrel.txt": "kestrel survey of the moor", "sub/budget.txt": "budget for the river observatory"}
var connectedVecs = map[string]int{"heron.txt": 3, "sub/budget.txt": 7}

// extOnlyTree is such an index, with its vectors named for the Studio's
// model: a Studio tree whose tables were moved into the shards and dropped.
func extOnlyTree(t *testing.T, bin string) string {
	t.Helper()
	src, tree := studioTree(t, bin, connectedFiles, nil, connectedVecs)
	nameModel(t, bin, tree)
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true}); err != nil {
		t.Fatal(err)
	}
	if left := standInLeft(t, bin, tree); left != "" {
		t.Fatalf("the stand-in keeps the Studio's tables: %s", left)
	}
	return tree
}

func nameModel(t *testing.T, bin, tree string) {
	t.Helper()
	filepath.Walk(tree, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Name() == "db.db" {
			exec.Command(filepath.Join(bin, "gufi_sqlite3"), p, "UPDATE gvecmodel SET model = '"+search.ONNXModelID+"';").Run()
		}
		return nil
	})
}

// standInLeft lists the Studio's text and vector tables in the tree's
// db.db files, and checks each folder's shards hold GUFI's tables.
func standInLeft(t *testing.T, bin, tree string) string {
	t.Helper()
	var left []string
	filepath.Walk(tree, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		tables, _ := exec.Command(filepath.Join(bin, "gufi_sqlite3"), p, "SELECT group_concat(name, ' ') FROM sqlite_master WHERE type = 'table' AND name IN ('words', 'gchunks', 'gvec', 'gvecmodel', 'ext_assets', 'ext_bm25', 'ext_vectors');").Output()
		switch {
		case info.Name() == "db.db":
			if s := strings.TrimSpace(string(tables)); s != "" {
				left = append(left, p+": "+s)
			}
		case strings.HasPrefix(info.Name(), "ext_"):
			if s := strings.TrimSpace(string(tables)); !strings.Contains(s, "ext_assets") || !strings.Contains(s, "ext_bm25") {
				left = append(left, p+" lacks GUFI's tables: "+s)
			}
		}
		return nil
	})
	return strings.Join(left, "; ")
}

// localEngine is the Studio's search over an index on this computer that
// it only reads (a library added by its index folder).
func localEngine(t *testing.T, bin string, defs ...libraries.Def) (*search.Engine, *libraries.Registry) {
	t.Helper()
	dir := t.TempDir()
	ix, kb := filepath.Join(dir, "ix"), filepath.Join(dir, "kb")
	os.MkdirAll(filepath.Join(ix, "gufi", "kb"), 0o755)
	os.MkdirAll(kb, 0o755)
	b, _ := json.Marshal(defs)
	os.WriteFile(filepath.Join(ix, "libraries.json"), b, 0o644)
	getenv := func(string) string { return "" }
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{Concurrency: 2, Threads: 2})
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"), GufiBin: bin, Getenv: getenv, Runner: local})
	e := &search.Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, GufiBin: bin, GufiIndex: filepath.Join(ix, "gufi", "kb"),
		KBRoot: kb, IndexBase: ix, Getenv: getenv, Local: local, Embed: oneVector{7}}
	return e, reg
}

// probed is the library after its probe and count, as a search scopes it.
func probed(t *testing.T, reg *libraries.Registry, id, tree string) libraries.Library {
	t.Helper()
	if _, err := reg.Probe(context.Background(), tree); err != nil {
		t.Fatal(err)
	}
	reg.CountedForTests()
	libs, _, err := reg.Scope(context.Background(), []string{id}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 1 {
		t.Fatalf("scope: %v %v", libs, err)
	}
	return libs[0]
}

var studioTableRe = regexp.MustCompile(`\b(words|wordf|gvec|gchunks|gvecmodel)\b`)
var noSuchTable = regexp.MustCompile(`(?i)no such table`)

// traced runs f under a trace and returns the GUFI commands it ran, and
// fails where any sent a statement to the Studio's own tables or met a
// missing table.
func traced(t *testing.T, what string, f func(ctx context.Context)) []gufitrace.Command {
	t.Helper()
	ctx, cmds := gufitrace.Start(context.Background(), "search")
	f(ctx)
	list := cmds()
	if len(list) == 0 {
		t.Fatalf("%s: no GUFI command was traced", what)
	}
	for _, c := range list {
		if m := studioTableRe.FindString(c.Command); m != "" {
			t.Errorf("%s: a statement reads %s: %s", what, m, c.Command)
		}
		if c.Expected > 0 || (c.Stderr != nil && noSuchTable.MatchString(*c.Stderr)) {
			t.Errorf("%s: missing tables (%d expected, %s): %s", what, c.Expected, c.ExpectedExample, deref(c.Stderr))
		}
	}
	return list
}

// searchesAsBefore checks words, words in two folders, and meaning, each
// file once, with nothing sent to the Studio's tables.
func searchesAsBefore(t *testing.T, e *search.Engine, libs []libraries.Library) {
	t.Helper()
	var words, river, meaning []string
	traced(t, "words", func(ctx context.Context) {
		words = hitsOf(e.SearchScope(ctx, libs, "kestrel", 10, search.ScopeOpts{DeadlineMs: -1}))
	})
	if strings.Join(words, "|") != "kestrel.txt fts,name" {
		t.Errorf("words: %v", words)
	}
	traced(t, "words in two folders", func(ctx context.Context) {
		river = hitsOf(e.SearchScope(ctx, libs, "river", 10, search.ScopeOpts{DeadlineMs: -1}))
	})
	sort.Strings(river)
	if strings.Join(river, "|") != "budget.txt fts|heron.txt fts" {
		t.Errorf("words in two folders: %v", river)
	}
	traced(t, "meaning", func(ctx context.Context) {
		meaning = hitsOf(e.SearchScope(ctx, libs, "observatory", 10, search.ScopeOpts{Semantic: true, DeadlineMs: -1}))
	})
	if len(meaning) == 0 || meaning[0] != "budget.txt fts,vector" {
		t.Errorf("meaning: %v", meaning)
	}
	seen := map[string]int{}
	for _, h := range meaning {
		seen[strings.Fields(h)[0]]++
	}
	for n, k := range seen {
		if k != 1 {
			t.Errorf("%s %d times: %v", n, k, meaning)
		}
	}
	// Meaning not asked for: no vector statement at all.
	cmds := traced(t, "words alone", func(ctx context.Context) {
		e.SearchScope(ctx, libs, "observatory", 10, search.ScopeOpts{DeadlineMs: -1})
	})
	for _, c := range cmds {
		if strings.Contains(c.Command, "ext_vectors") || strings.Contains(c.Command, "vec_distance") {
			t.Errorf("a search without meaning reads vectors: %s", c.Command)
		}
	}
}

// queriesText runs the Query page's text condition on one library.
func queriesText(t *testing.T, e *search.Engine, id, word string) []string {
	t.Helper()
	var got []string
	traced(t, "query page", func(ctx context.Context) {
		body := `{"library":"` + id + `","builder":{"source":"files","filters":[{"field":"text","op":"match","value":"` + word + `"}],"groupBy":"none","sort":"name","dir":"asc","limit":10}}`
		r, err := e.QueryScope(ctx, []byte(body), libraries.ViewerOf(""), "kb")
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		for _, row := range r.Rows {
			got = append(got, filepath.Base(row[0]))
		}
	})
	sort.Strings(got)
	return got
}

// A local index in GUFI's format alone: its probe marks text and vectors
// as the shards' alone, and search by words and by meaning, the Query
// page's text condition and a file's indexed text read the shards, with no
// statement to the Studio's tables and no missing table in the walk.
func TestConnectedExtOnlyIndexHere(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	tree := extOnlyTree(t, bin)
	e, reg := localEngine(t, bin, libraries.Def{ID: "papers", Label: "Papers", IndexRoot: tree})
	l := probed(t, reg, "papers", tree)
	if !l.ExtText || !l.ExtVectorsOnly || !l.Caps.FullText || !l.Caps.ExtVectors || l.Caps.Vectors {
		t.Fatalf("library %+v", l)
	}
	searchesAsBefore(t, e, []libraries.Library{l})
	if got := queriesText(t, e, "papers", "river"); strings.Join(got, " ") != "budget.txt heron.txt" {
		t.Errorf("query page: %v", got)
	}
	traced(t, "indexed text", func(ctx context.Context) {
		if it := e.IndexedTextState(ctx, tree, "sub", "budget.txt"); it.State != "text" || !strings.Contains(it.Text, "observatory") {
			t.Errorf("indexed text: %+v", it)
		}
	})
}

// The same index on another system, connected over ssh (a bash here
// stands in for the session), as its connection test records it
// (UserDef.ExtFound): the same answers, and nothing sent to the Studio's
// tables there.
func TestConnectedExtOnlyIndexOverSSH(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	tree := extOnlyTree(t, bin)
	no := false
	e, libs := remoteEngineFor(t, bin, tree, func(d *libraries.UserDef) {
		d.FullText, d.Vectors, d.Ext = &no, &no, nil
		d.ExtFound = &libraries.ExtFound{Text: true, Vectors: true}
	}, 7)
	l := libs[0]
	if !l.ExtText || !l.ExtVectorsOnly || !l.Caps.FullText || !l.Caps.ExtVectors {
		t.Fatalf("library %+v", l)
	}
	searchesAsBefore(t, e, libs)
	if got := queriesText(t, e, l.ID, "river"); strings.Join(got, " ") != "budget.txt heron.txt" {
		t.Errorf("query page: %v", got)
	}
}

// A library whose meaning search is off sends no vector statement, to the
// shards or to gvec, even when a search asks for meaning.
func TestExtOnlyMeaningOffSendsNoVectors(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	tree := extOnlyTree(t, bin)
	e, reg := localEngine(t, bin, libraries.Def{ID: "papers", Label: "Papers", IndexRoot: tree, Build: &libraries.LocalBuild{IndexDir: filepath.Dir(tree), State: "ready"}})
	if err := reg.Settings().Save("papers", map[string]any{"meaning": "off"}); err != nil {
		t.Fatal(err)
	}
	l := probed(t, reg, "papers", tree)
	if l.Meaning != "off" || !l.ExtText {
		t.Fatalf("library %+v", l)
	}
	var hits []string
	cmds := traced(t, "meaning off", func(ctx context.Context) {
		hits = hitsOf(e.SearchScope(ctx, []libraries.Library{l}, "observatory", 10, search.ScopeOpts{Semantic: true, DeadlineMs: -1}))
	})
	for _, c := range cmds {
		if strings.Contains(c.Command, "ext_vectors") || strings.Contains(c.Command, "vec_distance") || strings.Contains(c.Command, "gvec") {
			t.Errorf("meaning off reads vectors: %s", c.Command)
		}
	}
	if strings.Join(hits, "|") != "budget.txt fts" {
		t.Errorf("words still found: %v", hits)
	}
}

// A tree whose folders mix both formats (the top folder in GUFI's, a
// subfolder still with the Studio's words and gvec) is not marked as the
// shards' alone: on a GUFI with --internal-copy (0.8.1 and later) the walk
// reads the Studio's tables only in the folders that have them, so every
// file is found once and no statement meets a missing table. An older
// GUFI reads them in -E, where the folders without them fail that
// statement alone, with the same answers.
func TestMixedTreeReadsBothQuietly(t *testing.T) {
	bin := convertBin(t)
	help, _ := exec.Command(filepath.Join(bin, "gufi_query"), "-h").CombinedOutput()
	guarded := strings.Contains(string(help), "--internal-copy")
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	src, tree := studioTree(t, bin, connectedFiles, nil, connectedVecs)
	nameModel(t, bin, tree)
	// The subfolder keeps the Studio's format: set it aside while the rest
	// is converted, then put it back.
	keep := filepath.Join(t.TempDir(), "sub")
	if err := os.Rename(filepath.Join(tree, "sub"), keep); err != nil {
		t.Fatal(err)
	}
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(keep, filepath.Join(tree, "sub")); err != nil {
		t.Fatal(err)
	}
	e, reg := localEngine(t, bin, libraries.Def{ID: "papers", Label: "Papers", IndexRoot: tree})
	l := probed(t, reg, "papers", tree)
	if l.ExtText || l.ExtVectorsOnly || !l.Caps.ExtText || !l.Caps.ExtVectors || !l.Caps.FullText {
		t.Fatalf("a mixed tree is not the shards' alone: %+v", l)
	}
	run := func(what, q string, semantic bool) []string {
		ctx, cmds := gufitrace.Start(context.Background(), "search")
		hits := hitsOf(e.SearchScope(ctx, []libraries.Library{l}, q, 10, search.ScopeOpts{Semantic: semantic, DeadlineMs: -1}))
		list := cmds()
		for _, c := range list {
			if guarded && (c.Expected > 0 || (c.Stderr != nil && noSuchTable.MatchString(*c.Stderr))) {
				t.Errorf("%s: a statement met a missing table: %s", what, c.ExpectedExample)
			}
			if guarded && !strings.Contains(c.Command, "--internal-copy") {
				t.Errorf("%s: the Studio's tables are read unguarded: %s", what, c.Command)
			}
		}
		if last := list[len(list)-1]; !guarded && strings.Contains(last.Command, "--internal-copy") {
			t.Errorf("%s: an older GUFI is not walked again without --internal-copy: %s", what, last.Command)
		}
		sort.Strings(hits)
		return hits
	}
	if got := run("words", "river", false); strings.Join(got, "|") != "budget.txt fts|heron.txt fts" {
		t.Errorf("words in both formats: %v", got)
	}
	got := run("meaning", "observatory", true)
	if strings.Join(got, "|") != "budget.txt fts,vector" && !strings.HasPrefix(strings.Join(got, "|"), "budget.txt fts,vector|") {
		t.Errorf("meaning from gvec in the subfolder: %v", got)
	}

	// The Query page's text condition reads the shards in every folder and
	// the words where a folder has them: on 0.8.1 through --internal-copy;
	// an older GUFI is asked again without it, the shards' text alone.
	ctx, cmds := gufitrace.Start(context.Background(), "search")
	body := `{"library":"papers","builder":{"source":"files","filters":[{"field":"text","op":"match","value":"river"}],"groupBy":"none","sort":"name","dir":"asc","limit":10}}`
	r, err := e.QueryScope(ctx, []byte(body), libraries.ViewerOf(""), "kb")
	if err != nil {
		t.Fatalf("query page: %v", err)
	}
	var rows []string
	for _, row := range r.Rows {
		rows = append(rows, filepath.Base(row[0]))
	}
	sort.Strings(rows)
	want := "budget.txt|heron.txt"
	if !guarded {
		// budget.txt is in the subfolder, in the Studio's words alone.
		want = "heron.txt"
	}
	if strings.Join(rows, "|") != want {
		t.Errorf("query page on a mixed tree: %v, want %s", rows, want)
	}
	for _, c := range cmds() {
		if guarded && (c.Expected > 0 || (c.Stderr != nil && noSuchTable.MatchString(*c.Stderr))) {
			t.Errorf("query page: a statement met a missing table: %s", c.ExpectedExample)
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// An index on another system whose whole-tree count ran long at its
// connection test (ExtFound.Partial), here with nothing found in its top
// levels: it is read both ways until counted, so words and meaning in its
// shards are found at once, and the Query page's text condition reads the
// shards too.
func TestConnectedIndexStillCountingOverSSH(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	tree := extOnlyTree(t, bin)
	no := false
	e, libs := remoteEngineFor(t, bin, tree, func(d *libraries.UserDef) {
		d.FullText, d.Vectors, d.Ext = &no, nil, nil
		d.ExtFound = &libraries.ExtFound{Partial: true}
	}, 7)
	l := libs[0]
	if !l.ExtCounting || l.ExtText || l.ExtVectorsOnly || e.Reg.Lacks(l, "fullText") || e.Reg.Lacks(l, "vectors") || !e.Reg.WordsSearched(l) || !e.Reg.MeaningSearched(l) {
		t.Fatalf("still counting, never lacking: %+v", l)
	}
	ctx := context.Background()
	words := hitsOf(e.SearchScope(ctx, libs, "kestrel", 10, search.ScopeOpts{DeadlineMs: -1}))
	if strings.Join(words, "|") != "kestrel.txt fts,name" {
		t.Errorf("words: %v", words)
	}
	meaning := hitsOf(e.SearchScope(ctx, libs, "observatory", 10, search.ScopeOpts{Semantic: true, DeadlineMs: -1}))
	if len(meaning) == 0 || meaning[0] != "budget.txt fts,vector" {
		t.Errorf("meaning: %v", meaning)
	}
	// On a GUFI without --internal-copy, the Query page is asked again
	// without it there, and reads the shards.
	r, err := e.QueryScope(ctx, []byte(`{"library":"`+l.ID+`","builder":{"source":"files","filters":[{"field":"text","op":"match","value":"river"}],"groupBy":"none","sort":"name","dir":"asc","limit":10}}`), libraries.ViewerOf(""), "kb")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range r.Rows {
		got = append(got, filepath.Base(row[0]))
	}
	sort.Strings(got)
	if strings.Join(got, " ") != "budget.txt heron.txt" {
		t.Errorf("query page: %v", got)
	}
	if it := e.IndexedTextState(ctx, libraries.RemoteRootOf("single", l.ID), "sub", "budget.txt"); it.State != "text" || !strings.Contains(it.Text, "observatory") {
		t.Errorf("indexed text: %+v", it)
	}
}

// An index here in GUFI's format alone whose count of the whole tree runs
// long: until it is counted it is read both ways and never taken to have no
// text, also where the folders sampled hold none; once counted, text kept
// below them is found, and the tree is read from its shards alone.
func TestLocalIndexCountedLongIsNeverTextless(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	words := func(e *search.Engine, l libraries.Library, q string) string {
		return strings.Join(hitsOf(e.SearchScope(context.Background(), []libraries.Library{l}, q, 10, search.ScopeOpts{DeadlineMs: -1})), "|")
	}

	// Text in the folders sampled, count too long.
	tree := extOnlyTree(t, bin)
	restore := libraries.SetCountForTests(time.Millisecond)
	e, reg := localEngine(t, bin, libraries.Def{ID: "papers", Label: "Papers", IndexRoot: tree})
	l := probed(t, reg, "papers", tree)
	if l.ExtText || !l.Caps.FullText || !l.Caps.ExtText || reg.Lacks(l, "fullText") || reg.Lacks(l, "vectors") {
		t.Errorf("not counted: read both ways, %+v", l)
	}
	if got := words(e, l, "kestrel"); got != "kestrel.txt fts,name" {
		t.Errorf("words while not counted: %v", got)
	}

	// No text in the twelve folders sampled: the top folder's shard is
	// gone, and twelve folders of names come before the one with text.
	deep := extOnlyTree(t, bin)
	shards, _ := filepath.Glob(filepath.Join(deep, "ext_*.db"))
	for _, s := range shards {
		os.Remove(s)
	}
	top, _ := os.ReadFile(filepath.Join(deep, "db.db"))
	for i := 0; i < 12; i++ {
		d := filepath.Join(deep, fmt.Sprintf("a%02d", i))
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "db.db"), top, 0o644)
	}
	e, reg = localEngine(t, bin, libraries.Def{ID: "deep", Label: "Deep", IndexRoot: deep})
	l = probed(t, reg, "deep", deep)
	if l.Caps.ExtText || reg.Lacks(l, "fullText") || !reg.WordsSearched(l) {
		t.Errorf("nothing sampled, not counted: never textless, %+v", l)
	}
	if got := words(e, l, "observatory"); got != "budget.txt fts" {
		t.Errorf("words below the sample while not counted: %v", got)
	}
	restore()

	// Counted: the text below the sample is found, in the shards alone.
	e, reg = localEngine(t, bin, libraries.Def{ID: "deep", Label: "Deep", IndexRoot: deep})
	l = probed(t, reg, "deep", deep)
	if !l.ExtText || !l.Caps.FullText || reg.Lacks(l, "fullText") {
		t.Errorf("counted: text in the shards alone, %+v", l)
	}
	if got := words(e, l, "observatory"); got != "budget.txt fts" {
		t.Errorf("words once counted: %v", got)
	}
}
