package kb

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// stopRig is a files module with the app whose stop is under test.
type stopRig struct {
	a        *app.App
	root, ix string
	mux      *http.ServeMux
}

func newStopRig(t *testing.T) *stopRig {
	t.Helper()
	root, ix := t.TempDir(), t.TempDir()
	env := map[string]string{"KB_ROOT": root, "INDEX_BASE": ix, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(ix, "no-gufi")}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	was := Default
	Register(mux, a)
	t.Cleanup(func() { Default = was })
	return &stopRig{a: a, root: root, ix: ix, mux: mux}
}

func (r *stopRig) serve(req *http.Request) (int, map[string]any) {
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func saveReq(p, base string, body io.Reader) *http.Request {
	v := url.Values{"path": {p}, "base": {base}}
	req := httptest.NewRequest("PUT", "/api/kb/text?"+v.Encode(), body)
	req.Header.Set("Content-Type", "application/octet-stream")
	return req
}

// drain runs the Studio's stop, and says when it has ended.
func (r *stopRig) drain() chan struct{} {
	done := make(chan struct{})
	go func() {
		r.a.Drain("SIGTERM", 0)
		close(done)
	}()
	return done
}

// A save under way when the stop begins is waited for, and the file holds
// all of the new text; a save asked for once the stop has begun is
// refused with words the editor shows beside the text it keeps, and the
// file is left as it was.
func TestASaveUnderWayIsWaitedForAndANewOneIsRefused(t *testing.T) {
	r := newStopRig(t)
	os.WriteFile(filepath.Join(r.root, "plan.md"), []byte("one\n"), 0o644)
	body, send := io.Pipe()
	saved := make(chan int, 1)
	go func() {
		c, _ := r.serve(saveReq("plan.md", TextVersion([]byte("one\n")), body))
		saved <- c
	}()
	send.Write([]byte("the first half, "))
	stopped := r.drain()
	// The stop has begun once a new save is refused.
	var c int
	var b map[string]any
	var name string
	for n, deadline := 0, time.Now().Add(5*time.Second); time.Now().Before(deadline); n++ {
		name = "other" + strconv.Itoa(n) + ".md"
		if c, b = r.serve(saveReq(name, NoBase, strings.NewReader("x"))); c == 503 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if c != 503 || !strings.Contains(b["error"].(string), "not saved. Your text is still here") {
		t.Fatalf("a save after the stop began: %d %v", c, b)
	}
	if _, err := os.Stat(filepath.Join(r.root, name)); err == nil {
		t.Error("the refused save made its file")
	}
	select {
	case <-stopped:
		t.Fatal("the stop ended while a save was under way")
	case <-time.After(300 * time.Millisecond):
	}
	send.Write([]byte("the second half\n"))
	send.Close()
	if c := <-saved; c != 200 {
		t.Fatalf("the save under way: %d", c)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the stop did not end once the save had")
	}
	if got, _ := os.ReadFile(filepath.Join(r.root, "plan.md")); string(got) != "the first half, the second half\n" {
		t.Fatalf("plan.md holds %q", got)
	}
}

// Each kind of change to the files is refused once the stop has begun,
// and says what was not done.
func TestEveryChangeIsRefusedOnceTheStopHasBegun(t *testing.T) {
	r := newStopRig(t)
	os.MkdirAll(filepath.Join(r.root, "notes"), 0o755)
	os.WriteFile(filepath.Join(r.root, "notes", "a.md"), []byte("a"), 0o644)
	<-r.drain()
	js := func(method, p, body string) *http.Request {
		req := httptest.NewRequest(method, p, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		return req
	}
	for _, c := range []struct {
		req  *http.Request
		what string
	}{
		{js("POST", "/api/kb/move", `{"paths":["notes/a.md"],"dest":""}`), "moved"},
		{js("POST", "/api/kb/copy", `{"paths":["notes/a.md"],"dest":""}`), "copied"},
		{js("POST", "/api/kb/rename", `{"path":"notes/a.md","name":"b.md"}`), "renamed"},
		{js("POST", "/api/kb/delete", `{"paths":["notes/a.md"]}`), "deleted"},
		{js("DELETE", "/api/kb/file?path=notes/a.md", ""), "deleted"},
		{js("DELETE", "/api/kb/dir?path=notes", ""), "deleted"},
		{js("POST", "/api/kb/mkdir", `{"path":"plans"}`), "made"},
		{js("POST", "/api/kb/tags", `{"paths":["notes/a.md"],"add":["x"]}`), "labelled"},
	} {
		code, b := r.serve(c.req)
		if code != 503 || !strings.Contains(b["error"].(string), "not "+c.what+". Do it again") {
			t.Errorf("%s %s: %d %v", c.req.Method, c.req.URL.Path, code, b)
		}
	}
	if got, err := os.ReadFile(filepath.Join(r.root, "notes", "a.md")); err != nil || string(got) != "a" {
		t.Errorf("notes/a.md after the refusals: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(r.root, "plans")); err == nil {
		t.Error("the refused mkdir made its folder")
	}
}

// A start removes the copy a stop cut off (as its record in INDEX_BASE
// keeps it), and nothing else: the name the copy was going to take was
// never made.
func TestTheNextStartClearsACopyCutOff(t *testing.T) {
	r := newStopRig(t)
	cut := filepath.Join(r.root, "notes", ".studio-copy-0a1b2c")
	os.MkdirAll(cut, 0o755)
	os.WriteFile(filepath.Join(cut, "half.md"), []byte("half"), 0o644)
	os.WriteFile(filepath.Join(r.root, "notes", "kept.md"), []byte("kept"), 0o644)
	os.MkdirAll(filepath.Join(r.ix, "copies"), 0o700)
	rec, _ := json.Marshal(map[string]string{"path": cut})
	os.WriteFile(filepath.Join(r.ix, "copies", ".studio-copy-0a1b2c.json"), rec, 0o600)
	// A record naming something that is not a copy's is left alone.
	os.WriteFile(filepath.Join(r.ix, "copies", ".studio-copy-ffffff.json"), []byte(`{"path":"`+filepath.Join(r.root, "notes", "kept.md")+`"}`), 0o600)
	// Nothing lists the copy while it is there.
	if code, b := r.serve(httptest.NewRequest("GET", "/api/kb/tree?path=notes&hidden=1", nil)); code != 200 || strings.Contains(jsonText(b), ".studio-copy-") {
		t.Errorf("the listing: %d %v", code, b)
	}
	r.a.Start(t.Context())
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(r.ix, "copies", ".studio-copy-0a1b2c.json")); os.IsNotExist(err) {
			break
		}
	}
	if _, err := os.Stat(cut); !os.IsNotExist(err) {
		t.Errorf("the copy cut off is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.ix, "copies", ".studio-copy-0a1b2c.json")); !os.IsNotExist(err) {
		t.Errorf("its record is still there: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(r.root, "notes", "kept.md")); string(got) != "kept" {
		t.Errorf("kept.md: %q", got)
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
