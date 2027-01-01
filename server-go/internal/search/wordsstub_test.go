package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// Folders with no text hold an empty plain table named words (index.WordsStub);
// searches, the builder's text condition beside a name one, and raw SQL
// naming words find what they found on the empty fts5 table before.
func TestFoldersWithNoTextSearchAsBefore(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skipf("no gufi_dir2index in %s", bin)
	}
	dir := t.TempDir()
	kb, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	put := func(rel, text string) {
		p := filepath.Join(kb, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("t/a.txt", "quokka zebra field notes")
	put("n/zebra.dat", "\x00\x01\x02")
	put("n/deeper/zebra-two.dat", "\x00\x01")
	os.MkdirAll(filepath.Join(kb, "empty", "inner"), 0o755)
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kb, filepath.Join(ix, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root := filepath.Join(ix, "gufi", "kb")
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: kb, Index: root, Cache: filepath.Join(dir, "extract"), Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	kind := func(rel string) string {
		h, err := sql.Open("sqlite", filepath.Join(root, rel, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		var k string
		h.QueryRow("SELECT CASE WHEN EXISTS (SELECT 1 FROM sqlite_master WHERE name = 'words_data') THEN 'fts5' ELSE type END FROM sqlite_master WHERE name = 'words'").Scan(&k)
		return k
	}
	if kind("n") != "table" || kind("empty") != "table" || kind("") != "table" || kind("t") != "fts5" {
		t.Fatalf("words: root %s, t %s, n %s, empty %s", kind(""), kind("t"), kind("n"), kind("empty"))
	}

	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
	getenv := func(string) string { return "" }
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: root, GufiBin: bin, Getenv: getenv, Runner: local})
	e := &Engine{Reg: reg, GufiBin: bin, GufiIndex: root, KBRoot: kb, IndexBase: ix, Getenv: getenv, Local: local}
	viewer := libraries.ViewerOf("")
	libs, _, err := reg.Scope(context.Background(), []string{"kb"}, viewer, "kb")
	if err != nil || len(libs) != 1 {
		t.Fatalf("scope: %v %v", libs, err)
	}
	bodies := []string{
		`{"builder": {"source": "files", "match": "any", "groupBy": "none", "limit": 50, "filters": [{"field": "name", "op": "contains", "value": "zebra"}, {"field": "text", "op": "match", "value": "quokka"}]}}`,
		`{"sql": "SELECT name FROM vrpentries WHERE name LIKE '%zebra%' OR inode IN (SELECT CAST(tinode AS TEXT) FROM words WHERE wordf MATCH 'quokka') ORDER BY name"}`,
	}
	run := func() string {
		ctx, done := gufitrace.Start(context.Background(), "search")
		var out []any
		for _, b := range bodies {
			r, err := e.QueryScope(ctx, []byte(b), viewer, "kb")
			if err != nil {
				t.Fatalf("%s: %v", b, err)
			}
			if strings.HasPrefix(b, `{"sql"`) {
				// Raw SQL runs in every folder; folders print in walk order.
				sort.Slice(r.Rows, func(i, j int) bool { return strings.Join(r.Rows[i], "\x00") < strings.Join(r.Rows[j], "\x00") })
			}
			out = append(out, r.Columns, r.Rows)
		}
		for _, q := range []string{"zebra", "quokka", "notes"} {
			out = append(out, e.SearchScope(ctx, libs, q, 20, ScopeOpts{Omitted: &libraries.Omissions{}}))
		}
		for _, c := range done() {
			if c.Failed != "" || (c.Stderr != nil && *c.Stderr != "") {
				t.Errorf("%s: failed %q, stderr %v", c.Command, c.Failed, c.Stderr)
			}
		}
		b, _ := json.Marshal(out)
		return string(b)
	}
	stub := run()
	for _, want := range []string{"zebra.dat", "zebra-two.dat", "a.txt"} {
		if strings.Count(stub, want) < 3 {
			t.Errorf("%s found in %d answers: %s", want, strings.Count(stub, want), stub)
		}
	}

	// The same index as an earlier build wrote it: an empty fts5 table in
	// every folder with no text.
	for _, rel := range []string{"", "n", "n/deeper", "empty", "empty/inner"} {
		h, err := sql.Open("sqlite", filepath.Join(root, rel, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.Exec("DROP TABLE words; CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		h.Close()
	}
	if old := run(); !reflect.DeepEqual(stub, old) {
		t.Errorf("with stubs:\n%s\nwith empty fts5 tables:\n%s", stub, old)
	}
}
