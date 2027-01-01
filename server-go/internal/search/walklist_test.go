package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A search walks only the index folders that hold entries once the folder
// cache knows them all, and finds what the whole walk finds: before the
// cache is filled, after a folder gains an entry or a new folder appears
// (each walked whole until the cache reads it), and on a rolled-up index.
func TestSearchWalksOnlyFoldersWithEntries(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skipf("no gufi_dir2index in %s", bin)
	}
	every := fillEvery
	fillEvery = 0
	t.Cleanup(func() { fillEvery = every })
	dir := t.TempDir()
	kbRoot, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	put := func(rel, text string) {
		p := filepath.Join(kbRoot, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("t/a.txt", "quokka zebra field notes")
	put("n/zebra.dat", "\x00\x01\x02")
	put("n/deeper/zebra-two.dat", "\x00\x01")
	put("only/sub/b.txt", "zebra crossing notes")
	os.MkdirAll(filepath.Join(kbRoot, "empty", "inner"), 0o755)
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kbRoot, filepath.Join(ix, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root := filepath.Join(ix, "gufi", "kb")
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: kbRoot, Index: root, Cache: filepath.Join(dir, "extract"), Jobs: 1}); err != nil {
		t.Fatal(err)
	}

	engine := func(list bool) (*Engine, []libraries.Library) {
		local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
		getenv := func(string) string { return "" }
		reg := libraries.New(libraries.Options{KBRoot: kbRoot, IndexBase: ix, GufiIndex: root, GufiBin: bin, Getenv: getenv, Runner: local})
		e := &Engine{Reg: reg, GufiBin: bin, GufiIndex: root, KBRoot: kbRoot, IndexBase: ix, Getenv: getenv, Local: local,
			Tags: &kb.Tags{Roots: kb.Roots{GufiIndex: root}, Runner: local}}
		if !list {
			e.walkLists.unlisted.set(root, time.Now())
		}
		libs, _, err := reg.Scope(context.Background(), []string{"kb"}, libraries.ViewerOf(""), "kb")
		if err != nil || len(libs) != 1 {
			t.Fatalf("scope: %v %v", libs, err)
		}
		return e, libs
	}
	e, libs := engine(true)
	// run gives the searches' answers and, for each search, whether its walk
	// went over a path list.
	run := func(e *Engine, libs []libraries.Library) (answer string, listed []bool) {
		var out []any
		for _, q := range []string{"zebra", "quokka", "notes", "inner", "late"} {
			ctx, done := gufitrace.Start(context.Background(), "search")
			out = append(out, e.SearchScope(ctx, libs, q, 20, ScopeOpts{Omitted: &libraries.Omissions{}}))
			list := false
			for _, c := range done() {
				if c.Failed != "" || (c.Stderr != nil && *c.Stderr != "") {
					t.Errorf("%s: failed %q, stderr %v", c.Command, c.Failed, c.Stderr)
				}
				if strings.Contains(c.Command, "--path-list /dev/stdin") {
					list = true
					if strings.Contains(c.Command, "WHERE EXISTS (SELECT 1 FROM walk_files)") {
						t.Errorf("a walk over a path list keeps the files gate: %s", c.Command)
					}
				}
			}
			listed = append(listed, list)
		}
		e.walkLists.bg.Wait()
		b, _ := json.Marshal(out)
		return string(b), listed
	}
	// The first search after a change walks the whole tree and reads the
	// changed folders behind it, so later ones may already be listed.
	const (
		whole      = "whole"
		wholeFirst = "whole first"
		listedAll  = "listed"
	)
	check := func(step, want string) string {
		t.Helper()
		got, listed := run(e, libs)
		fresh, flibs := engine(false)
		ref, _ := run(fresh, flibs)
		if got != ref {
			t.Errorf("%s:\n got %s\nwant %s", step, got, ref)
		}
		ok := true
		switch want {
		case whole:
			ok = !slices.Contains(listed, true)
		case wholeFirst:
			ok = !listed[0]
		case listedAll:
			ok = !slices.Contains(listed, false)
		}
		if !ok {
			t.Errorf("%s: walks over a path list %v, want %s", step, listed, want)
		}
		return got
	}

	check("first search, cache empty", wholeFirst)
	got := check("cache filled", listedAll)
	for _, f := range []string{"a.txt", "zebra.dat", "zebra-two.dat", "b.txt"} {
		if !strings.Contains(got, f) {
			t.Errorf("%s not found: %s", f, got)
		}
	}
	dirs, fill, ok := e.Tags.FoldersWithEntries(root, nil)
	var rels []string
	for _, d := range dirs {
		r, _ := filepath.Rel(root, d)
		rels = append(rels, r)
	}
	if !ok || fill || !slices.Equal(rels, []string{"n", "n/deeper", "only/sub", "t"}) {
		t.Fatalf("folders with entries %v (fill %v, ok %v), want n, n/deeper, only/sub, t", rels, fill, ok)
	}

	// An empty folder gains an entry: walked whole at once, then listed.
	h, err := sql.Open("sqlite", filepath.Join(root, "empty", "inner", "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec("ATTACH ? AS o; INSERT INTO entries SELECT * FROM o.entries WHERE name = 'zebra.dat'; UPDATE entries SET name = 'zebra-late.dat'; DETACH o;",
		filepath.Join(root, "n", "db.db")); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if got := check("an empty folder gains an entry", wholeFirst); !strings.Contains(got, "zebra-late.dat") {
		t.Errorf("the new entry is not found: %s", got)
	}
	check("after it is read", listedAll)

	// A new index folder: walked whole at once, then listed.
	b, err := os.ReadFile(filepath.Join(root, "n", "deeper", "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "n", "fresh"), 0o755)
	if err := os.WriteFile(filepath.Join(root, "n", "fresh", "db.db"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := check("a new folder", wholeFirst); !strings.Contains(got, "n/fresh/zebra-two.dat") {
		t.Errorf("the new folder's entry is not found: %s", got)
	}
	check("after it is read", listedAll)

	if _, err := os.Stat(filepath.Join(bin, "gufi_rollup")); err != nil {
		t.Logf("no gufi_rollup in %s", bin)
		return
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	check("rolled up", whole)
	check("rolled up, again", whole)
}

// A search finds the text of an index's external databases (a shard in
// GUFI's common schema) after the folder cache fills as before it, as the
// whole walk does: GUFI attaches them only while it lists a folder's
// subfolders, which a walk over a path list at --max-level 0 never does.
func TestSearchFindsExternalTextAfterTheCacheFills(t *testing.T) {
	t.Run("default pattern", func(t *testing.T) { externalTextAfterTheCacheFills(t, "ext_all.db", true) })
	// GUFI's PCRE2 reads bytes: é, two bytes in UTF-8, is two characters to .{2}.
	t.Run("a pattern over bytes", func(t *testing.T) {
		t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_.{2}\.db$`)
		externalTextAfterTheCacheFills(t, "ext_é.db", true)
	})
	// Patterns Go may read otherwise take no list. Without case, PCRE2
	// folds ASCII letters alone: [^\xc3] takes あ's first byte, E3, which
	// Go's folding turns away.
	t.Run("a pattern without case", func(t *testing.T) {
		t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `(?i)^ext_[^\xc3]..\.db$`)
		externalTextAfterTheCacheFills(t, "ext_あ.db", false)
	})
	t.Run("a negated class", func(t *testing.T) {
		t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_[^.]+\.db$`)
		externalTextAfterTheCacheFills(t, "ext_all.db", false)
	})
}

// listed is whether the walk takes a path list once the cache fills, on
// a tree with no database the pattern matches.
func externalTextAfterTheCacheFills(t *testing.T, shard string, listed bool) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	for _, tool := range []string{"gufi_dir2index", gufi.ToolQuery, gufi.ToolSQLite3} {
		if _, err := os.Stat(filepath.Join(bin, tool)); err != nil {
			t.Skipf("no %s in %s", tool, bin)
		}
	}
	every := fillEvery
	fillEvery = 0
	t.Cleanup(func() { fillEvery = every })
	dir := t.TempDir()
	kbRoot, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	for rel, text := range map[string]string{"t/a.txt": "quokka field notes", "x/slides.bin": "\x00\x01\x02"} {
		p := filepath.Join(kbRoot, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kbRoot, filepath.Join(ix, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root := filepath.Join(ix, "gufi", "kb")
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: kbRoot, Index: root, Cache: filepath.Join(dir, "extract"), Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	local := gufi.NewLocal(bin)
	sqlite := func(args ...string) string {
		t.Helper()
		res, err := local.Exec(t.Context(), gufi.Command{Tool: gufi.ToolSQLite3, Args: args})
		if err != nil || res.Stderr != "" {
			t.Fatalf("gufi_sqlite3 %v: %v %s", args, err, res.Stderr)
		}
		return string(res.Stdout)
	}
	row := gufi.ParseRows(sqlite("-d", "x", filepath.Join(root, "x", "db.db"), "SELECT inode, mtime FROM entries WHERE name = 'slides.bin';"), 2)
	if len(row) != 1 {
		t.Fatalf("slides.bin not in the index: %v", row)
	}
	sqlite(filepath.Join(root, "x", shard),
		"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, "+
			"chunk_sequence UNINDEXED, start_position UNINDEXED, end_position UNINDEXED, page_start UNINDEXED, page_end UNINDEXED, audio_start_sec UNINDEXED, "+
			"video_start_sec UNINDEXED, video_end_sec UNINDEXED, content);",
		fmt.Sprintf("INSERT INTO ext_bm25 VALUES (%s, %s, '', 'u', 'a', 0, 0, 20, 0, 0, NULL, NULL, NULL, 'wombat lecture notes');", row[0][0], row[0][1]))

	engine := func(list bool) (*Engine, []libraries.Library) {
		runner := gufi.NewRunner(local, nil, gufi.RunnerOptions{})
		getenv := func(string) string { return "" }
		reg := libraries.New(libraries.Options{KBRoot: kbRoot, IndexBase: ix, GufiIndex: root, GufiBin: bin, Getenv: getenv, Runner: runner})
		e := &Engine{Reg: reg, GufiBin: bin, GufiIndex: root, KBRoot: kbRoot, IndexBase: ix, Getenv: getenv, Local: runner,
			Tags: &kb.Tags{Roots: kb.Roots{GufiIndex: root}, Runner: runner}}
		if !list {
			e.walkLists.unlisted.set(root, time.Now())
		}
		libs, _, err := reg.Scope(context.Background(), []string{"kb"}, libraries.ViewerOf(""), "kb")
		if err != nil || len(libs) != 1 {
			t.Fatalf("scope: %v %v", libs, err)
		}
		return e, libs
	}
	search := func(e *Engine, libs []libraries.Library) (string, []string) {
		var out []any
		var cmds []string
		for _, q := range []string{"wombat", "notes", "quokka"} {
			ctx, done := gufitrace.Start(context.Background(), "search")
			out = append(out, e.SearchScope(ctx, libs, q, 20, ScopeOpts{Omitted: &libraries.Omissions{}}))
			for _, c := range done() {
				cmds = append(cmds, c.Command)
			}
		}
		e.walkLists.bg.Wait()
		b, _ := json.Marshal(out)
		return string(b), cmds
	}
	whole, _ := search(engine(false))
	if !strings.Contains(whole, "x/slides.bin") {
		t.Fatalf("the whole walk does not find the external text: %s", whole)
	}
	e, libs := engine(true)
	var walks []string
	for _, step := range []string{"cache empty", "cache filled", "cache filled, again"} {
		got, cmds := search(e, libs)
		if got != whole {
			t.Errorf("%s:\n got %s\nwant %s\nwalks:\n%s", step, got, whole, strings.Join(cmds, "\n"))
		}
		walks = append(walks, cmds...)
	}
	pathList := func(c string) bool { return strings.Contains(c, "--path-list /dev/stdin") }
	if slices.ContainsFunc(walks, pathList) {
		t.Errorf("a walk over a folder with a shard took a path list:\n%s", strings.Join(walks, "\n"))
	}

	// Without a database the pattern matches, the walk takes the list once
	// the cache fills, if Go reads the pattern as PCRE2 does.
	if err := os.Rename(filepath.Join(root, "x", shard), filepath.Join(root, "x", "shard.bin")); err != nil {
		t.Fatal(err)
	}
	whole, _ = search(engine(false))
	e, libs = engine(true)
	took := false
	for _, step := range []string{"no shard, cache empty", "no shard, cache filled"} {
		got, cmds := search(e, libs)
		if got != whole {
			t.Errorf("%s:\n got %s\nwant %s\nwalks:\n%s", step, got, whole, strings.Join(cmds, "\n"))
		}
		took = slices.ContainsFunc(cmds, pathList)
	}
	if took != listed {
		t.Errorf("once the cache filled, a walk took a path list: %v, want %v", took, listed)
	}
}

// externalMatch takes the patterns Go provably reads as GUFI's PCRE2 does,
// a byte to a character, and no other.
func TestExternalMatchReadsTheStagesPatterns(t *testing.T) {
	m, ok := externalMatch([]string{"-E", "SELECT 1;", "--external-copy", `\.db$`, "SELECT 2;", "--external-copy", `\.db$`, "SELECT 3;", "--external-copy", `^shard`, "SELECT 4;"})
	if !ok || m == nil {
		t.Fatalf("no matcher (ok %v)", ok)
	}
	for name, want := range map[string]bool{"a.db": true, "shard.bin": true, "db.db-wal": false, "a.dbx": false, "a.dbx\n": true, "a\vb": true, "a\x7fb": true} {
		if m(name) != want {
			t.Errorf("%q matched %v, want %v", name, !want, want)
		}
	}
	if m, ok := externalMatch([]string{"-E", "SELECT 1;"}); !ok || m != nil {
		t.Errorf("no --external-copy: ok %v, matcher %v", ok, m != nil)
	}
	m, ok = externalMatch([]string{"--external-copy", `^ext_.{2}\.db$`, "SELECT 1;", "--external-copy", "^é[ab]?\\.txt$", "SELECT 2;"})
	if !ok || m == nil {
		t.Fatalf("no matcher for byte patterns (ok %v)", ok)
	}
	for name, want := range map[string]bool{"ext_é.db": true, "ext_ab.db": true, "ext_a.db": false, "éa.txt": true, "é.txt": true, "e.txt": false} {
		if m(name) != want {
			t.Errorf("%q matched %v, want %v", name, !want, want)
		}
	}
	for _, p := range []string{`\.db$`, `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`, `^x{2,}\{\.db$`, `^a.*?(?:_b|c)+\.d{1,2}$`, `[-a-c_]\.db$`, `[a\]-]$`, `^ext_.{2}\.db$`} {
		if _, ok := externalMatch([]string{"--external-copy", p, "SELECT 1;"}); !ok {
			t.Errorf("%s is not taken", p)
		}
	}
	for _, p := range []string{`(?i)^ext_[^\xc3]..\.db$`, `^ext_(?i:A)\.db$`, `^ext_[^a]\.db$`, `\d\.db$`, `\.db\v`, `\.db\12`, `\.d{,2}$`, `\.d{ 1}b$`,
		`(?<=a)\.db$`, `(*UTF)\.db$`, `[[:alpha:]]\.db$`, `a*+\.db$`, `a**`, `[a-z-0]\.db$`, `[]a]\.db$`, "[é]\\.db$", "a\n\\.db$", `\.db\`, `\.db]`, `*\.db$`} {
		if _, ok := externalMatch([]string{"--external-copy", p, "SELECT 1;"}); ok {
			t.Errorf("%s is taken, though Go may read it otherwise than PCRE2", p)
		}
	}
}

// Past keptMax roots that can't take a list, walkList forgets only the
// oldest of them.
func TestWalkListsForgetOnlyTheOldestRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("walkList keeps no lists on Windows")
	}
	e := &Engine{Tags: &kb.Tags{}}
	dir := t.TempDir()
	root := func(i int) string { return filepath.Join(dir, fmt.Sprint(i)) }
	for i := range keptMax + 1 {
		if _, ok := e.walkList(root(i), nil); ok {
			t.Fatalf("a root that is not there takes a list")
		}
	}
	w := &e.walkLists
	if _, ok := w.unlisted.get(root(0)); ok {
		t.Error("the oldest root is still remembered")
	}
	for i := 1; i <= keptMax; i++ {
		if _, ok := w.unlisted.get(root(i)); !ok {
			t.Errorf("root %d forgotten", i)
		}
	}
}

// recent drops its least recently set key past keptMax.
func TestRecentDropsOnlyTheOldestKey(t *testing.T) {
	var r recent[time.Time]
	for i := range keptMax + 1 {
		r.set(fmt.Sprint(i), time.Now())
	}
	if _, ok := r.get("0"); ok {
		t.Error("the oldest key is still kept")
	}
	r.set("1", time.Now())
	r.set("new", time.Now())
	if _, ok := r.get("1"); !ok {
		t.Error("a key set again is dropped first")
	}
	if _, ok := r.get("2"); ok {
		t.Error("the oldest key is still kept")
	}
	r.del("3")
	r.set("newer", time.Now())
	if _, ok := r.get("4"); !ok {
		t.Error("a deleted key still counts")
	}
}
