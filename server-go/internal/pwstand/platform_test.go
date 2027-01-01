//go:build !windows

package pwstand

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const standKey = "key-o-1"

// standConfig is a platform of one account, o, and a signing key.
func standConfig(t *testing.T, dir string) (cfgPath, priv string) {
	t.Helper()
	cfgPath, priv = filepath.Join(dir, "platform.json"), filepath.Join(dir, "jwt.key")
	if err := (&Config{Accounts: []Account{{Name: "o", Key: standKey}}}).Save(cfgPath); err != nil {
		t.Fatal(err)
	}
	if err := Keygen(priv, filepath.Join(dir, "jwt.pub")); err != nil {
		t.Fatal(err)
	}
	return cfgPath, priv
}

// With a wait in its file, the session proxy gives up on a Studio slow to
// answer: a 503 with nothing of the Studio's in it, as the platform's does.
func TestSessionProxyGivesUpOnASlowStudio(t *testing.T) {
	studio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(800 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer studio.Close()
	dir := t.TempDir()
	cfgPath, priv := standConfig(t, dir)
	wait := filepath.Join(dir, "proxy-wait")
	os.WriteFile(wait, []byte("0.3\n"), 0o644)
	px := httptest.NewServer(&SessionProxy{Upstream: studio.URL, Config: cfgPath, Priv: priv, Prefix: "/me/session/o/studio", WaitFile: wait})
	defer px.Close()
	get := func(p string) (int, string) {
		req, _ := http.NewRequest("GET", px.URL+"/me/session/o/studio"+p, nil)
		req.Header.Set("Authorization", "Bearer "+standKey)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if st, b := get("/fast"); st != 200 || b != `{"ok":true}` {
		t.Fatalf("fast: %d %q", st, b)
	}
	if st, b := get("/slow"); st != 503 || b != "" {
		t.Fatalf("slow: %d %q", st, b)
	}
	os.Remove(wait)
	if st, _ := get("/slow"); st != 200 {
		t.Fatalf("no wait: %d", st)
	}
}

// lateEOF holds back the read that finds the end of a request's body, as
// when the proxy's Transport is descheduled between the body's last bytes
// and that read.
type lateEOF struct {
	io.ReadCloser
	left int64
}

func (b *lateEOF) Read(p []byte) (int, error) {
	if b.left <= 0 {
		time.Sleep(30 * time.Millisecond)
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	return n, err
}

// A stream the Studio starts before the proxy's Transport has read the end
// of the request's body is whole: the session proxy keeps the body open
// once the answer starts (full duplex).
func TestSessionProxyStreamAnsweredBeforeTheBodysEndIsWhole(t *testing.T) {
	studio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, ": open\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(60 * time.Millisecond)
		io.WriteString(w, "event: done\ndata: {}\n\n")
	}))
	defer studio.Close()
	cfgPath, priv := standConfig(t, t.TempDir())
	sp := &SessionProxy{Upstream: studio.URL, Config: cfgPath, Priv: priv, Prefix: "/me/session/o/studio"}
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = &lateEOF{ReadCloser: r.Body, left: r.ContentLength}
		sp.ServeHTTP(w, r)
	}))
	defer px.Close()
	body := strings.Repeat("x", 1024)
	for i := 0; i < 3; i++ {
		tr := &http.Transport{}
		req, _ := http.NewRequest("POST", px.URL+"/me/session/o/studio/api/chat/stream", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+standKey)
		res, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		tr.CloseIdleConnections()
		if err != nil || !strings.Contains(string(got), "event: done") {
			t.Fatalf("request %d: the stream was cut: %d %q, %v", i, res.StatusCode, got, err)
		}
	}
}

// The listing's machine record carries sessionGroups and forkMidTurn, as
// the platform's has, so the Code page offers Move to group and Fork while
// a turn runs on a machine of the stand-in as on the platform's.
func TestListingMachineHasGroupsAndForkMidTurn(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "platform.json")
	cfg := &Config{Accounts: []Account{{Name: "o", Key: standKey}}, Clusters: []Cluster{{Owner: "o", Name: "c1"}}}
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(&Platform{Config: cfgPath})
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/api/code/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+standKey)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var got struct {
		Machines []map[string]any `json:"machines"`
	}
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Machines) != 1 {
		t.Fatalf("machines = %v, want one", got.Machines)
	}
	for _, k := range []string{"sessionGroups", "forkMidTurn"} {
		if got.Machines[0][k] != true {
			t.Errorf("machine %s = %v, want true", k, got.Machines[0][k])
		}
	}
}

// The stand-in's model calls the tool a message names ("stand-tool NAME
// {args}"), by its name as offered, says back a tool's answer in short,
// and allows what pw's review asks it to assess.
func TestTheModelCallsANamedTool(t *testing.T) {
	cfgPath, _ := standConfig(t, t.TempDir())
	srv := httptest.NewServer(&Platform{Config: cfgPath})
	defer srv.Close()
	ask := func(body string) string {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+"/api/openai/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+standKey)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	tools := `"tools":[{"type":"function","function":{"name":"Read"}},{"type":"function","function":{"name":"mcp__studio__search_kb"}}]`
	got := ask(`{"messages":[{"role":"user","content":"stand-tool search_kb {\"query\":\"pump\"}"}],` + tools + `}`)
	if !strings.Contains(got, `"name":"mcp__studio__search_kb"`) || !strings.Contains(got, `"arguments":"{\"query\":\"pump\"}"`) || !strings.Contains(got, `"finish_reason":"tool_calls"`) {
		t.Errorf("the call: %s", got)
	}
	// Text parts, and no arguments: an empty object.
	if got := ask(`{"messages":[{"role":"user","content":[{"type":"text","text":"stand-tool search_kb"}]}],` + tools + `}`); !strings.Contains(got, `"arguments":"{}"`) {
		t.Errorf("text parts: %s", got)
	}
	// A tool not offered is not called.
	if got := ask(`{"messages":[{"role":"user","content":"stand-tool list_kb_dir {}"}],` + tools + `}`); strings.Contains(got, "tool_calls") || !strings.Contains(got, "The model answers o: stand-tool list_kb_dir {}") {
		t.Errorf("not offered: %s", got)
	}
	if got := ask(`{"messages":[{"role":"tool","content":"pump.txt\n  The pump margin"}]}`); !strings.Contains(got, `The model read the tool's answer: pump.txt\n  The pump margin`) {
		t.Errorf("the answer: %s", got)
	}
	review := `{"messages":[{"role":"system","content":"Answer with ` + "`outcome`" + ` and risk_level."},{"role":"user","content":"stand-tool search_kb {}"}],` + tools + `}`
	if got := ask(review); strings.Contains(got, "tool_calls") || !strings.Contains(got, `{\"outcome\": \"allow\"}`) {
		t.Errorf("a review: %s", got)
	}
}
