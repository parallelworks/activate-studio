package chat

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
)

// fakeTools is a tool layer with no tools and a fixed prompt.
type fakeTools struct{ base string }

func (f fakeTools) Begin(r *http.Request, in map[string]any) (*Begin, error) {
	b := &Begin{Viewer: &Viewer{ID: "local", Name: "user"}, Meta: Meta{MoreTools: "more_tools"}}
	raw, _ := json.Marshal(in["used"])
	var used []json.RawMessage
	json.Unmarshal(raw, &used)
	for _, u := range used {
		var m struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		json.Unmarshal(u, &m)
		if m.Role != "system" {
			c := m.Content
			b.History = append(b.History, msg(m.Role, c))
		}
	}
	b.System = "SYSTEM"
	return b, nil
}
func (fakeTools) System(*http.Request, bool, bool) (string, error) { return "SYSTEM", nil }
func (fakeTools) Specs(*http.Request, []string, bool, bool, bool, []string) (*Specs, error) {
	return &Specs{}, nil
}
func (fakeTools) Names(_ *http.Request, _ []string, _ bool, names []string) (*Names, error) {
	n := &Names{Allowed: map[string]bool{}, Labels: map[string]string{}, AsksFirst: map[string]bool{}}
	for _, x := range names {
		n.Allowed[x] = true
	}
	return n, nil
}
func (fakeTools) Execute(*http.Request, string, string, ToolCtx) (*Outcome, error) {
	return &Outcome{Result: "r", Summary: "s"}, nil
}
func (fakeTools) Prepare(*http.Request, string, string, string) (*Prepared, error) {
	return &Prepared{}, nil
}
func (fakeTools) Hold(*http.Request, map[string]any) (json.RawMessage, error) { return nil, nil }
func (fakeTools) Answer(*http.Request, map[string]any, *string) (*Answered, error) {
	return &Answered{Why: "no"}, nil
}
func (fakeTools) Held(*http.Request, string) ([]conversations.Holder, error) { return nil, nil }
func (f fakeTools) Access(*http.Request, int) (*Access, error) {
	return &Access{GatewayBase: f.base, DeploymentKey: os.Getenv("PW_API_KEY")}, nil
}

func newTestModule(t *testing.T, env map[string]string) (*Module, *httptest.Server, *fakeGateway, *int32) {
	dir := t.TempDir()
	gw := &fakeGateway{}
	var listings int32
	gs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			atomic.AddInt32(&listings, 1)
		}
		gw.ServeHTTP(w, r)
	}))
	t.Cleanup(gs.Close)
	base := map[string]string{"INDEX_BASE": dir, "KB_ROOT": filepath.Join(dir, "kb"), "PW_API_KEY": "k", "AI_ENABLED": "1", "HOME": dir}
	for k, v := range env {
		base[k] = v
	}
	// A Parallel Works host sets these, which would make the test Studio a
	// deployed one (PersonalInstall false) where a test means one person's
	// own; a test that wants one sets it in env.
	t.Setenv("PW_PLATFORM_HOST", "")
	t.Setenv("STUDIO_APP_BUNDLE", "")
	t.Setenv("STUDIO_PAYLOAD_ROOT", "")
	for k, v := range base {
		t.Setenv(k, v)
	}
	cfg, _ := config.Load(func(k string) string { return base[k] })
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil)
	mux := http.NewServeMux()
	Register(mux, a)
	m := Default
	m.Tools = fakeTools{gs.URL + "/v1"}
	m.setAccess(&Access{GatewayBase: gs.URL + "/v1", DeploymentKey: base["PW_API_KEY"]})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return m, srv, gw, &listings
}

func get(t *testing.T, u string) map[string]any {
	res, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return out
}

func send(t *testing.T, method, u, body string) (int, map[string]any, http.Header) {
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	b, _ := io.ReadAll(res.Body)
	json.Unmarshal(b, &out)
	return res.StatusCode, out, res.Header
}

func TestAIOffAnswersWithoutAModel(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, map[string]string{"AI_ENABLED": "0"})
	sse := post(t, srv.URL, map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": "hi"}}})
	if sse != "event: content\ndata: {\"text\":\"AI features are off in this Studio.\"}\n\nevent: done\ndata: {\"finishReason\":\"stop\",\"model\":null}\n\n" {
		t.Errorf("%q", sse)
	}
	if len(gw.requests) != 0 {
		t.Error("a model was called")
	}
	if out := get(t, srv.URL+"/api/chat/models"); out["error"] != AIOff {
		t.Errorf("models: %v", out)
	}
	if out := get(t, srv.URL+"/api/ai/health"); out["status"] != "off" {
		t.Errorf("health: %v", out)
	}
}

