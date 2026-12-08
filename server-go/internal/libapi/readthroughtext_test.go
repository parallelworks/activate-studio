package libapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A PDF opened through the host named for reading originals shows the
// text the library's index holds as its Indexed text, as one opened at the
// library's own location does: for an index on another system whose login
// runs only gufi_query, and for an index here. The text is in an external
// database in GUFI's common schema (ext_bm25). A text file read through
// that host is still the file. Needs GUFI (STUDIO_GUFI_BIN, default
// /opt/gufi/bin).
func TestReadThroughShowsIndexedText(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	for _, tool := range []string{"gufi_dir2index", "gufi_query", "gufi_sqlite3"} {
		if _, err := os.Stat(filepath.Join(bin, tool)); err != nil {
			t.Skipf("no %s in %s", tool, bin)
		}
	}
	dir := t.TempDir()
	kbRoot, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	os.MkdirAll(kbRoot, 0o755)

	// The files, indexed on the gufi host, with the paper's text in an
	// external database beside the folder's db.db.
	projFiles := filepath.Join(dir, "gufihost", "proj")
	put(t, filepath.Join(projFiles, "paper.pdf"), "%PDF-1.4 not text\n")
	put(t, filepath.Join(projFiles, "notes.md"), "notes on the gufi host\n")
	hourAgo := time.Now().Add(-time.Hour)
	for _, n := range []string{"paper.pdf", "notes.md"} {
		os.Chtimes(filepath.Join(projFiles, n), hourAgo, hourAgo)
	}
	idxParent := filepath.Join(dir, "gufihost", "idx")
	os.MkdirAll(idxParent, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), projFiles, idxParent).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree := filepath.Join(idxParent, "proj")
	sqlite := func(db string, sql ...string) string {
		t.Helper()
		out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), append([]string{db}, sql...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("gufi_sqlite3 %s: %v %s", db, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	row := strings.Split(sqlite(filepath.Join(tree, "db.db"), "SELECT inode || ' ' || mtime FROM entries WHERE name = 'paper.pdf';"), " ")
	if len(row) != 2 {
		t.Fatalf("paper.pdf not in the index: %v", row)
	}
	chunk := func(seq int, text string) string {
		return fmt.Sprintf("INSERT INTO ext_bm25 VALUES (%s, %s, '', 'u', 'a-derived', %d, 0, %d, 0, 0, NULL, NULL, NULL, '%s');", row[0], row[1], seq, len(text), text)
	}
	sqlite(filepath.Join(tree, "ext_all.db"),
		"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, "+
			"chunk_sequence UNINDEXED, start_position UNINDEXED, end_position UNINDEXED, page_start UNINDEXED, page_end UNINDEXED, audio_start_sec UNINDEXED, "+
			"video_start_sec UNINDEXED, video_end_sec UNINDEXED, content);",
		chunk(1, "thermal diffusion results"), chunk(0, "abstract of the paper"))
	const indexed = "abstract of the paper\n\nthermal diffusion results"

	// The originals on the transfer host.
	xferFiles := filepath.Join(dir, "xfer", "papers")
	put(t, filepath.Join(xferFiles, "paper.pdf"), "%PDF-1.4 not text\n")
	put(t, filepath.Join(xferFiles, "notes.md"), "notes on the transfer host\n")
	for _, n := range []string{"paper.pdf", "notes.md"} {
		os.Chtimes(filepath.Join(xferFiles, n), hourAgo, hourAgo)
	}

	b, _ := json.Marshal([]map[string]any{{"id": "here", "label": "Papers here", "indexRoot": tree, "sourceRoot": nil}})
	put(t, filepath.Join(ix, "libraries.json"), string(b))
	h := sha256.Sum256([]byte("single"))
	userDir := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	ub, _ := json.Marshal([]map[string]any{{"id": "u-papers", "label": "Papers", "transport": "ssh", "site": "me@gufi-host", "destination": "me@gufi-host",
		"port": nil, "resource": "x", "sourceDir": projFiles, "sourceRoot": projFiles, "indexRoot": tree, "gufiBin": "",
		"shell": false, "fullText": true, "state": "ready", "run": nil, "error": nil, "builtAt": time.Now().UTC().Format(time.RFC3339), "directories": 1, "files": 2, "scheduler": nil}})
	put(t, filepath.Join(userDir, "libraries.json"), string(ub))
	put(t, filepath.Join(userDir, "owner"), "single")

	const queryOnly = `case "$CMD" in
  gufi_query|"gufi_query "*) eval "$CMD" ;;
  */*) echo "restricted: cannot specify '/' in command names" >&2; exit 1 ;;
  *) echo "This account may run only gufi_query." >&2; exit 1 ;;
esac`
	hosts := map[string]string{"me@gufi-host": queryOnly, "me@xfer": `eval "$CMD"`}
	t.Setenv("HOME", dir)
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "GUFI_BIN": bin, "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	pool, _ := remote.Shared(a, func() remote.Options {
		return remote.Options{IndexBase: ix, Getenv: func(string) string { return "" },
			Spawn: func(site, key, command string) *exec.Cmd {
				script := `echo "ssh: connect to host port 22: Connection refused" >&2; exit 255`
				if sh, err := remote.ParseSSHSite(site); err == nil && sh != nil {
					if s, ok := hosts[sh.Destination]; ok {
						script = s
					}
				}
				c := exec.Command("/bin/sh", "-c", script)
				c.Env = []string{"HOME=" + filepath.Join(dir, "home"), "PATH=" + bin + ":/usr/bin:/bin", "CMD=" + command}
				return c
			},
			SSHLocal: func([]string, time.Duration) remote.LocalResult { return remote.LocalResult{Code: 255} },
		}
	})
	t.Cleanup(pool.Close)
	mux := http.NewServeMux()
	kb.Register(mux, a)
	Register(mux, a)
	call := func(method, u string, body any) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			bb, _ := json.Marshal(body)
			rd = bytes.NewReader(bb)
		}
		r := httptest.NewRequest(method, u, rd)
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}

	for _, id := range []string{"u-papers", "here"} {
		if code, m := call("PUT", "/api/libraries/"+id+"/read-through", map[string]any{"destination": "me@xfer", "root": xferFiles}); code != 200 {
			t.Fatalf("%s: read-through not saved: %d %v", id, code, m)
		}
		code, f := call("GET", "/api/kb/file?library="+id+"&path=paper.pdf", nil)
		if code != 200 || f["content"] != indexed || f["source"] != "extracted" || f["textFrom"] != "index" || f["format"] != "text" {
			t.Errorf("%s: paper.pdf through the transfer host: %d %v", id, code, f)
		}
		if _, stale := f["index"]; stale {
			t.Errorf("%s: an index note on a file no newer than the index: %v", id, f["index"])
		}
		code, f = call("GET", "/api/kb/file?library="+id+"&path=notes.md", nil)
		if code != 200 || f["content"] != "notes on the transfer host\n" || f["source"] != "raw" {
			t.Errorf("%s: notes.md through the transfer host: %d %v", id, code, f)
		}
	}
}
