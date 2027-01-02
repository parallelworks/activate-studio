package index

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/offlinetest"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	embedcli "github.com/parallelworks/activate-studio/server-go/internal/embed/cli"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/cli"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// The test binary stands in for `studio-server extract` and `embed` when it
// is run with INDEX_TEST_CHILD=extract or embed (through a small wrapper
// script).
func TestMain(m *testing.M) {
	// The tests are of the tiling cut (the embedding endpoint preview);
	// legacy_cut_test.go turns it off where it tests the cut before.
	os.Setenv("STUDIO_EMBED_TILE", "1")
	// The record of the index's setting kept outside INDEX_BASE goes in
	// the account's config folder: one of the tests' own.
	mine := ""
	if os.Getenv("INDEX_TEST_CONFIG") == "" {
		d, err := os.MkdirTemp("", "index-test-config-")
		if err != nil {
			panic(err)
		}
		mine = d
		os.Setenv("INDEX_TEST_CONFIG", d)
	}
	os.Setenv("XDG_CONFIG_HOME", os.Getenv("INDEX_TEST_CONFIG"))
	switch os.Getenv("INDEX_TEST_CHILD") {
	case "extract":
		os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
	case "embed":
		os.Exit(embedcli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	// The fixtures' extraction child, this test binary by a wrapper, and no
	// embedder: set once here, not by each fixture.
	tools, err := os.MkdirTemp("", "index-test-tools-")
	if err != nil {
		panic(err)
	}
	exe, _ := os.Executable()
	wrapper := filepath.Join(tools, "extract")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nINDEX_TEST_CHILD=extract exec '"+exe+"' \"$@\"\n"), 0o755); err != nil {
		panic(err)
	}
	os.Setenv("STUDIO_EXTRACT_BIN", wrapper)
	os.Setenv("STUDIO_EMBED_BIN", filepath.Join(tools, "no-embedder"))
	// A record of the setting not written or read in config.RecordWait is
	// taken as a folder that does not answer, which refuses turning the
	// setting on. A slow runner can take the product's 2 s for a folder
	// that answers, so the tests that are not about the limit wait longer;
	// those that are (TestARecordReadThatHangs) set their own.
	config.RecordWait = time.Minute
	code := offlinetest.Run(m)
	os.RemoveAll(tools)
	if mine != "" {
		os.RemoveAll(mine)
	}
	os.Exit(code)
}

// testEnv is more of the Studio's environment for the fixtures' starts.
var testEnv = map[string]string{}

// gufiBin is GUFI's tools: STUDIO_GUFI_BIN, as the search tests read, or
// where a Linux install puts them.
var gufiBin = cmp.Or(os.Getenv("STUDIO_GUFI_BIN"), "/opt/gufi/bin")

func haveGufi() bool {
	_, err := os.Stat(filepath.Join(gufiBin, "gufi_dir2index"))
	_, err2 := os.Stat(filepath.Join(gufiBin, "gufi_query"))
	return err == nil && err2 == nil
}

type fixture struct {
	t        *testing.T
	kb, base string
	a        *app.App
	ix       *Indexer
	mux      *http.ServeMux
}

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// signIn is the sign-in the fixtures' Studio names; nothing is asked of it.
const signIn = "http://127.0.0.1:9/jwks"

func newFixture(t *testing.T) *fixture { return fixtureOf(t, false) }

// newSignedIn is a fixture of a Studio people sign in to, as the index's
// permissions want one.
func newSignedIn(t *testing.T) *fixture { return fixtureOf(t, true) }

func fixtureOf(t *testing.T, signedIn bool) *fixture {
	t.Helper()
	if runtime.GOOS == "windows" || !haveGufi() {
		t.Skip("needs GUFI's tools and a POSIX shell")
	}
	dir := t.TempDir()
	f := &fixture{t: t, kb: filepath.Join(dir, "kb"), base: filepath.Join(dir, "ix")}
	write(t, filepath.Join(f.kb, "README.md"), "# top\nthe quokkafish lives here\n")
	for _, d := range []string{"alpha", "beta", "beta/inner"} {
		write(t, filepath.Join(f.kb, d, "note.md"), "notes in "+d+" about a wombatfish\n")
	}
	write(t, filepath.Join(f.kb, "node_modules", "x", "skip.md"), "never indexed\n")
	// The extraction child and the embedder are TestMain's.
	env := map[string]string{"KB_ROOT": f.kb, "INDEX_BASE": f.base, "GUFI_BIN": gufiBin, "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0"}
	for k, v := range testEnv {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if signedIn {
		cfg.Auth.JWKSURL = signIn
	}
	f.a = app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	f.mux = http.NewServeMux()
	Register(f.mux, f.a)
	f.ix = Of(f.a)
	// The records of the setting this test's Studios wrote in the config
	// folder all the tests share go with it, so that the folder holds only
	// those of the tests running now. Registered before quiet, so it runs
	// after the Studio has stopped writing them.
	t.Cleanup(func() { forgetRecordsUnder(dir) })
	// Registered after the folders, so it runs before they are removed.
	t.Cleanup(f.quiet)
	// No search by meaning here: the embedder is tested in internal/embed.
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "text"}); err != nil {
		t.Fatal(err)
	}
	return f
}

