package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A canned query's answer is kept while no folder of the index changed,
// recent's serving a later cutoff, and always equals a fresh walk's.
func TestCannedAnswersAreKeptUntilTheIndexChanges(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skipf("no gufi_dir2index in %s", bin)
	}
	dir := t.TempDir()
	kbDir, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	now := time.Now()
	for i, f := range []struct {
		rel  string
		size int
		age  time.Duration
	}{{"a/one.txt", 10, 26 * time.Hour}, {"a/b/two.txt", 40, 74 * time.Hour}, {"c/three.txt", 30, 122 * time.Hour}, {"four.txt", 20, 240 * time.Hour}} {
		p := filepath.Join(kbDir, f.rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, make([]byte, f.size+i), 0o644); err != nil {
			t.Fatal(err)
		}
		m := now.Add(-f.age)
		os.Chtimes(p, m, m)
	}
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kbDir, filepath.Join(ix, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root := filepath.Join(ix, "gufi", "kb")
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
	getenv := func(string) string { return "" }
	reg := libraries.New(libraries.Options{KBRoot: kbDir, IndexBase: ix, GufiIndex: root, GufiBin: bin, Getenv: getenv, Runner: local})
	engine := func() *Engine {
		return &Engine{Reg: reg, GufiBin: bin, GufiIndex: root, KBRoot: kbDir, IndexBase: ix, Getenv: getenv, Local: local}
	}
	e := engine()
	viewer := libraries.ViewerOf("")
	ask := func(e *Engine, body string) (string, int) {
		ctx, done := gufitrace.Start(WithKeptAnswers(context.Background()), "query")
		r, err := e.QueryScope(ctx, []byte(body), viewer, "kb")
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if strings.HasPrefix(body, `{"sql"`) {
			// Raw SQL runs in every folder; folders print in walk order.
			sort.Slice(r.Rows, func(i, j int) bool { return strings.Join(r.Rows[i], "\x00") < strings.Join(r.Rows[j], "\x00") })
		}
		b, _ := json.Marshal([]any{r.Columns, r.Rows})
		return string(b), len(done())
	}
	check := func(body string, walks int) string {
		t.Helper()
		got, n := ask(e, body)
		e.keptState.bg.Wait()
		fresh := engine()
		want, _ := ask(fresh, body)
		fresh.keptState.bg.Wait()
		if got != want {
			t.Errorf("%s: kept\n%s\nfresh\n%s", body, got, want)
		}
		if n != walks {
			t.Errorf("%s: %d gufi_query runs, want %d", body, n, walks)
		}
		return got
	}
	write := func(rel, stmt string) {
		t.Helper()
		h, err := sql.Open("sqlite", filepath.Join(root, rel, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		if _, err := h.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	// The first walk is not held up by a listing: the subtree is listed
	// after it, and the next walk's answer is kept under that listing.
	largest := check(`{"canned": "largest", "n": 3}`, 1)
	check(`{"canned": "largest", "n": 3}`, 1)
	check(`{"canned": "largest", "n": 3}`, 0)
	check(`{"canned": "largest", "n": 3, "subtree": "a"}`, 1)
	check(`{"canned": "largest", "n": 3, "subtree": "a"}`, 1)
	check(`{"canned": "largest", "n": 3, "subtree": "a"}`, 0)
	check(`{"canned": "largest", "n": 2}`, 1)
	check(`{"canned": "largest", "n": 2}`, 0)

	// Not full (three files in seven days, n 8): any later cutoff is kept.
	check(`{"canned": "recent", "n": 8, "days": 7}`, 1)
	if r := check(`{"canned": "recent", "n": 8, "days": 2}`, 0); r == "" {
		t.Fatal("no answer")
	}
	// Full (n 2): kept while the cutoff drops none of its rows.
	check(`{"canned": "recent", "n": 2, "days": 7}`, 1)
	check(`{"canned": "recent", "n": 2, "days": 4}`, 0)
	check(`{"canned": "recent", "n": 2, "days": 2}`, 1)
	// An earlier cutoff walks again.
	check(`{"canned": "recent", "n": 8, "days": 30}`, 1)

	// A folder written: the next ask walks and sees it.
	write("c", "UPDATE entries SET size = 999")
	if after := check(`{"canned": "largest", "n": 3}`, 1); after == largest {
		t.Errorf("largest unchanged after a folder's write: %s", after)
	}
	check(`{"canned": "largest", "n": 3}`, 0)
	// A folder added.
	os.MkdirAll(filepath.Join(root, "d"), 0o755)
	check(`{"canned": "largest", "n": 3}`, 1)
	check(`{"canned": "largest", "n": 3}`, 0)

	// A change after the last listing, before a first walk: that walk's
	// answer is kept under the older listing, so the next check walks.
	write("", "UPDATE entries SET mtime = 1000")
	check(`{"canned": "oldest", "n": 2}`, 1)
	check(`{"canned": "oldest", "n": 2}`, 1)
	check(`{"canned": "oldest", "n": 2}`, 0)

	// A caller that does not ask (the chat) always walks.
	for range 2 {
		ctx, done := gufitrace.Start(context.Background(), "query")
		if _, err := e.QueryScope(ctx, []byte(`{"canned": "largest", "n": 3}`), viewer, "kb"); err != nil || len(done()) != 1 {
			t.Fatalf("not asked: %v, a walk each time expected", err)
		}
	}

	// The SQL and builder are never kept.
	check(`{"sql": "SELECT name FROM vrpentries WHERE size > 25 ORDER BY name"}`, 1)
	check(`{"sql": "SELECT name FROM vrpentries WHERE size > 25 ORDER BY name"}`, 1)
	check(`{"builder": {"source": "files", "sort": "size"}}`, 1)
	check(`{"builder": {"source": "files", "sort": "size"}}`, 1)
}

// Past keptMax answers, only the oldest is dropped; the rest stay kept.
func TestKeptAnswersDropOnlyTheOldest(t *testing.T) {
	ctx := WithKeptAnswers(t.Context())
	e := &Engine{}
	plan := gufi.Plan{Kept: &gufi.Kept{Key: "recent", Limit: 10}}
	libs := make([]libraries.Library, keptMax+1)
	for i := range libs {
		libs[i] = libraries.Library{IndexRoot: t.TempDir()}
		stamp, ok := kb.SubtreeStamp(libs[i].IndexRoot, "")
		if !ok {
			t.Fatalf("no stamp for %s", libs[i].IndexRoot)
		}
		e.keep(ctx, libs[i], plan, stamp, QueryResult{Rows: [][]string{{strconv.Itoa(i)}}})
	}
	if _, _, ok := e.keptAnswer(ctx, libs[0], plan); ok {
		t.Error("the oldest answer is still kept")
	}
	var dropped []int
	for i := 1; i < len(libs); i++ {
		if res, _, ok := e.keptAnswer(ctx, libs[i], plan); !ok || res.Rows[0][0] != strconv.Itoa(i) {
			dropped = append(dropped, i)
		}
	}
	if len(dropped) > 0 {
		t.Errorf("answers %v dropped, want only the oldest", dropped)
	}
}