func TestNoCredentialIsASentence(t *testing.T) {
	m, srv, _, _ := newTestModule(t, map[string]string{"PW_API_KEY": ""})
	m.setAccess(&Access{GatewayBase: "http://127.0.0.1:9/v1"})
	sse := post(t, srv.URL, map[string]any{"model": "m", "messages": []any{}})
	if !strings.Contains(sse, "event: error\ndata: {\"message\":\"No model credential. Sign in with ACTIVATE, or add an OpenAI-compatible endpoint, under Settings, Accounts.\",\"kind\":\"credential\"}") {
		t.Errorf("%q", sse)
	}
	if out := get(t, srv.URL+"/api/chat/models"); !strings.HasPrefix(out["error"].(string), "No model credential.") {
		t.Errorf("models: %v", out)
	}
}

func TestStreamPlainAnswerIsRecorded(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{text("Hi ", "there.")})
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	want := "event: content\ndata: {\"text\":\"Hi \"}\n\nevent: content\ndata: {\"text\":\"there.\"}\n\nevent: done\ndata: {\"content\":\"Hi there.\",\"finishReason\":\"stop\",\"model\":\"test-model\",\"messageId\":\"srv-N\"}\n\n"
	if normal(sse) != want {
		t.Errorf("%q", sse)
	}
	c := m.Conv.Get("c1")
	if c == nil || len(c.Messages) != 2 || c.Messages[1].Text() != "Hi there." || deref(c.Messages[1].ParentID) != "u1" {
		t.Fatalf("stored %+v", c)
	}
	var body map[string]any
	json.Unmarshal(gw.requests[0], &body)
	msgs := body["messages"].([]any)
	if !strings.HasPrefix(msgs[0].(map[string]any)["content"].(string), "SYSTEM\n\nToday's date is ") || body["tool_choice"] != "auto" {
		t.Errorf("request %s", gw.requests[0])
	}
}

func TestModelKeyWithSignInOff(t *testing.T) {
	_, srv, _, _ := newTestModule(t, nil)
	if out := get(t, srv.URL+"/api/me/model-key"); out["single"] != true || out["mode"] != "none" || out["sharedHistory"] != true {
		t.Fatalf("status %v", out)
	}
	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{}`); code != 400 || out["error"] != "key required" {
		t.Errorf("empty: %d %v", code, out)
	}
	code, out, h := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-abcdef1234","baseUrl":"https://models.example.org/v1/"}`)
	if code != 200 || out["mode"] != "stored" || out["last4"] != "1234" || out["baseUrl"] != "https://models.example.org/v1" {
		t.Errorf("set: %d %v", code, out)
	}
	if len(h.Values("Set-Cookie")) != 0 {
		t.Error("a cookie was set with sign-in off")
	}
	if code, out, _ := send(t, "DELETE", srv.URL+"/api/me/model-key", ``); code != 200 || out["mode"] != "none" {
		t.Errorf("clear: %d %v", code, out)
	}
	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key/share", `{}`); code != 403 || out["error"] != "not verified" {
		t.Errorf("share: %d %v", code, out)
	}
}

func TestModelListingIsCached(t *testing.T) {
	_, srv, _, listings := newTestModule(t, nil)
	first := get(t, srv.URL+"/api/chat/models")
	second := get(t, srv.URL+"/api/chat/models")
	if n := atomic.LoadInt32(listings); n != 1 {
		t.Errorf("catalog asked %d times", n)
	}
	if len(first["models"].([]any)) != 1 || len(second["models"].([]any)) != 1 {
		t.Errorf("%v %v", first, second)
	}
	m := first["models"].([]any)[0].(map[string]any)
	if m["provider"] != "Served here (local)" || m["name"] != "test-model" {
		t.Errorf("a model without provider fields is not labelled: %v", m)
	}
	get(t, srv.URL+"/api/chat/models?refresh=1")
	if n := atomic.LoadInt32(listings); n != 2 {
		t.Errorf("refresh=1 did not recompute: %d", n)
	}
}