// quiet waits, as the test ends, for the indexer to write nothing more
// in the folders (Indexer.Quiet).
func (f *fixture) quiet() {
	f.t.Helper()
	if !f.ix.Quiet(60 * time.Second) {
		f.t.Error("the indexer was still at work 60 s after the test ended")
	}
}

// recordsDir is where the tests' Studios keep the record of the setting
// outside INDEX_BASE.
func recordsDir() string {
	return filepath.Join(os.Getenv("INDEX_TEST_CONFIG"), "activate-studio", "index-access")
}

// forgetRecordsUnder removes the records of the setting kept outside
// INDEX_BASE whose INDEX_BASE is under dir.
func forgetRecordsUnder(dir string) {
	entries, _ := os.ReadDir(recordsDir())
	for _, e := range entries {
		file := filepath.Join(recordsDir(), e.Name())
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var r config.IndexRecord
		if json.Unmarshal(b, &r) == nil && strings.HasPrefix(r.IndexBase, dir+string(filepath.Separator)) {
			os.Remove(file)
		}
	}
}

func (f *fixture) do(method, url string, body any) (int, map[string]any, string) {
	f.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, url, rd)
	// As the server's route table lets through an administrator's request
	// (here, a Studio without sign-in), which the routes check again.
	r = r.WithContext(foldergate.Open(r.Context()))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m, w.Body.String()
}

