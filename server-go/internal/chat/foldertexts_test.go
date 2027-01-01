package chat

import (
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
)

// read_kb_file with 25 files of one folder sends one query, with those of
// three folders three, and each file has the text it has alone; the files
// a message links are read the same way.
func TestReadingSeveralFilesAsksOnceAFolder(t *testing.T) {
	m := labeledLibraries(t)
	bin := m.Corpus.Search.GufiBin
	libs, _, err := m.Corpus.Reg.Scope(t.Context(), []string{"desktop"}, viewerOfCtx(ToolCtx{}), "kb")
	if err != nil || len(libs) != 1 {
		t.Fatal(libs, err)
	}
	l := libs[0]
	var one, three []any
	sql := map[string]string{}
	for i := range 25 {
		for _, d := range []string{"a", "b/in", "c"} {
			name := fmt.Sprintf("it's %02d.pdf", i)
			p := filepath.Join(l.SourceRoot, d, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte("x"), 0o644)
			sql[d] += fmt.Sprintf("INSERT INTO words VALUES ('1', 'it''s %02d.pdf', 'text of %s %02d');", i, d, i)
			if d == "a" {
				one = append(one, d+"/"+name)
			}
			if i < 8 {
				three = append(three, d+"/"+name)
			}
		}
	}
	os.RemoveAll(l.IndexRoot)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", l.SourceRoot, filepath.Dir(l.IndexRoot)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for d, s := range sql {
		if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(l.IndexRoot, d, "db.db"), "CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT);"+s).CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatal(err, string(out))
		}
	}
	// As after a build: what the index holds is learned again.
	m.Corpus.Reg.StaleProbe(l.IndexRoot)
	m.Corpus.Reg.Probe(t.Context(), l.IndexRoot)
	m.Corpus.Reg.CountedForTests()
	ctx := ToolCtx{Library: []string{"desktop"}}
	check := func(what, got string, queries, want int, paths []any) {
		t.Helper()
		for _, p := range paths {
			d, name := filepath.Split(p.(string))
			if text := "text of " + strings.Trim(d, "/") + " " + name[5:7]; !strings.Contains(got, "### "+p.(string)) || !strings.Contains(got[strings.Index(got, "### "+p.(string)):], text+"\n") && !strings.HasSuffix(got, text) {
				t.Errorf("%s: no %q for %s: %.400q", what, text, p, got)
			}
		}
		if queries != want {
			t.Errorf("%s: %d queries, want %d", what, queries, want)
		}
	}
	for _, c := range []struct {
		what  string
		paths []any
		want  int
	}{{"one folder", one, 1}, {"three folders", three, 3}, {"one file", one[:1], 1}} {
		tc, done := gufitrace.Start(t.Context(), "tool")
		o, err := m.readTool(httptest.NewRequest("POST", "/", nil).WithContext(tc), map[string]any{"paths": c.paths}, ctx, m.indexTextForTool, false)
		if err != nil {
			t.Fatal(err)
		}
		check(c.what, o.Result, len(done()), c.want, c.paths)
		if len(o.Files) != len(c.paths) {
			t.Errorf("%s: %d files", c.what, len(o.Files))
		}
	}
	tc, done := gufitrace.Start(t.Context(), "mentions")
	said := "compare"
	for _, p := range one[:5] {
		said += " @[" + p.(string) + "]"
	}
	note := m.mentionNote(httptest.NewRequest("POST", "/", nil).WithContext(tc), said, ctx)
	check("linked files", note, len(done()), 1, one[:5])
}
