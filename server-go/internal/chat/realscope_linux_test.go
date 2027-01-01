//go:build linux

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// TestRealPikoSearchKeepsToAnUntickedScope is
// TestAnUntickedLibraryIsNotSearchedFromTheNextMessage with the real pw's
// piko: a chat that began with every library, one library unticked, the
// next message sent from piko's view, and the model's search_kb naming that
// library by its id. piko calls the Studio's tool over its MCP server, as
// in a chat; the tool searches nothing there and says so, and the session
// got the person's words as typed with the Scope after them. PIKO_REAL_PW
// names the pw (run it in a network of its own); no sign-in is used or
// made: the model is the test's own.
func TestRealPikoSearchKeepsToAnUntickedScope(t *testing.T) {
	m, base, ws, model := realPiko(t)
	client := pwSites().Daemon.Local()
	c := m.Conv.Create(nil, "")
	tok, err := m.issueChatToken(nil, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	agents, _ := json.Marshal(map[string]any{"studio": map[string]any{
		"description": "ACTIVATE Studio chat", "prompt": "Use the studio tools.",
		"mcpServers": []any{map[string]any{studioMCPName: map[string]any{"type": "http", "url": base + "/api/mcp", "headers": map[string]any{"Authorization": "Bearer " + tok}}}},
	}})
	const name = "inference-server/stand/bed-coder"
	s, err := client.Call(context.Background(), http.MethodPost, "/v1/sessions", map[string]any{"workspace": ws, "model": name, "remoteControl": false,
		"agent": "studio", "agentsJson": string(agents), "allowedTools": []any{studioToolPrefix + "search_kb"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	session := jsonv.String(jsonv.Path(s, "id"))
	// The chat's first message went with every library.
	m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Site: "local", Session: session, Workspace: ws, Model: name, Library: []string{"all"}})

	b := &scopeBed{t: t, m: m, base: base, chat: c.ID, sess: session}
	if code, out := b.viewPost("/messages", `{"text":"search papers for the survey","sendId":"real-1"}`, scopeOf(allBut("papers"), nil, nil)); code != 200 {
		t.Fatalf("send: %d %s", code, out)
	}
	within(t, 90*time.Second, "the model to read the search's answer", func() bool { return model.answered() != "" })
	got := model.answered()
	t.Logf("search_kb answered: %q", got)
	if !strings.Contains(got, "Not searched: Papers is outside this chat's scope") || strings.Contains(got, "kept in papers") {
		t.Errorf("search_kb in the unticked library: %q", got)
	}
	// piko puts the person's message in its own wrapping; what the Studio
	// sent is their words, then the Scope after relayInstructionsHead.
	first := model.firstUser()
	if !strings.Contains(first, "search papers for the survey"+relayInstructionsHead+"The person changed this chat's Scope") {
		t.Errorf("the session got: %q", first)
	}
}

// searchModel is an OpenAI-compatible model that, asked anything, calls the
// Studio's search_kb for the library papers by its id, then answers with
// what the tool said.
type searchModel struct {
	mu     sync.Mutex
	result string
	user   string
}

func (s *searchModel) answered() string { s.mu.Lock(); defer s.mu.Unlock(); return s.result }
func (s *searchModel) firstUser() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.user
}

func (s *searchModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"id": "bed-coder", "object": "model"}}})
		return
	}
	var q struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	json.NewDecoder(r.Body).Decode(&q)
	text := func(c any) string {
		switch c := c.(type) {
		case string:
			return c
		case []any:
			var out []string
			for _, p := range c {
				if o, ok := p.(map[string]any); ok {
					t, _ := o["text"].(string)
					out = append(out, t)
				}
			}
			return strings.Join(out, " ")
		}
		return ""
	}
	tool, last := "", ""
	for _, t := range q.Tools {
		if strings.HasSuffix(t.Function.Name, "search_kb") {
			tool = t.Function.Name
		}
	}
	for _, mm := range q.Messages {
		if mm.Role == "user" && strings.Contains(text(mm.Content), "search papers") {
			s.mu.Lock()
			if s.user == "" {
				s.user = text(mm.Content)
			}
			s.mu.Unlock()
		}
	}
	if n := len(q.Messages); n > 0 {
		last = q.Messages[n-1].Role
		if last == "tool" {
			s.mu.Lock()
			s.result = text(q.Messages[n-1].Content)
			s.mu.Unlock()
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	chunk := func(c map[string]any) {
		b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion.chunk", "model": "bed-coder", "choices": []any{c}})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	if last != "tool" && tool != "" {
		chunk(map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call_1", "type": "function",
			"function": map[string]any{"name": tool, "arguments": `{"query":"survey","library":"papers"}`}}}}})
		chunk(map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"})
	} else {
		chunk(map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": "Done."}})
		chunk(map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"})
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// realPiko is a module whose machine's pw code daemon is the real pw's
// (PIKO_REAL_PW, in a network of its own), with the eight libraries and a
// model of the test's own (searchModel); ws is a workspace for sessions.
func realPiko(t *testing.T) (m *Module, base, ws string, model *searchModel) {
	t.Helper()
	pw := os.Getenv("PIKO_REAL_PW")
	if pw == "" || pw == "fetch" {
		t.Skip("PIKO_REAL_PW names no pw")
	}
	env, _ := eightFolders(t, "")
	dir, err := os.MkdirTemp("/tmp", "rs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	home, w := filepath.Join(dir, "h"), filepath.Join(dir, "w")
	for _, d := range []string{filepath.Join(home, ".config", "pw"), w} {
		os.MkdirAll(d, 0o700)
	}
	model = &searchModel{}
	ms := httptest.NewServer(model)
	t.Cleanup(ms.Close)
	servers, _ := json.Marshal(map[string]any{"stand": map[string]any{"url": ms.URL + "/v1", "apiKeyEnv": "PIKO_KEY", "models": []any{map[string]any{"id": "bed-coder"}}}})
	os.WriteFile(filepath.Join(home, ".config", "pw", "inference-servers.json"), servers, 0o600)
	penv := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "PIKO_KEY=tok-bed"}
	run := func(args ...string) error {
		cmd := exec.Command(pw, args...)
		cmd.Env, cmd.Dir = penv, home
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%v: %s", err, out)
		}
		return nil
	}
	if err := run("code", "daemon", "start"); err != nil {
		t.Fatalf("the daemon: %v", err)
	}
	t.Cleanup(func() { run("code", "daemon", "stop") })
	socks, _ := filepath.Glob(filepath.Join(home, ".local", "state", "pw", "code-*.sock"))
	if len(socks) != 1 {
		t.Fatalf("the daemon's socket: %v", socks)
	}
	daemon := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.Out.URL.Scheme, r.Out.URL.Host = "http", "daemon" },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socks[0])
		}},
		FlushInterval: -1,
	}
	m, base, _ = pwModuleOn(t, daemon, env)
	var seen [][]string
	m.Tools = scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}
	return m, base, w, model
}