func (f *fixture) finished(id int) IndexJob {
	f.t.Helper()
	end := time.Now().Add(60 * time.Second)
	for time.Now().Before(end) {
		if j, ok := f.ix.Job(id); ok && j.State != "queued" && j.State != "running" {
			// And its end: its done closed.
			f.ix.mu.Lock()
			rec := f.ix.recs[id]
			f.ix.mu.Unlock()
			if rec != nil {
				select {
				case <-rec.done:
				case <-time.After(time.Until(end)):
				}
			}
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.t.Fatal("job did not finish")
	return IndexJob{}
}

func words(t *testing.T, db string) [][3]string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rows, err := c.Query("SELECT tinode, fname, wordf FROM words ORDER BY fname")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out [][3]string
	for rows.Next() {
		var r [3]string
		rows.Scan(&r[0], &r[1], &r[2])
		out = append(out, r)
	}
	return out
}

func TestBuildSyncAndDelete(t *testing.T) {
	f := newFixture(t)
	// The answer is the build as it is then: queued, or already running
	// where the queue took it up before the answer was written.
	code, body, _ := f.do("POST", "/api/index/build", map[string]any{})
	if code != 200 || body["kind"] != "build" || (body["state"] != "queued" && body["state"] != "running") {
		t.Fatalf("%d %v", code, body)
	}
	job := f.finished(int(body["id"].(float64)))
	if job.State != "done" {
		t.Fatalf("%s: %v", job.State, job.Error)
	}
	var ids []string
	for _, p := range job.Phases {
		ids = append(ids, p.ID+":"+p.State)
	}
	if want := []string{"names:done", "documents:done", "text:done", "meaning:skipped"}; !slices.Equal(ids, want) {
		t.Fatalf("phases %v", ids)
	}
	if job.Phases[0].Total != 4 || job.Phases[0].Done != 4 {
		t.Fatalf("names %+v", job.Phases[0])
	}
	if n := *job.Phases[2].Note; n != "4 files with text" {
		t.Fatalf("text note %q", n)
	}
	root := f.ix.P.GufiIndex
	w := words(t, filepath.Join(root, "beta", "inner", "db.db"))
	if len(w) != 1 || w[0][1] != "note.md" || w[0][2] != "notes in beta/inner about a wombatfish\n" {
		t.Fatalf("words %q", w)
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules")); err == nil {
		t.Fatal("node_modules indexed")
	}
	for _, f := range []string{"sweep-state.json", "index-depth.json", "index-runs.json", "skip-dirs.txt"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(root), "..", f)); err != nil {
			t.Fatal(f, err)
		}
	}
	if !exists(filepath.Join(root, textCleanMark)) {
		t.Fatal("no text-clean mark")
	}

	// The status, in Node's key order.
	_, _, raw := f.do("GET", "/api/index/status", nil)
	var keys []string
	for _, k := range objectKeys([]byte(raw)) {
		keys = append(keys, k)
	}
	want := []string{"scan", "lastSweepAt", "lastSweepMs", "lastChanges", "lastError", "sweepIntervalSec", "running", "job", "queued", "last", "lastBuild", "runs", "indexed", "incomplete", "threads", "folder", "indexDir", "changes", "writes", "log"}
	if !slices.Equal(keys, want) {
		t.Fatalf("status keys %v", keys)
	}

	// Nothing changed: a sync does nothing.
	_, body, _ = f.do("POST", "/api/index/sweep", nil)
	if fmt.Sprint(body["changed"]) != "[]" {
		t.Fatalf("sweep %v", body)
	}
	// A new file in one folder, and one removed: that folder alone.
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "more.md"), "the numbat\n")
	os.RemoveAll(filepath.Join(f.kb, "beta", "inner"))
	_, body, _ = f.do("POST", "/api/index/sweep", nil)
	if fmt.Sprint(body["changed"]) != "[alpha beta]" {
		t.Fatalf("sweep %v", body)
	}
	before := f.ix.Changes()
	st := f.ix.Status()["\x00ordered"].(ordered)
	if fmt.Sprint(st[3][1]) != "[alpha beta beta/inner (removed)]" {
		t.Fatalf("lastChanges %v", st[3][1])
	}
	if len(words(t, filepath.Join(root, "alpha", "db.db"))) != 2 {
		t.Fatal("alpha's new file not indexed")
	}
	if exists(filepath.Join(root, "beta", "inner")) {
		t.Fatal("removed folder still indexed")
	}

	// A new folder in a folder: that folder alone and the new one whole; a
	// folder already in it keeps its index.
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "beta", "keep", "k.md"), "the keeper\n")
	if _, body, _ = f.do("POST", "/api/index/sweep", nil); fmt.Sprint(body["changed"]) != "[beta beta/keep]" {
		t.Fatalf("sweep %v", body)
	}
	kept, err := os.Stat(filepath.Join(root, "beta", "keep", "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "beta", "fresh", "f.md"), "the newcomer\n")
	if _, body, _ = f.do("POST", "/api/index/sweep", nil); fmt.Sprint(body["changed"]) != "[beta beta/fresh]" {
		t.Fatalf("sweep %v", body)
	}
	if now, err := os.Stat(filepath.Join(root, "beta", "keep", "db.db")); err != nil || !os.SameFile(kept, now) {
		t.Fatal("a folder that did not change was indexed again")
	}
	if w := words(t, filepath.Join(root, "beta", "fresh", "db.db")); len(w) != 1 || w[0][1] != "f.md" {
		t.Fatalf("new folder %q", w)
	}
	if w := words(t, filepath.Join(root, "beta", "db.db")); len(w) != 1 || w[0][1] != "note.md" {
		t.Fatalf("beta %q", w)
	}

	// A file written over in place with its old time kept (cp -p, touch -r):
	// its mtime says nothing changed, its ctime that it did.
	time.Sleep(20 * time.Millisecond)
	more := filepath.Join(f.kb, "alpha", "more.md")
	was, _ := os.Stat(more)
	write(t, more, "the quokka\n")
	os.Chtimes(more, was.ModTime(), was.ModTime())
	if _, body, _ = f.do("POST", "/api/index/sweep", nil); fmt.Sprint(body["changed"]) != "[alpha]" {
		t.Fatalf("sweep %v", body)
	}
	if !slices.ContainsFunc(words(t, filepath.Join(root, "alpha", "db.db")), func(w [3]string) bool { return w[2] == "the quokka\n" }) {
		t.Fatal("the file written over was not indexed again")
	}
	if _, body, _ = f.do("POST", "/api/index/sweep", nil); fmt.Sprint(body["changed"]) != "[]" {
		t.Fatalf("indexing moved a ctime: %v", body)
	}
	// An index from before ctimes were kept: its first sync records them and
	// takes nothing for changed by them.
	time.Sleep(20 * time.Millisecond)
	os.Chmod(more, 0o600)
	os.Remove(CtimePath(f.ix.P.SweepState))
	if _, body, _ = f.do("POST", "/api/index/sweep", nil); fmt.Sprint(body["changed"]) != "[]" || !exists(CtimePath(f.ix.P.SweepState)) {
		t.Fatalf("first sync with no ctimes: %v", body)
	}

	// One folder, through the API, at once.
	_, body, _ = f.do("POST", "/api/index/job", map[string]any{"path": "/alpha/more.md"})
	if body["dir"] != "alpha" || body["label"] != "Updating alpha" {
		t.Fatalf("job %v", body)
	}
	if j := f.finished(int(body["id"].(float64))); j.State != "done" {
		t.Fatalf("%v", j.Error)
	}
	// The status counts the change, so a page that sees the count grow
	// reads the index again, however short the job.
	for i := 0; i < 100 && f.ix.Changes() <= before; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	_, status, _ := f.do("GET", "/api/index/status", nil)
	if n, _ := status["changes"].(float64); f.ix.Changes() <= before || int64(n) != f.ix.Changes() {
		t.Fatalf("changes %v, before %d, now %d", status["changes"], before, f.ix.Changes())
	}
	// Another library keeps its own index: its path is not indexed in the
	// main library's folder (an upload to My library did that before).
	writable, addable := f.ix.Hooks.RequireWritable, f.ix.Hooks.RequireAddable
	f.ix.Hooks.RequireWritable = func(*http.Request, string) error { return nil } // ada's own library, which she writes
	f.ix.Hooks.RequireAddable = nil
	code, body, _ = f.do("POST", "/api/index/job", map[string]any{"path": "uploads", "library": "u-space-ada"})
	f.ix.Hooks.RequireWritable, f.ix.Hooks.RequireAddable = writable, addable
	if code != 409 || !strings.Contains(fmt.Sprint(body["error"]), "keeps its own index") {
		t.Fatalf("job for another library: %d %v", code, body)
	}
	code, body, _ = f.do("GET", "/api/index/job/12345", nil)
	if code != 404 || body["error"] != "no such job" {
		t.Fatalf("%d %v", code, body)
	}
	if code, body, _ = f.do("POST", "/api/index/dir", map[string]any{}); code != 200 || body["error"] != "path required" {
		t.Fatalf("%d %v", code, body)
	}

	// The log names the jobs.
	_, _, log := f.do("GET", "/api/index/log?lines=200", nil)
	// The job's id is where this start's ids began (jobIDStart).
	if !strings.Contains(log, " build] Building the index: started on") || !strings.Contains(log, "] Syncing changes: done in") {
		t.Fatalf("log:\n%s", log)
	}

	// Where people sign in, the log is its administrators', whole or in
	// part, and so is where it is kept.
	admin := kb.MainAdmin
	for _, may := range []bool{false, true} {
		kb.MainAdmin = func(*http.Request) (bool, string) { return may, "" }
		for _, q := range []string{"", "?lines=5", "?full=1"} {
			if code, _, log := f.do("GET", "/api/index/log"+q, nil); (code == 200) != may || strings.Contains(log, "Building the index") != (may && q != "?lines=5") {
				t.Errorf("administrator %v, log%s: %d %.200s", may, q, code, log)
			}
		}
		if _, body, raw := f.do("GET", "/api/index/status", nil); (body["log"] != nil) != may || strings.Contains(raw, "indexing.log") != may {
			t.Errorf("administrator %v, the log in the status: %v", may, body["log"])
		}
	}
	kb.MainAdmin = admin

	// Deleting needs confirming, and leaves the files.
	if code, body, _ = f.do("DELETE", "/api/index", nil); code != 400 || !strings.Contains(body["error"].(string), "confirm=1") {
		t.Fatalf("%d %v", code, body)
	}
	_, body, _ = f.do("DELETE", "/api/index?confirm=1", nil)
	if j := f.finished(int(body["id"].(float64))); j.State != "done" {
		t.Fatal(j.Error)
	}
	if exists(root) || !exists(filepath.Join(f.kb, "alpha", "more.md")) {
		t.Fatal("delete")
	}
}

func TestCancelQueuedAndRunning(t *testing.T) {
	f := newFixture(t)
	hold := filepath.Join(t.TempDir(), "hold")
	write(t, hold, "")
	f.ix.holdFile = hold
	b, _ := f.ix.StartBuild()
	if again, _ := f.ix.StartBuild(); again.ID != b.ID {
		t.Fatal("a second build request gets the first")
	}
	q, _ := f.ix.Enqueue("alpha")
	end := time.Now().Add(30 * time.Second)
	for {
		j, _ := f.ix.Job(b.ID)
		if j.Phases[2].State == "running" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("not held")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if j, _ := f.ix.Cancel(q.ID); j.State != "cancelled" {
		t.Fatalf("queued: %s", j.State)
	}
	if n := f.ix.CancelAll(); n != 1 {
		t.Fatalf("stopped %d", n)
	}
	j := f.finished(b.ID)
	if j.State != "cancelled" || *j.Phases[2].Note != "stopped" {
		t.Fatalf("%s %+v", j.State, j.Phases[2])
	}
	st := f.ix.Status()["\x00ordered"].(ordered)
	m := map[string]any{}
	for _, kv := range st {
		m[kv[0].(string)] = kv[1]
	}
	if m["incomplete"] != true || m["lastError"].(*string) != nil {
		t.Fatalf("status %v", m)
	}
	os.Remove(hold)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" || j.Label != "Updating the index" {
		t.Fatalf("%s %s", j.State, j.Label)
	}
}

func mustBuild(t *testing.T, ix *Indexer) IndexJob {
	j, err := ix.StartBuild()
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestHistory(t *testing.T) {
	f := newFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatal(j.Error)
	}
	_, body, _ := f.do("POST", "/api/kb/history/capture", nil)
	c := body["captured"].(map[string]any)
	if c["files"].(float64) != 4 {
		t.Fatalf("%v", c)
	}
	_, body, _ = f.do("GET", "/api/kb/history/level?dir=beta", nil)
	if body["available"] != true || fmt.Sprint(body["totals"]) != "map[bytes:72 files:2]" {
		t.Fatalf("%v", body)
	}
	_, body, _ = f.do("GET", "/api/kb/history/diff", nil)
	if body["available"] != false {
		t.Fatalf("%v", body)
	}
	if code, body, _ := f.do("DELETE", "/api/kb/history/snapshot?id=x/..", nil); code != 400 || body["error"] != "snapshot id required" {
		t.Fatalf("%d %v", code, body)
	}
}

func TestDepthChange(t *testing.T) {
	r := func(d Depth, ocr bool, speed string) DepthRecord {
		return DepthRecord{Depth: d, OCR: ocr, MeaningSpeed: speed}
	}
	m := func(d Depth, ocr bool, speed, model string) DepthRecord {
		return DepthRecord{Depth: d, OCR: ocr, MeaningSpeed: speed, EmbedModel: model}
	}
	cases := []struct {
		was, now DepthRecord
		want     string
	}{
		{r("names", false, "standard"), r("text", false, "standard"), "true false text"},
		{r("text", false, "standard"), r("ocr", true, "standard"), "true false OCR"},
		{r("names", false, "standard"), r("meaning-documents", true, "standard"), "true true text and OCR and search by meaning"},
		{r("ocr", true, "standard"), r("meaning-documents", true, "standard"), "false true search by meaning"},
		{r("meaning-full", true, "standard"), r("text", false, "standard"), "false false "},
		{r("meaning-documents", true, "standard"), r("meaning-documents", true, "faster"), "false true search by meaning"},
		{r("meaning-documents", true, "standard"), r("meaning-full", true, "standard"), "false true search by meaning"},
		{r("meaning-full", true, "standard"), r("meaning-whole", true, "standard"), "false true search by meaning"},
		{r("meaning-whole", true, "standard"), r("meaning-full", true, "standard"), "false false "},
		// The endpoint model is part of what the meaning pass reads: a
		// change re-embeds the whole folder, and clearing it does too.
		{m("meaning-documents", true, "standard", ""), m("meaning-documents", true, "standard", "BAAI/bge-small-en-v1.5"), "false true search by meaning"},
		{m("meaning-documents", true, "standard", "BAAI/bge-small-en-v1.5"), m("meaning-documents", true, "standard", "BAAI/bge-base-en-v1.5"), "false true search by meaning"},
		{m("meaning-documents", true, "standard", "BAAI/bge-small-en-v1.5"), m("meaning-documents", true, "standard", ""), "false true search by meaning"},
		// With search by meaning off, a model change runs nothing.
		{m("text", false, "standard", "BAAI/bge-small-en-v1.5"), m("text", false, "standard", ""), "false false "},
	}
	for _, c := range cases {
		ch := DepthChangeOf(c.was, c.now)
		if got := fmt.Sprintf("%v %v %s", ch.Text, ch.Meaning, ch.Label); got != c.want {
			t.Errorf("%v to %v: %s, want %s", c.was, c.now, got, c.want)
		}
	}
	if DepthChangeOf(r("text", false, "standard"), r("text", false, "standard")) != nil {
		t.Error("same record")
	}
	// A change of the file types left out reads the text again, and the
	// meaning with it; at names there is no text to read.
	iso := []string{".iso"}
	for _, c := range []struct {
		was, now DepthRecord
		want     string
	}{
		{r("text", false, "standard"), r("text", false, "standard").With(nil, iso), "true false the file types left out"},
		{r("meaning-documents", true, "standard").With(nil, iso), r("meaning-documents", true, "standard"), "true true the file types left out and search by meaning"},
		{r("names", false, "standard"), r("names", false, "standard").With(nil, iso), "false false "},
	} {
		ch := DepthChangeOf(c.was, c.now)
		if got := fmt.Sprintf("%v %v %s", ch.Text, ch.Meaning, ch.Label); got != c.want {
			t.Errorf("%v to %v: %s, want %s", c.was, c.now, got, c.want)
		}
	}
	if DepthChangeOf(r("text", false, "standard").With(nil, iso), r("text", false, "standard").With(nil, []string{".iso"})) != nil {
		t.Error("same types")
	}
	// A folder name newly listed is taken out of the index; one no longer
	// listed is the scan's to find. A record from before lists none, so
	// every name listed now is new to it.
	git := []string{".git"}
	ch := DepthChangeOf(r("text", false, "standard").With(git, nil), r("text", false, "standard").With([]string{".git", ".snapshot"}, nil))
	if !ch.Work() || ch.Text || ch.Meaning || !ch.Lists || !slices.Equal(ch.LeftOut, []string{".snapshot"}) || ch.Label != "the folders left out" {
		t.Errorf("newly listed: %+v", ch)
	}
	if ch = DepthChangeOf(r("text", false, "standard").With([]string{".git", ".snapshot"}, nil), r("text", false, "standard").With(git, nil)); ch.Work() {
		t.Errorf("no longer listed: %+v", ch)
	}
	if ch = DepthChangeOf(r("text", false, "standard"), r("text", false, "standard").With(git, nil)); !slices.Equal(ch.LeftOut, git) {
		t.Errorf("a record from before: %+v", ch)
	}
	var none *DepthChange
	if none.Work() {
		t.Error("no change has work")
	}
	// The record keeps them; one written before has none.
	file := filepath.Join(t.TempDir(), "depth.json")
	WriteDepthRecord(file, r("text", false, "standard").With(git, iso))
	if got := ReadDepthRecord(file); got == nil || !slices.Equal(got.SkipTypes, iso) || !slices.Equal(got.SkipDirs, git) {
		t.Errorf("read back: %v", got)
	}
	os.WriteFile(file, []byte(`{"depth":"text","ocr":false,"meaningSpeed":"standard"}`), 0o644)
	if got := ReadDepthRecord(file); got == nil || DepthChangeOf(*got, r("text", false, "standard").With(nil, nil)) != nil {
		t.Errorf("an earlier record: %v", got)
	}
}

// An endpoint model change is a change of what search by meaning reads,
// even when the depth, OCR and speed are unchanged: #1126's skip-list
// comparison must not take it for the same record.
func TestDepthChangeEmbedModel(t *testing.T) {
	rec := func(model string) DepthRecord {
		return DepthRecord{Depth: DepthMeaningDocuments, OCR: true, MeaningSpeed: "standard", EmbedModel: model}
	}
	for _, c := range [][2]string{
		{"", "BAAI/bge-base-en-v1.5"},
		{"BAAI/bge-small-en-v1.5", "BAAI/bge-base-en-v1.5"},
		{"BAAI/bge-small-en-v1.5", ""},
	} {
		ch := DepthChangeOf(rec(c[0]), rec(c[1]))
		if ch == nil {
			t.Fatalf("%q to %q: no change", c[0], c[1])
		}
		if ch.Text || !ch.Meaning || ch.Lists || len(ch.LeftOut) > 0 || ch.Label != "search by meaning" {
			t.Errorf("%q to %q: %+v", c[0], c[1], ch)
		}
		if !ch.Work() {
			t.Errorf("%q to %q: no work", c[0], c[1])
		}
	}
	if DepthChangeOf(rec("BAAI/bge-base-en-v1.5"), rec("BAAI/bge-base-en-v1.5")) != nil {
		t.Error("same model: a change")
	}
	// Alongside a folder newly left out it is not only a lists change.
	ch := DepthChangeOf(rec("a").With(nil, nil), rec("b").With([]string{".snapshot"}, nil))
	if !ch.Meaning || ch.Lists || !slices.Equal(ch.LeftOut, []string{".snapshot"}) || ch.Label != "the folders left out and search by meaning" {
		t.Errorf("with a new folder left out: %+v", ch)
	}
	// The record keeps the model beside the skip lists.
	file := filepath.Join(t.TempDir(), "depth.json")
	WriteDepthRecord(file, rec("a").With([]string{".git"}, []string{".iso"}))
	if got := ReadDepthRecord(file); got == nil || got.EmbedModel != "a" || !slices.Equal(got.SkipDirs, []string{".git"}) || !slices.Equal(got.SkipTypes, []string{".iso"}) {
		t.Errorf("read back: %+v", got)
	}
}

func TestMeaningArgs(t *testing.T) {
	cases := map[MeaningLevel]string{
		"off":       "[]",
		"documents": "[--max-chunks 4 --documents-only]",
		"full":      "[]",
		"whole":     "[--max-chunks 1000]",
	}
	for level, want := range cases {
		if got := fmt.Sprint(MeaningArgs(level, "standard")); got != want {
			t.Errorf("%s: %s, want %s", level, got, want)
		}
	}
	if got := fmt.Sprint(MeaningArgs("whole", "faster")); got != "[--max-chunks 1000 --max-tokens 128]" {
		t.Errorf("whole, faster: %s", got)
	}
	if _, _, m := DepthParts(DepthMeaningWhole); m != "whole" {
		t.Errorf("meaning-whole: meaning %s", m)
	}
}

func TestSyncSteps(t *testing.T) {
	indexed := map[string]bool{"a": true, "a/b": true, "c": true}
	got := SyncSteps([]string{"a", "a/b", "a/new", "a/new/deep", "c", "d", "d/e"}, func(rel string) bool { return indexed[rel] })
	want := []SyncStep{{Rel: "a", Alone: true}, {Rel: "a/b", Alone: true}, {Rel: "a/new"}, {Rel: "c", Alone: true}, {Rel: "d"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSweepStateKeyOrder(t *testing.T) {
	s := sweepState{m: map[string]float64{}}
	for _, k := range []string{".", "b", "2024", "a", "10", "007"} {
		s.set(k, 1)
	}
	b, _ := s.MarshalJSON()
	// JSON.stringify writes array-index keys first, ascending.
	if string(b) != `{"10":1,"2024":1,".":1,"b":1,"a":1,"007":1}` {
		t.Fatal(string(b))
	}
}

func TestDeniedLines(t *testing.T) {
	err := "Error: Could not open directory \"/kb/private\": Permission denied\nmkdir /ix/db.db failure: 13 Permission denied\n"
	if got := DeniedPaths(err); fmt.Sprint(got) != "[/kb/private]" {
		t.Fatal(got)
	}
	if !OnlyDenied(err) || OnlyDenied(err+"Error: disk full\n") {
		t.Fatal("onlyDenied")
	}
	if got := unmadeIndexDirs("mkdir /ix/a/b/db.db failure: 13 Permission denied\n"); fmt.Sprint(got) != "[/ix/a/b]" {
		t.Fatal(got)
	}
}

func TestFmtMs(t *testing.T) {
	for ms, want := range map[int64]string{5: "5 ms", 1500: "1.5 s", 119_999: "120.0 s", 125_400: "2 min 5 s"} {
		if got := fmtMs(ms); got != want {
			t.Errorf("%d: %q, want %q", ms, got, want)
		}
	}
	if enUS(1234567) != "1,234,567" || enUS(12) != "12" {
		t.Error(enUS(1234567))
	}
}

// Each change to the index is counted, for the status.
func TestAfterChangeCounts(t *testing.T) {
	ix := &Indexer{}
	seen := ""
	ix.OnChange(func(rel string) { seen = rel })
	ix.afterChange("alpha")
	ix.afterChange("")
	if ix.Changes() != 2 || seen != "" {
		t.Fatalf("changes %d, last %q", ix.Changes(), seen)
	}
}

// TestIndexOnLaunch: the file a launch leaves starts one full index and is
// taken, so starting again does not index again.
func TestIndexOnLaunch(t *testing.T) {
	f := newFixture(t)
	f.ix.indexOnLaunch()
	if j := f.ix.CurrentBuild(); j != nil {
		t.Fatalf("an index started with no file: %+v", j)
	}
	write(t, f.ix.P.LaunchMark, "")
	f.ix.indexOnLaunch()
	j := f.ix.CurrentBuild()
	if j == nil {
		t.Fatal("no full index started")
	}
	if _, err := os.Stat(f.ix.P.LaunchMark); !os.IsNotExist(err) {
		t.Fatalf("the file was not taken: %v", err)
	}
	f.finished(j.ID)
	f.ix.indexOnLaunch()
	if again := f.ix.CurrentBuild(); again != nil {
		t.Fatalf("a second start indexed again: %+v", again)
	}
}

// What is still arriving is in no index: not after a build, not after a sync
// of the folder it is in or of the files at the top, and not in a library's.
func TestWhatIsArrivingIsNotIndexed(t *testing.T) {
	f := newFixture(t)
	for _, d := range []string{".studio-upload-1", "alpha/.studio-upload-2", "beta/inner/.studio-transfer-3/sub"} {
		write(t, filepath.Join(f.kb, d, "data"), "arriving\n")
		write(t, filepath.Join(f.kb, d, "part.md"), "arrivingword\n")
	}
	os.Chmod(filepath.Join(f.kb, "alpha/.studio-upload-2"), 0)
	defer os.Chmod(filepath.Join(f.kb, "alpha/.studio-upload-2"), 0o755)
	want := []string{"", "alpha", "beta", "beta/inner"}
	check := func(when, root string) {
		t.Helper()
		var got []string
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if d.Name() == "db.db" {
				rel, _ := filepath.Rel(root, filepath.Dir(p))
				got = append(got, strings.TrimPrefix(rel, "."))
			}
			return nil
		})
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: indexed %q", when, got)
		}
	}
	_, body, _ := f.do("POST", "/api/index/build", map[string]any{})
	if job := f.finished(int(body["id"].(float64))); job.State != "done" {
		t.Fatalf("%s: %v", job.State, job.Error)
	}
	check("build", f.ix.P.GufiIndex)
	if d := f.ix.ReadDenied(); d != nil && len(d.Folders) > 0 {
		t.Fatalf("denied %v", d.Folders)
	}
	// A folder the sync reads again, and the files at the top.
	write(t, filepath.Join(f.kb, "beta", "inner", "more.md"), "more\n")
	write(t, filepath.Join(f.kb, "beta", ".studio-upload-4", "data"), "arriving\n")
	write(t, filepath.Join(f.kb, "new.md"), "new\n")
	later := time.Now().Add(5 * time.Second)
	for _, d := range []string{"", "beta", "beta/inner"} {
		os.Chtimes(filepath.Join(f.kb, d), later, later)
	}
	_, body, _ = f.do("POST", "/api/index/sweep", nil)
	if len(body["changed"].([]any)) == 0 {
		t.Fatalf("sweep %v", body)
	}
	check("sync", f.ix.P.GufiIndex)
	if w := words(t, filepath.Join(f.ix.P.GufiIndex, "beta", "inner", "db.db")); len(w) != 2 {
		t.Fatalf("words %q", w)
	}
	if w := words(t, filepath.Join(f.ix.P.GufiIndex, "db.db")); len(w) != 2 {
		t.Fatalf("words at the top %q", w)
	}
}

// Where everyone who signs in may add to the main library, a person who
// may only add indexes what they added: the browser's upload in batches
// leaves its files to one index job. Changing the index stays the
// writers'.
func TestAnAdderStartsTheIndexJobForWhatTheyAdded(t *testing.T) {
	f := newFixture(t)
	f.a.Providers.Libraries = func(*http.Request, string, string) ([]json.RawMessage, error) {
		return []json.RawMessage{json.RawMessage(`{"id":"kb","label":"Shared library","writable":false,"addOnly":true,"readOnlyWhy":"only its administrators change it"}`)}, nil
	}
	code, body, _ := f.do("POST", "/api/index/job", map[string]any{"path": "alpha"})
	if code != 200 {
		t.Fatalf("an adder's index job: %d %v", code, body)
	}
	f.finished(int(body["id"].(float64)))
	if code, body, _ = f.do("POST", "/api/index/dir", map[string]any{"path": "alpha"}); code != 403 {
		t.Fatalf("an adder's reindex of a folder: %d %v", code, body)
	}
	f.a.Providers.Libraries = func(*http.Request, string, string) ([]json.RawMessage, error) {
		return []json.RawMessage{json.RawMessage(`{"id":"kb","label":"Shared library","writable":false,"readOnlyWhy":"read only for you"}`)}, nil
	}
	if code, body, _ = f.do("POST", "/api/index/job", map[string]any{"path": "alpha"}); code != 403 {
		t.Fatalf("a reader's index job: %d %v", code, body)
	}
}

// phaseStates is a job's phases as id:state, in order.
func phaseStates(j IndexJob) string {
	var s []string
	for _, p := range j.Phases {
		s = append(s, p.ID+":"+p.State)
	}
	return strings.Join(s, " ")
}

// PruneLeftOut takes the folders of names out of an index tree, wherever
// they are, and nothing else.
func TestPruneLeftOut(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"db.db", "a/db.db", "a/.snapshot/db.db", "a/.snapshot/hourly/db.db", "b/c/.snapshot/db.db", "b/c/db.db", ".zfs/db.db", "keep.snapshot/db.db"} {
		write(t, filepath.Join(root, rel), "")
	}
	n, found := PruneLeftOut(root, []string{".snapshot", ".zfs", ".git"})
	if n != 3 || !slices.Equal(found, []string{".snapshot", ".zfs"}) {
		t.Errorf("pruned %d %q", n, found)
	}
	if got := PrunedLine(n, found); got != "took 3 folders named .snapshot, .zfs out of the index, as they are left out now" {
		t.Errorf("line %q", got)
	}
	for rel, want := range map[string]bool{"a": true, "a/.snapshot": false, "b/c": true, "b/c/.snapshot": false, ".zfs": false, "keep.snapshot": true} {
		if _, err := os.Stat(filepath.Join(root, rel)); (err == nil) != want {
			t.Errorf("%s there: %v", rel, err == nil)
		}
	}
}

