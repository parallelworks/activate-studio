package search

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// folderTextFiles are files of one folder by name, each with the rows it
// has in the Studio's words table: SQL for their text.
func folderTextFiles() map[string][]string {
	blob := func(s string) string { return "CAST(X'" + hex.EncodeToString([]byte(s)) + "' AS TEXT)" }
	return map[string][]string{
		"plain.md":                {blob("one line")},
		"it's \"odd\" % é, a.md":  {blob("a file with a name of its own")},
		"lines.md":                {blob("\n\nfirst\r\n\n'quoted' \"text\"\n\n")},
		"bytes.md":                {blob("caf\xe9 \xff\xfe \x01 done")},
		"nul.md":                  {blob("before\x00after")},
		"provenance.md":           {blob("<!-- extracted from a.docx by the studio -->\n\nthe text")},
		"like-a-row.md":           {blob("x'\n'plain.md' 'taken over'\nend\n"), blob("no")},
		"ends.md":                 {blob("end")},
		"ends-in-a-quote.md":      {blob("'")},
		"twice.md":                {blob("the first row"), blob("the second row")},
		"twice-blank-first.md":    {blob("  \n"), blob("the second row")},
		"null.md":                 {"NULL"},
		"blank.md":                {blob(" \n ")},
		"long.md":                 {blob(strings.Repeat("it's a long text. ", 400))},
		"twice-long-first.md":     {blob(strings.Repeat("long. ", 1200)), blob("short")},
		"twice-long-second.md":    {blob("short"), blob(strings.Repeat("long. ", 1200))},
		"both.md":                 {blob("the Studio's row")},
		"external.md":             nil,
		"external-blank-here.md":  {blob(" ")},
		"no-row.md":               nil,
		"only-in-the-index.md":    nil,
		"external-with-quotes.md": nil,
	}
}

// folderTextsIndex is an index of a folder "d" with those files, some of
// them with text in an external database, and of "e" with none of it.
func folderTextsIndex(t *testing.T, files map[string][]string) (src, root string) {
	t.Helper()
	top := t.TempDir()
	src = filepath.Join(top, "notes")
	for n := range files {
		write(t, filepath.Join(src, "d", n), 1)
	}
	write(t, filepath.Join(src, "d", "sub", "external.md"), 1)
	write(t, filepath.Join(src, "e", "a.md"), 1)
	write(t, filepath.Join(src, "e", "b.md"), 1)
	out := filepath.Join(top, "idx")
	os.MkdirAll(out, 0o755)
	if b, err := exec.Command(filepath.Join(realGufi, "gufi_dir2index"), src, out).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	root = filepath.Join(out, "notes")
	run := func(db string, sql ...string) {
		t.Helper()
		if b, err := exec.Command(filepath.Join(realGufi, "gufi_sqlite3"), db, strings.Join(sql, "\n")).CombinedOutput(); err != nil || strings.Contains(string(b), "Error") {
			t.Fatalf("%s: %v %s", db, err, b)
		}
	}
	words := []string{"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);"}
	for n, rows := range files {
		for _, r := range rows {
			words = append(words, "INSERT INTO words VALUES ('1', "+q(n)+", "+r+");")
		}
	}
	db := filepath.Join(root, "d", "db.db")
	run(db, words...)
	ext := func(dir string, chunks map[string][]string) {
		sql := []string{"ATTACH " + q(filepath.Join(root, dir, "db.db")) + " AS d;",
			"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, " +
				"chunk_sequence UNINDEXED, start_position UNINDEXED, end_position UNINDEXED, page_start UNINDEXED, page_end UNINDEXED, audio_start_sec UNINDEXED, " +
				"video_start_sec UNINDEXED, video_end_sec UNINDEXED, content);"}
		for n, cs := range chunks {
			for i := len(cs) - 1; i >= 0; i-- {
				sql = append(sql, fmt.Sprintf("INSERT INTO ext_bm25 SELECT inode, mtime, '', 'u', 'a', %d, 0, 0, 0, 0, NULL, NULL, NULL, %s FROM d.entries WHERE name = %s;", i, q(cs[i]), q(n)))
			}
		}
		run(filepath.Join(root, dir, "ext_all.db"), sql...)
	}
	ext("d", map[string][]string{"both.md": {"GUFI's text"}, "external.md": {"part one", "part two"}, "external-blank-here.md": {"from outside", "and more"},
		"external-with-quotes.md": {"it's'\n'plain.md' 'taken over'", "end"}, "long.md": {"not asked for"}})
	ext("d/sub", map[string][]string{"external.md": {"another folder's"}})
	return src, root
}

