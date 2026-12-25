//go:build !windows

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A GUFI server whose login runs only gufi_query (a forced command in
// authorized_keys), with an index tree made by GUFI's own tools whose text
// and vectors are in external databases in some folders only. A stand-in
// for the forced command records every command line that reaches it, runs
// it only when it starts with "gufi_query ", and refuses anything else.
// Through the Studio's own routes, as Add a library and the Search and
// Query pages call them: folder browsing, the check of the folder typed in
// the main form, its count, Connect, the library's folders, search by
// name, words and meaning, and the Query page. The one line that is not
// gufi_query is the first session the Studio opens, which the login
// refuses; after a restart on the same data folder, none.

// queryOnlyGufi is a GUFI bin folder with gufi_query (with
// --external-copy), gufi_dir2index and a gufi_sqlite3 with sqlite-vec
// (STUDIO_GUFI_BIN, default /opt/gufi/bin), or the test is skipped.
func queryOnlyGufi(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_query"), "-h").CombinedOutput(); err != nil && len(out) == 0 || !strings.Contains(string(out), "--external-copy") {
		t.Skipf("no gufi_query with --external-copy in %s", bin)
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skipf("no gufi_sqlite3 with sqlite-vec in %s", bin)
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skipf("no gufi_dir2index in %s", bin)
	}
	return bin
}

// unitVector is a 384-float vector with a one in dimension d.
func unitVector(d int) []byte {
	b := make([]byte, 384*4)
	binary.LittleEndian.PutUint32(b[d*4:], math.Float32bits(1))
	return b
}

type oneDirection struct{ d int }

func (o oneDirection) Present() bool { return true }
func (o oneDirection) Embed(context.Context, []string) ([][]byte, error) {
	return [][]byte{unitVector(o.d)}, nil
}

