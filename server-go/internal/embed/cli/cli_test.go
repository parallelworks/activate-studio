package cli

import (
	"bytes"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// waitingPass is the arguments of a pass started ahead over an index of
// one db.db, which holds a words row and a one-column gchunks table the
// pass rewrites once it runs.
func waitingPass(t *testing.T) (args []string, db, cache string) {
	t.Helper()
	index := t.TempDir()
	db = filepath.Join(index, "db.db")
	c, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)",
		"INSERT INTO words VALUES ('1', 'a.txt', 'the numbat')",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY)",
	} {
		if _, err := c.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c.Close()
	t.Setenv("STUDIO_TMP", t.TempDir())
	cache = filepath.Join(t.TempDir(), "cache.db")
	return []string{"--index", index, "--model", filepath.Join(index, "none.gguf"), "--gufi-sqlite3", filepath.Join(index, "none"),
		"--documents-only", "--cache", cache, "--wait-for-go"}, db, cache
}

// untouched reports whether db's gchunks is still the one waitingPass made.
func untouched(t *testing.T, db string) bool {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var n int
	if err := c.QueryRow("SELECT count(*) FROM pragma_table_info('gchunks')").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestAPassStartedAheadWaitsForGo(t *testing.T) {
	args, db, _ := waitingPass(t)
	in, w := io.Pipe()
	var out, errb bytes.Buffer
	exit := make(chan int, 1)
	go func() { exit <- Main(args, in, &out, &errb) }()
	select {
	case code := <-exit:
		t.Fatalf("the pass ran without go: exit %d: %s%s", code, out.String(), errb.String())
	case <-time.After(300 * time.Millisecond):
	}
	if !untouched(t, db) {
		t.Fatal("the pass wrote the index before go")
	}
	io.WriteString(w, "go\n")
	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the pass did not end after go")
	}
	if !strings.Contains(out.String(), "chunked: 1 chunks across 1 dbs") || untouched(t, db) {
		t.Fatalf("after go the pass did not run over the index:\n%s%s", out.String(), errb.String())
	}
}

// A pass whose endpoint model cannot be embedded into a folder exits
// non-zero: the sync that asked for a model change reads that as a failure
// and leaves its depth record alone, so the next sync tries again.
func TestAPassWhoseEndpointFailsExitsNonZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no such model", http.StatusBadRequest)
	}))
	defer srv.Close()
	args, _, _ := waitingPass(t)
	args = append(args[:len(args)-1], "--embed-model", "m", "--embed-endpoint", srv.URL, "--embed-models", "m")
	var out, errb bytes.Buffer
	if code := Main(args, strings.NewReader("go\n"), &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1: %s%s", code, out.String(), errb.String())
	}
}

func TestAPassCalledOffDoesNothing(t *testing.T) {
	for _, in := range []string{"", "stop\n"} {
		args, db, cache := waitingPass(t)
		var out, errb bytes.Buffer
		if code := Main(args, strings.NewReader(in), &out, &errb); code != 0 {
			t.Fatalf("%q: exit %d: %s", in, code, errb.String())
		}
		if out.Len() > 0 || errb.Len() > 0 {
			t.Fatalf("%q: printed %q %q", in, out.String(), errb.String())
		}
		if _, err := os.Stat(cache); !untouched(t, db) || err == nil {
			t.Fatalf("%q: the pass touched the index or the cache", in)
		}
	}
}