// Citation links in replies, repaired as they stream: the prompt's
// placeholder copied into a path, a path the tools returned written as a
// bare [path], percent-encoding in the text, and a file of another library
// linked without its library. Everything else in brackets stays as written.
func TestCitationRepair(t *testing.T) {
	ctx := func(known map[string]string, library string) *CitationContext {
		if known == nil {
			known = map[string]string{}
		}
		return &CitationContext{Known: known, Library: library}
	}
	check := func(c *CitationContext, cases [][2]string) {
		t.Helper()
		for _, tc := range cases {
			if got := RepairCitations(tc[0], c); got != tc[1] {
				t.Errorf("%s\n got %s\nwant %s", tc[0], got, tc[1])
			}
		}
	}

	check(ctx(nil, ""), [][2]string{
		{"[relative/path/morepics/R&D-2.jpg]", "[morepics/R&D-2.jpg](#open=file:morepics/R%26D-2.jpg)"},
		{"See [relative/path/projects%202024/vendor/spread-tree.pptx].", "See [projects 2024/vendor/spread-tree.pptx](#open=file:projects%202024/vendor/spread-tree.pptx)."},
		{"[relative/path/a b.md](#open=file:relative/path/a%20b.md)", "[a b.md](#open=file:a%20b.md)"},
		{"[the notes](relative/path/notes/a.md)", "[the notes](#open=file:notes/a.md)"},
		{"[relative/path/file (1).pdf]", "[file (1).pdf](#open=file:file%20%281%29.pdf)"},
	})

	// A bare [path] is linked only when the tools returned it.
	check(ctx(map[string]string{"notes/a b.md": ""}, ""), [][2]string{
		{"From [notes/a b.md], and [notes/other.md].", "From [notes/a b.md](#open=file:notes/a%20b.md), and [notes/other.md]."},
		{"[./notes/a b.md]", "[notes/a b.md](#open=file:notes/a%20b.md)"},
		{"[notes/a%20b.md]", "[notes/a b.md](#open=file:notes/a%20b.md)"},
		{"a link to a bare path [here](notes/a b.md)", "a link to a bare path [here](#open=file:notes/a%20b.md)"},
	})

	// A file of another library opens in that library; one no tool returned
	// is in the library the conversation searches.
	check(ctx(map[string]string{"specs/pump.pdf": "archive", "readme.md": ""}, ""), [][2]string{
		{"[specs/pump.pdf]", "[specs/pump.pdf](#open=file:specs/pump.pdf&lib=archive)"},
		{"[specs/pump.pdf](#open=file:specs/pump.pdf)", "[specs/pump.pdf](#open=file:specs/pump.pdf&lib=archive)"},
		{"[specs/pump.pdf](#open=file:specs/pump.pdf&lib=other)", "[specs/pump.pdf](#open=file:specs/pump.pdf&lib=other)"},
		{"[p](#open=file:specs/pump.pdf&q=flow)", "[p](#open=file:specs/pump.pdf&q=flow&lib=archive)"},
		{"[readme.md](#open=file:readme.md)", "[readme.md](#open=file:readme.md)"},
	})
	check(ctx(nil, "shelf"), [][2]string{
		{"[relative/path/x.md]", "[x.md](#open=file:x.md&lib=shelf)"},
		{"[x.md](#open=file:x.md)", "[x.md](#open=file:x.md&lib=shelf)"},
	})
	check(ctx(nil, "all"), [][2]string{{"[x.md](#open=file:x.md)", "[x.md](#open=file:x.md)"}})
	if got := OpenTarget("a.md", "kb", ""); got != "#open=file:a.md" {
		t.Errorf("the main library in a target: %s", got)
	}

	var same [][2]string
	for _, s := range []string{
		"[a.md](#open=file:a.md)", "[1] and [x] and [ ]", "- [ ] a task", "[a.md][1]", "[a.md]: https://example.com/a",
		"![a.md](/api/kb/raw?path=a.md)", "`[a.md]`", "\\[a.md]", "[site](https://example.com/relative/path/x)",
		"[runs](#view=agents:t1)", "arr[i] = [relative/path", "[relative/path.md](#open=file:relative/path.md)",
	} {
		same = append(same, [2]string{s, s})
	}
	check(ctx(map[string]string{"a.md": ""}, ""), same)

	// Streamed in pieces, the text comes out as it would whole, held only
	// while a bracket is open on its line.
	shelf := ctx(map[string]string{"notes/a b.md": "shelf"}, "")
	text := "One [relative/path/x%20y.pdf] two [notes/a b.md] three [t](relative/path/z.md) four [1] five ![i](/x.png) six [open\nline] end [notes/a b.md]"
	whole := RepairCitations(text, shelf)
	if !strings.HasPrefix(whole, "One [x y.pdf](#open=file:x%20y.pdf) two [notes/a b.md](#open=file:notes/a%20b.md&lib=shelf) three [t](#open=file:z.md) four [1]") {
		t.Errorf("whole: %s", whole)
	}
	for i := 1; i < len(text); i++ {
		s := NewCitationStream(shelf)
		if got := s.Push(text[:i]) + s.Push(text[i:]) + s.Flush(); got != whole {
			t.Errorf("split at %d: %s", i, got)
		}
	}
	s := NewCitationStream(shelf)
	for _, step := range [][2]string{
		{"see [notes/a b", "see "},
		{".md] and", "[notes/a b.md](#open=file:notes/a%20b.md&lib=shelf) and"},
		{" [no close\non this line", " [no close\non this line"},
		{" [x", " "},
	} {
		if got := s.Push(step[0]); got != step[1] {
			t.Errorf("push %q: %q, want %q", step[0], got, step[1])
		}
	}
	s.Drop()
	if got := s.Flush(); got != "" {
		t.Errorf("dropped with a retried turn, yet flushed %q", got)
	}
}