// commandsOf runs fn and returns the gufi_query commands it sent.
func commandsOf(fn func(context.Context)) []string {
	ctx, done := gufitrace.Start(context.Background(), "test")
	fn(ctx)
	var out []string
	for _, c := range done() {
		out = append(out, c.Command)
	}
	return out
}

// Files of one folder asked for together have the text, or the want of
// one, that each has alone, here and on another computer, for one query,
// and one more for those in an external database.
func TestTextsOfAFolderAreEachFilesOwn(t *testing.T) {
	wasText := folderTextMax
	folderTextMax = 5000
	t.Cleanup(func() { folderTextMax = wasText })
	e, _ := passagesEngineOf(t, map[string]passageFile{"a/b.md": {"x", []float64{1}}})
	files := folderTextFiles()
	_, root := folderTextsIndex(t, files)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	names = append(names, "never-there.md", "external.md")
	lab := labelScope(t, e, "u-lab")[0]
	tgt, err := e.Target(lab.IndexRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, where := range []string{"here", "on another computer"} {
		ix := root
		if where != "here" {
			ix = lab.IndexRoot
			// The library there is this index.
			old := tgt.IndexRoot
			os.RemoveAll(old)
			if b, err := exec.Command("cp", "-a", root, old).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, b)
			}
		}
		want := map[string]IndexedText{}
		for _, n := range names {
			want[n] = e.IndexedTextState(t.Context(), ix, "d", n)
		}
		for n, text := range map[string]string{"twice.md": "the first row", "both.md": "the Studio's row", "external.md": "part one\n\npart two",
			"external-blank-here.md": "from outside\n\nand more", "ends-in-a-quote.md": "'", "twice-long-second.md": "short"} {
			if want[n].Text != text {
				t.Fatalf("%s: %s alone: %+v", where, n, want[n])
			}
		}
		var got map[string]IndexedText
		cmds := commandsOf(func(ctx context.Context) { got = e.IndexedTexts(ctx, ix, "d", names) })
		for _, n := range names {
			if got[n] != want[n] {
				t.Errorf("%s: %s: %.200q together, %.200q alone", where, n, got[n], want[n])
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s: %d answers for %d files", where, len(got), len(want))
		}
		// The two whose first row is long are read alone.
		if len(cmds) != 4 {
			t.Errorf("%s: %d commands: %.300q", where, len(cmds), cmds)
		}
		// Every pair, so no file's answer depends on which others are asked.
		for i, n := range names {
			pair := []string{n, names[(i+7)%len(names)]}
			for _, p := range pair {
				if g := e.IndexedTexts(t.Context(), ix, "d", pair)[p]; g != want[p] {
					t.Errorf("%s: %s of %q: %.200q, alone %.200q", where, p, pair, g, want[p])
				}
			}
		}
		// Folders with no text, and none at all, and one that is no index.
		for _, dir := range []string{"e", "gone", ""} {
			two := []string{"a.md", "b.md"}
			got := e.IndexedTexts(t.Context(), ix, dir, two)
			for _, n := range two {
				if w := e.IndexedTextState(t.Context(), ix, dir, n); got[n] != w {
					t.Errorf("%s: folder %q: %+v, alone %+v", where, dir, got[n], w)
				}
			}
		}
	}
	// One file sends what it sends alone.
	one := commandsOf(func(ctx context.Context) { e.IndexedTexts(ctx, root, "d", []string{"plain.md", "plain.md"}) })
	alone := commandsOf(func(ctx context.Context) { e.IndexedTextState(ctx, root, "d", "plain.md") })
	if !reflect.DeepEqual(one, alone) || len(one) != 1 || !strings.Contains(one[0], "LIMIT 1;") {
		t.Errorf("one file: %q, alone %q", one, alone)
	}
	// A damaged index: each says what it says alone.
	db := filepath.Join(root, "d", "db.db")
	b, _ := os.ReadFile(db)
	os.WriteFile(db, append([]byte("not a database"), b[14:]...), 0o644)
	two := []string{"plain.md", "ends.md"}
	got := e.IndexedTexts(t.Context(), root, "d", two)
	for _, n := range two {
		if w := e.IndexedTextState(t.Context(), root, "d", n); got[n] != w {
			t.Errorf("damaged: %s: %+v, alone %+v", n, got[n], w)
		}
	}
}

// answers is gufi_query giving each run the next answer, then the last
// again.
type answers struct {
	runs *[]string
	give func(args []string) (gufi.Result, error)
}

func (a answers) Exec(_ context.Context, c gufi.Command) (gufi.Result, error) {
	*a.runs = append(*a.runs, strings.Join(c.Args, " "))
	return a.give(c.Args)
}