// extTree indexes src with gufi_dir2index and writes GUFI's external
// databases (ext_assets, ext_bm25, ext_vectors in an ext_ur.db) beside the
// db.db of the folders text names, and in no other.
func extTree(t *testing.T, bin, home string, files map[string]string, vecs map[string]int, withExt map[string]bool) string {
	t.Helper()
	src := filepath.Join(home, "papers")
	for name, text := range files {
		p := filepath.Join(src, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	idx := filepath.Join(home, "gufi-index")
	os.MkdirAll(idx, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree := filepath.Join(idx, "papers")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	for dir := range withExt {
		var text, vec []string
		for name, body := range files {
			if filepath.Dir(name) != dir {
				continue
			}
			base := filepath.Base(name)
			text = append(text, "WHEN "+quote(base)+" THEN "+quote(body))
			if d, ok := vecs[name]; ok {
				vec = append(vec, "WHEN "+quote(base)+" THEN X'"+hex.EncodeToString(unitVector(d))+"'")
			}
		}
		sort.Strings(text)
		sort.Strings(vec)
		db := filepath.Join(tree, dir, "db.db")
		sql := "CREATE TABLE ext_assets (asset_id TEXT, inode TEXT, mtime INT64, extra_info TEXT, component_type TEXT, outer_file_uuid TEXT);" +
			"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, chunk_sequence UNINDEXED, content);" +
			"CREATE TABLE ext_vectors (inode TEXT, mtime INT64, vector_model_name TEXT, vector_native_dimensions INT, chunk_content TEXT, embedding BLOB);" +
			"ATTACH " + quote(db) + " AS t;" +
			"INSERT INTO ext_assets SELECT name, CAST(inode AS TEXT), mtime, 'fs', 'file', name FROM t.entries WHERE type = 'f';" +
			"INSERT INTO ext_bm25 SELECT CAST(inode AS TEXT), mtime, 'fs', name, name, 0, CASE name " + strings.Join(text, " ") + " END FROM t.entries WHERE type = 'f';"
		if len(vec) > 0 {
			sql += "INSERT INTO ext_vectors SELECT CAST(inode AS TEXT), mtime, 'sentence-transformers/all-MiniLM-L6-v2', 384, name, CASE name " + strings.Join(vec, " ") + " END FROM t.entries WHERE type = 'f' AND (CASE name " + strings.Join(vec, " ") + " END) IS NOT NULL;"
		}
		if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(tree, dir, "ext_ur.db"), sql).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("ext db in %s: %v %s", dir, err, out)
		}
	}
	return tree
}

// forcedHost is the recording stand-in. Each command it is given is
// written to its own file in log, numbered in the order it came, so
// commands that run side by side are never mixed in the record.
type forcedHost struct {
	log  string
	home string
	bin  string
	n    *atomic.Int64
}

func (f forcedHost) spawn(site, key, command string) *exec.Cmd {
	cmd := exec.Command("bash", "-c", `printf '%s' "$CMD" > "$REC"
case "$CMD" in "gufi_query "*) eval "$CMD" ;; *) echo "This account runs only gufi_query." >&2; exit 1 ;; esac`)
	rec := filepath.Join(f.log, fmt.Sprintf("%08d", f.n.Add(1)))
	cmd.Env = []string{"HOME=" + f.home, "PATH=" + f.bin + ":/usr/bin:/bin", "CMD=" + command, "REC=" + rec}
	return cmd
}

// lines are the command lines that reached the host, from the n-th on.
func (f forcedHost) lines(from int) []string {
	names, _ := filepath.Glob(filepath.Join(f.log, "*"))
	sort.Strings(names)
	var out []string
	for _, n := range names {
		if b, err := os.ReadFile(n); err == nil {
			out = append(out, string(b))
		}
	}
	if from > len(out) {
		return nil
	}
	return out[from:]
}

type studio struct {
	t *testing.T
	s *Server
}

func (s studio) call(method, u string, body any) (int, map[string]any) {
	s.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, u, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.s.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	if m == nil {
		m = map[string]any{"raw": w.Body.String()}
	}
	return w.Code, m
}

// newStudio is a Studio over dir, whose remote sessions reach the stand-in.
func newStudio(t *testing.T, dir string, host forcedHost) studio {
	t.Helper()
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "GUFI_BIN": filepath.Join(dir, "no-local-gufi"),
		"STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1", "STUDIO_WEB_DIST": filepath.Join(dir, "web")}
	for _, d := range []string{env["KB_ROOT"], env["INDEX_BASE"], env["STUDIO_WEB_DIST"]} {
		os.MkdirAll(d, 0o755)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	pool, _ := remote.Shared(a, func() remote.Options {
		return remote.Options{IndexBase: cfg.IndexBase, Getenv: func(string) string { return "" }, Spawn: host.spawn,
			SSHLocal: func([]string, time.Duration) remote.LocalResult { return remote.LocalResult{Code: 255} }}
	})
	t.Cleanup(pool.Close)
	s := NewWithApp(cfg, slog.New(slog.DiscardHandler), a, nil, nil)
	quietAtEnd(t, a)
	search.Of(a).Embed = oneDirection{7}
	return studio{t: t, s: s}
}

func TestQueryOnlyGufiServerEndToEnd(t *testing.T) {
	bin := queryOnlyGufi(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	dir := t.TempDir()
	home := filepath.Join(dir, "gufi-host")
	files := map[string]string{
		"heron.txt":       "the heron colony nests by the river",
		"a/kestrel.txt":   "kestrel survey of the moor",
		"a/b/budget.txt":  "budget for the river observatory",
		"d/notes.txt":     "notes on nothing in particular",
		"a/b/c/osprey.md": "osprey sightings at the reservoir",
	}
	// Ext dbs in a, a/b and a/b/c; none at the top or in d.
	tree := extTree(t, bin, home, files, map[string]int{"a/kestrel.txt": 3, "a/b/budget.txt": 7}, map[string]bool{"a": true, "a/b": true, "a/b/c": true})
	plain := filepath.Join(home, "plain")
	os.MkdirAll(filepath.Join(plain, "sub"), 0o755)
	host := forcedHost{log: filepath.Join(dir, "forced"), home: home, bin: bin, n: new(atomic.Int64)}
	if err := os.Mkdir(host.log, 0o700); err != nil {
		t.Fatal(err)
	}
	s := newStudio(t, dir, host)
	dest := "me@gufi-host"
	reach := func(m map[string]any) map[string]any {
		m["destination"] = dest
		return m
	}
	folders := func(st studio, p string) (int, map[string]any) {
		return st.call("GET", "/api/user-libraries/folders?destination="+url.QueryEscape(dest)+"&path="+url.QueryEscape(p), nil)
	}

	// First contact: the folder list, the check and the count, side by
	// side, as the dialog sends them.
	var wg sync.WaitGroup
	var listCode, checkCode, countCode int
	var list, check, count map[string]any
	wg.Add(3)
	go func() { defer wg.Done(); listCode, list = folders(s, "") }()
	go func() {
		defer wg.Done()
		checkCode, check = s.call("POST", "/api/user-libraries/space/test", reach(map[string]any{"sourceRoot": tree}))
	}()
	go func() {
		defer wg.Done()
		countCode, count = s.call("POST", "/api/user-libraries/space/count", reach(map[string]any{"sourceRoot": tree}))
	}()
	wg.Wait()
	if listCode != 409 || !regexp.MustCompile(`runs only gufi_query for your login, so its folders are listed only inside a GUFI index\. Type the absolute path`).MatchString(fmt.Sprint(list["error"])) {
		t.Errorf("folders of the home: %d %v", listCode, list)
	}
	if checkCode != 200 || check["ok"] != true || check["queryOnly"] != true || check["shell"] != false {
		t.Fatalf("the main form's check: %d %v", checkCode, check)
	}
	stepDetail := func(m map[string]any, name string) string {
		for _, s := range m["steps"].([]any) {
			if st := s.(map[string]any); st["name"] == name {
				return fmt.Sprint(st["detail"])
			}
		}
		return ""
	}
	if d := stepDetail(check, "ssh"); !strings.Contains(d, "runs only gufi_query, so a folder cannot be indexed there") || strings.Contains(d, "failed") {
		t.Errorf("ssh step: %q", d)
	}
	if d := stepDetail(check, "index"); !regexp.MustCompile(`^A GUFI index of 5 directories and 5 files, with its text in GUFI's external databases`).MatchString(d) {
		t.Errorf("index step: %q", d)
	}
	if countCode != 200 || count["count"] != nil {
		t.Errorf("count: %d %v", countCode, count)
	}

	// Browsing inside the index, and above it.
	if code, l := folders(s, tree); code != 200 || fmt.Sprint(l["entries"]) != "[map[name:a] map[name:d]]" {
		t.Errorf("folders of the index: %d %v", code, l)
	}
	if code, l := folders(s, filepath.Dir(tree)); code != 200 || fmt.Sprint(l["entries"]) != "[map[name:papers]]" {
		t.Errorf("folders above the index: %d %v", code, l)
	}
	if code, l := folders(s, plain); code != 409 || !strings.Contains(fmt.Sprint(l["error"]), "holds no GUFI index") {
		t.Errorf("folders of a plain folder: %d %v", code, l)
	}
	if code, l := folders(s, "~/gufi-index"); code != 409 || !strings.Contains(fmt.Sprint(l["error"]), "Type the absolute path") {
		t.Errorf("folders under ~: %d %v", code, l)
	}

	// ~ and a folder that is not an index: one plain line each.
	_, c := s.call("POST", "/api/user-libraries/space/test", reach(map[string]any{"sourceRoot": "~/gufi-index/papers"}))
	if c["ok"] != false || c["queryOnly"] != true || stepDetail(c, "index") != "me@gufi-host runs only gufi_query, so ~ cannot be read there. Type the absolute path of the index." {
		t.Errorf("~: %v", c)
	}
	_, c = s.call("POST", "/api/user-libraries/space/test", reach(map[string]any{"sourceRoot": plain}))
	if c["ok"] != false || !strings.HasPrefix(stepDetail(c, "index"), plain+" is not the top of a GUFI index. me@gufi-host runs only gufi_query, so it can only connect an existing GUFI index") {
		t.Errorf("not an index: %q", stepDetail(c, "index"))
	}

	// Connect, as the main form sends it.
	code, added := s.call("POST", "/api/user-libraries/ssh", reach(map[string]any{"indexRoot": tree, "label": "Papers"}))
	if code != 200 {
		t.Fatalf("connect: %d %v", code, added)
	}
	id := fmt.Sprint(added["id"])

	searchHits := func(st studio, q string) []string {
		t.Helper()
		code, r := st.call("GET", "/api/search?library="+url.QueryEscape(id)+"&q="+url.QueryEscape(q), nil)
		if code != 200 {
			t.Fatalf("search %q: %d %v", q, code, r)
		}
		var out []string
		hits, _ := r["hits"].([]any)
		for _, h := range hits {
			m := h.(map[string]any)
			kinds := []string{}
			if ks, ok := m["kinds"].([]any); ok {
				for _, k := range ks {
					kinds = append(kinds, fmt.Sprint(k))
				}
			}
			sort.Strings(kinds)
			out = append(out, fmt.Sprint(m["name"])+" "+strings.Join(kinds, ","))
		}
		sort.Strings(out)
		return out
	}
	check3 := func(st studio, what string) {
		t.Helper()
		if got := strings.Join(searchHits(st, "osprey"), "|"); !regexp.MustCompile(`osprey\.md \S*name`).MatchString(got) {
			t.Errorf("%s: by name: %v", what, got)
		}
		if got := strings.Join(searchHits(st, "moor"), "|"); !strings.Contains(got, "kestrel.txt fts") {
			t.Errorf("%s: by words in the ext dbs: %v", what, got)
		}
		if got := searchHits(st, "observatory funding"); len(got) == 0 || !strings.Contains(strings.Join(got, "|"), "budget.txt") || !strings.Contains(strings.Join(got, "|"), "vector") {
			t.Errorf("%s: by meaning in the ext dbs: %v", what, got)
		}
		code, q := st.call("POST", "/api/query", map[string]any{"library": id, "builder": map[string]any{"source": "files",
			"filters": []any{map[string]any{"field": "text", "op": "match", "value": "river"}}, "groupBy": "none", "sort": "name", "dir": "asc", "limit": 10}})
		if code != 200 || !strings.Contains(fmt.Sprint(q["rows"]), "budget.txt") {
			t.Errorf("%s: the Query page: %d %v", what, code, q)
		}
		code, tr := st.call("GET", "/api/kb/tree?library="+url.QueryEscape(id)+"&path=a", nil)
		if code != 200 || !strings.Contains(fmt.Sprint(tr["entries"]), "kestrel.txt") {
			t.Errorf("%s: the library's folders: %d %v", what, code, tr)
		}
	}
	check3(s, "connected")
	// The libraries list counts and probes it.
	if code, _ := s.call("GET", "/api/libraries", nil); code != 200 {
		t.Errorf("libraries list: %d", code)
	}

	lines := host.lines(0)
	var other []string
	for _, l := range lines {
		if !strings.HasPrefix(l, "gufi_query ") {
			other = append(other, l)
		}
	}
	if len(other) != 1 || !strings.HasPrefix(other[0], "bash -c 'eval ") {
		t.Errorf("one refused session, and gufi_query alone after it; not gufi_query: %d", len(other))
		for _, l := range other {
			t.Logf("  %.160s", l)
		}
	}
	if len(lines) < 10 {
		t.Errorf("only %d commands reached the host", len(lines))
	}
	// Among them, the count of the tree's external databases (with
	// --external-copy, -J and -G) and its version.
	var counted, version bool
	for _, l := range lines {
		counted = counted || strings.Contains(l, " --external-copy ") && strings.Contains(l, " -J ") && strings.Contains(l, " -G ")
		version = version || l == "gufi_query --version"
	}
	if !counted || !version {
		t.Errorf("the count of external databases ran: %v; the version check: %v", counted, version)
	}
	if os.Getenv("STUDIO_TEST_LOG_COMMANDS") != "" {
		for _, l := range lines {
			t.Logf("%.150s", l)
		}
	}

	// After a restart on the same data folder: gufi_query alone.
	seen := len(lines)
	again := newStudio(t, dir, host)
	if code, _ := folders(again, tree); code != 200 {
		t.Errorf("folders after a restart: %d", code)
	}
	if _, c := again.call("POST", "/api/user-libraries/space/test", reach(map[string]any{"sourceRoot": tree})); c["queryOnly"] != true || c["ok"] != true {
		t.Errorf("check after a restart: %v", c)
	}
	check3(again, "after a restart")
	for _, l := range host.lines(seen) {
		if !strings.HasPrefix(l, "gufi_query ") {
			t.Errorf("after a restart, not gufi_query: %.160s", l)
		}
	}
}