func msg(role, content string) llm.Message { return llm.Message{Role: role, Content: &content} }

func TestAttachmentsRoundTrip(t *testing.T) {
	_, srv, _, _ := newTestModule(t, nil)
	var buf strings.Builder
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "../my notes?.txt")
	fw.Write([]byte("hello"))
	mw.Close()
	res, err := http.Post(srv.URL+"/api/chat/attachments", mw.FormDataContentType(), strings.NewReader(buf.String()))
	if err != nil {
		t.Fatal(err)
	}
	var ref map[string]any
	json.NewDecoder(res.Body).Decode(&ref)
	res.Body.Close()
	if ref["filename"] != "my notes_.txt" || ref["size"] != float64(5) || ref["contentType"] == nil {
		t.Fatalf("upload: %d %v", res.StatusCode, ref)
	}
	id := ref["id"].(string)
	if list := get(t, srv.URL+"/api/chat/attachments"); list["total"] != float64(1) {
		t.Errorf("list: %v", list)
	}
	res, _ = http.Get(srv.URL + "/api/chat/attachments/" + id + "/download")
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "hello" || !strings.Contains(res.Header.Get("Content-Disposition"), `filename="my notes_.txt"`) {
		t.Errorf("download: %q %v", b, res.Header)
	}
	if code, out, _ := send(t, "DELETE", srv.URL+"/api/chat/attachments/"+id, ""); code != 200 || out["deleted"] != "uploads/chat/my notes_.txt" {
		t.Errorf("delete: %d %v", code, out)
	}
	bad := base64.RawURLEncoding.EncodeToString([]byte("../etc/passwd"))
	if code, out, _ := send(t, "DELETE", srv.URL+"/api/chat/attachments/"+bad, ""); code != 400 || out["error"] != "invalid attachment id" {
		t.Errorf("bad id: %d %v", code, out)
	}
}

// Settings, Accounts is offered wherever a person can keep credentials of
// their own: /api/config's accounts, which lets the Workflows and Code
// pages show and ask to sign in. A deployment that keeps none has no
// Accounts, and those pages stay hidden there.
func TestAccountsOfferedUnlessPersonalKeysAreOff(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"INDEX_BASE": dir, "KB_ROOT": filepath.Join(dir, "kb"), "HOME": dir}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil)
	Register(http.NewServeMux(), a)
	r := httptest.NewRequest("GET", "/api/config", nil)
	if a.Providers.Accounts == nil || !a.Providers.Accounts(r) {
		t.Fatal("Accounts not offered with personal keys on")
	}
	t.Setenv("DISABLE_PERSONAL_KEYS", "1")
	if a.Providers.Accounts(r) {
		t.Error("Accounts offered on a deployment that keeps no personal credentials")
	}
}