// A write refused in a library a sync holds says why it is held: its
// folder empty and not the one indexed, most likely a drive not connected.
// "Read only" is for a library the person may not change.
func TestAHeldLibraryRefusesWithItsHeldSentence(t *testing.T) {
	f := newFixture(t)
	const why = "/media/disk is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is."
	quoted, _ := json.Marshal(why)
	f.a.Providers.Libraries = func(*http.Request, string, string) ([]json.RawMessage, error) {
		return []json.RawMessage{
			json.RawMessage(`{"id":"kb","label":"My library","writable":true}`),
			json.RawMessage(`{"id":"disk","label":"Disk","writable":false,"heldWhy":` + string(quoted) + `}`),
			json.RawMessage(`{"id":"ro","label":"Papers","writable":false}`),
		}, nil
	}
	code, body, _ := f.do("POST", "/api/index/job", map[string]any{"path": "alpha", "library": "disk"})
	if code != 403 || body["error"] != why {
		t.Fatalf("an index job in a held library: %d %v", code, body)
	}
	if code, body, _ = f.do("POST", "/api/index/job", map[string]any{"path": "alpha", "library": "ro"}); code != 403 || body["error"] != "Papers is read only" {
		t.Fatalf("an index job in a read only library: %d %v", code, body)
	}
}