// A query that fails or runs out of time gives every file of it the
// reason, as each alone; one that stopped early gives the files it had,
// and the others are read alone.
func TestAFoldersQueryThatFails(t *testing.T) {
	var runs []string
	var give func([]string) (gufi.Result, error)
	e := &Engine{GufiBin: "/none", Getenv: func(string) string { return "" },
		Local: gufi.NewRunner(answers{&runs, func(a []string) (gufi.Result, error) { return give(a) }}, nil, gufi.RunnerOptions{Concurrency: 1, Threads: 1})}
	names := []string{"a.md", "b.md", "c.md"}
	root := t.TempDir()
	for what, r := range map[string]struct {
		res gufi.Result
		err error
	}{
		"failed":      {gufi.Result{ExitCode: 1, Stderr: "it broke", Elapsed: time.Second}, nil},
		"out of time": {gufi.Result{ExitCode: -1, Signal: "killed", Elapsed: time.Minute}, gufi.ErrTimeout},
	} {
		runs = nil
		give = func([]string) (gufi.Result, error) { return r.res, r.err }
		got := e.IndexedTexts(t.Context(), root, "", names)
		n := len(runs)
		for _, name := range names {
			if w := e.IndexedTextState(t.Context(), root, "", name); w.State != "unreadable" || got[name] != w {
				t.Errorf("%s: %s: %+v, alone %+v", what, name, got[name], w)
			}
		}
		if n != 1 {
			t.Errorf("%s: %d queries", what, n)
		}
	}
	for _, cut := range []string{"'b.md' 'the text of b'\n", "'b.md' 'the text of b'\n'a.md' 'half a te", "'b.md' 'the text of b'\n'a.md' 'half''"} {
		runs = nil
		give = func(a []string) (gufi.Result, error) {
			if sql := a[slices.Index(a, "-E")+1]; !strings.Contains(sql, " IN (") {
				return gufi.Result{Stdout: []byte("alone: " + sql[len(sql)-16:len(sql)-10] + "\n"), Elapsed: time.Second}, nil
			}
			return gufi.Result{Stdout: []byte(cut), ExitCode: 1, Elapsed: time.Second}, nil
		}
		got := e.IndexedTexts(t.Context(), root, "", names)
		if got["b.md"].Text != "the text of b" || !strings.Contains(got["a.md"].Text, "a.md") || !strings.Contains(got["c.md"].Text, "c.md") || len(runs) != 3 {
			t.Errorf("cut at %q: %+v in %d queries", cut, got, len(runs))
		}
	}
}

// A file whose text may not be shown is not asked for with the others.
func TestAFileNotShownIsNotInItsFoldersQuery(t *testing.T) {
	e, _ := passagesEngineOf(t, map[string]passageFile{"a/b.md": {"x", []float64{1}}})
	outside := filepath.Join(t.TempDir(), "private.md")
	os.WriteFile(outside, []byte("x"), 0o644)
	if err := os.Symlink(outside, filepath.Join(e.KBRoot, "a", "private.md")); err != nil {
		t.Fatal(err)
	}
	reach.Set(reach.Policy{Own: []string{filepath.Dir(outside)}})
	t.Cleanup(reach.Reset)
	names := []string{"note.txt", "private.md", "big.bin"}
	db := filepath.Join(e.GufiIndex, "a", "db.db")
	sql := "CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT);"
	for _, n := range names {
		sql += " INSERT INTO words VALUES ('1', " + q(n) + ", 'text of " + n + "');"
	}
	if b, err := exec.Command(filepath.Join(realGufi, "gufi_sqlite3"), db, sql).CombinedOutput(); err != nil || len(b) > 0 {
		t.Fatalf("%v %s", err, b)
	}
	var got map[string]IndexedText
	cmds := commandsOf(func(ctx context.Context) { got = e.IndexedTexts(ctx, e.GufiIndex, "a", names) })
	if len(cmds) != 1 || strings.Contains(cmds[0], "private") {
		t.Errorf("commands %q", cmds)
	}
	if got["private.md"].State != "none" || got["note.txt"].Text != "text of note.txt" || got["big.bin"].Text != "text of big.bin" {
		t.Errorf("%+v", got)
	}
}

// Many long names go in several queries, each argument under what
// Windows passes to gufi_query.
func TestLongNamesKeepToTheArgumentLimit(t *testing.T) {
	var names []string
	for i := range 60 {
		names = append(names, fmt.Sprintf(`%02d "it's" `, i)+strings.Repeat("n", 230))
	}
	parts := nameParts(names)
	if !slices.Equal(slices.Concat(parts...), names) || len(parts) < 3 {
		t.Fatalf("%d parts", len(parts))
	}
	for _, p := range parts {
		for _, a := range append(wordsArgs(p...), externalTextArgs(p...)...) {
			if n := len(escapeWindowsArg(a)); n > 8000 {
				t.Errorf("an argument of %d characters", n)
			}
		}
	}
}