// TestRealPikoFirstMessageHasItsScopeAfterTheTypedWords: a new chat's
// first message, through the chat stream to the real pw's piko, with one
// library in its Scope: the session gets the person's words first and the
// Scope after relayInstructionsHead; its name and its transcript, as the
// Studio reads them, are the person's words.
func TestRealPikoFirstMessageHasItsScopeAfterTheTypedWords(t *testing.T) {
	t.Setenv("PWCODE_MODEL", "inference-server/stand/bed-coder")
	m, base, _, model := realPiko(t)
	t.Setenv("STUDIO_MCP_URL", base+"/api/mcp")
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "library": []any{"papers"},
		"messages": []any{map[string]any{"role": "user", "content": "search papers for the survey"}}})
	link := m.Conv.Get(c.ID).PWCode
	if link == nil || link.Session == "" {
		t.Fatalf("no session: %s", sse)
	}
	within(t, 90*time.Second, "the model to read the search's answer", func() bool { return model.answered() != "" })
	// Searched (GUFI or not), not refused as outside the Scope.
	if got := model.answered(); strings.Contains(got, "outside this chat's scope") {
		t.Errorf("search_kb in the chat's one library: %q", got)
	}
	first := model.firstUser()
	if !strings.Contains(first, "search papers for the survey"+relayInstructionsHead+"The user has scoped this conversation to one library: Papers.") || strings.Contains(first, scopeOpening) || strings.Contains(first, "changed") {
		t.Errorf("the session got: %q", first)
	}
	client := pwSites().Daemon.Local()
	var d *jsonv.Object
	within(t, 30*time.Second, "the session's name", func() bool {
		v, err := client.Call(context.Background(), http.MethodGet, "/v1/sessions/"+link.Session, nil, 0)
		d = jsonv.Obj(v)
		return err == nil && d != nil && jsonv.String(jsonv.Path(d, "name")) != ""
	})
	t.Logf("named %q (auto %q)", jsonv.String(jsonv.Path(d, "name")), jsonv.String(jsonv.Path(d, "autoName")))
	if name := jsonv.String(jsonv.Path(d, "name")); name != "search papers for the survey" {
		t.Errorf("the session's name: %q", name)
	}
	for _, x := range jsonv.Arr(jsonv.Path(d, "history")) {
		if jsonv.String(jsonv.Path(x, "kind")) == "user" {
			if typed := typedOf(jsonv.String(jsonv.Path(x, "text"))); typed != "search papers for the survey" {
				t.Errorf("the transcript's first message, as read: %q", typed)
			}
			break
		}
	}
}
