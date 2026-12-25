package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/harness"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// fakeHarness is an outside harness: run is what a turn of it does.
type fakeHarness struct {
	run    func(ctx context.Context, s *fakeSession, on func(harness.Event)) error
	why    string
	relays bool

	mu        sync.Mutex
	specs     []harness.Spec
	sent      []harness.Message
	cancelled int
	// refuse is what Cancel answers, one error a call, nil once used up.
	refuse   []error
	onCancel func()
	stopped  int
	files    []harness.File
}

type fakeSession struct {
	h    *fakeHarness
	spec harness.Spec
}

func (f *fakeHarness) Info() harness.Info {
	return harness.Info{ID: "ursa", Name: "URSA", Hint: "h", Agents: []harness.Agent{{ID: "chat", Name: "Chat"}, {ID: "execute", Name: "Execute"}}}
}
func (f *fakeHarness) Unavailable() string                   { return f.why }
func (f *fakeHarness) Relays() bool                          { return f.relays }
func (f *fakeHarness) Check(context.Context) (string, error) { return "/opt/ursa-dashboard", nil }
func (f *fakeHarness) Stop()                                 { f.mu.Lock(); f.stopped++; f.mu.Unlock() }
func (f *fakeHarness) Open(_ context.Context, s harness.Spec) (harness.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, s)
	return &fakeSession{h: f, spec: s}, nil
}
func (s *fakeSession) ID() string { return "sess-1" }
func (s *fakeSession) Send(_ context.Context, m harness.Message) (string, error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.sent = append(s.h.sent, m)
	return "turn-1", nil
}
func (s *fakeSession) Follow(ctx context.Context, _ string, on func(harness.Event)) error {
	return s.h.run(ctx, s, on)
}
func (s *fakeSession) Cancel(context.Context, string) error {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.cancelled++
	if s.h.onCancel != nil {
		s.h.onCancel()
	}
	if len(s.h.refuse) > 0 {
		err := s.h.refuse[0]
		s.h.refuse = s.h.refuse[1:]
		return err
	}
	return nil
}
func (s *fakeSession) Files(context.Context) ([]harness.File, error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	return slices.Clone(s.h.files), nil
}

// withHarness is a Studio that offers f.
func withHarness(t *testing.T, f *fakeHarness) (*Module, string, *fakeGateway) {
	t.Helper()
	m, srv, gw, _ := newTestModule(t, map[string]string{"GUFI_BIN": "/nonexistent", "PW_CLI": "/nonexistent"})
	was := kbpkg.Default
	t.Cleanup(func() { kbpkg.Default = was })
	kbpkg.Register(http.NewServeMux(), m.A)
	m.harnesses = []harnessEntry{{h: f, on: func() bool { return true }}}
	if err := os.MkdirAll(m.kbRoot(), 0o755); err != nil {
		t.Fatal(err)
	}
	return m, srv.URL, gw
}

func says(text string) func(context.Context, *fakeSession, func(harness.Event)) error {
	return func(_ context.Context, _ *fakeSession, on func(harness.Event)) error {
		on(harness.Event{Kind: harness.Text, Text: text})
		return nil
	}
}

func askIt(t *testing.T, base, conv, msg, text string, more map[string]any) string {
	t.Helper()
	body := map[string]any{"conversationId": conv, "userMessageId": msg, "engine": "ursa", "model": "test-model",
		"messages": []any{map[string]any{"role": "user", "content": text}}}
	for k, v := range more {
		body[k] = v
	}
	return post(t, base, body)
}

// relay makes a model call as a harness does, on the relay its session was
// given, and returns the status and the answer.
func relay(t *testing.T, base string, s harness.Spec, key string, body map[string]any) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	i := strings.Index(s.Model.BaseURL, "/api/harness/")
	if i < 0 {
		t.Fatalf("the relay is at %q", s.Model.BaseURL)
	}
	req, _ := http.NewRequest("POST", base+s.Model.BaseURL[i:]+"/chat/completions", strings.NewReader(string(b)))
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

// A message goes to the harness in a folder of its own in the library, and
// its answer, its progress and the files it made show and are stored.
func TestAnOutsideHarnessAnswersAChat(t *testing.T) {
	f := &fakeHarness{relays: true}
	m, base, _ := withHarness(t, f)
	f.run = func(_ context.Context, s *fakeSession, on func(harness.Event)) error {
		on(harness.Event{Kind: harness.Progress, Text: "Step 1"})
		if err := os.WriteFile(filepath.Join(s.spec.Workspace, "plot.csv"), []byte("x"), 0o644); err != nil {
			return err
		}
		f.mu.Lock()
		f.files = []harness.File{{Path: "plot.csv", Version: "1"}}
		f.mu.Unlock()
		on(harness.Event{Kind: harness.Text, Text: "Done."})
		return nil
	}
	c := m.Conv.Create(nil, "")
	sse := askIt(t, base, c.ID, "u1", "Plot the Data!", map[string]any{"harnessAgent": "execute"})
	for _, want := range []string{
		`event: harness` + "\n" + `data: {"conversationId":"` + c.ID + `","id":"ursa","name":"URSA","agent":"execute"}`,
		`event: reasoning` + "\n" + `data: {"text":"Step 1"}`,
		`event: content` + "\n" + `data: {"text":"Done."}`,
		`"model":"URSA · test-model"`,
	} {
		if !strings.Contains(sse, want) {
			t.Errorf("missing %q in\n%s", want, sse)
		}
	}
	got := m.Conv.Get(c.ID)
	if got.Engine != "ursa" || got.Harness == nil || got.Harness.Session != "sess-1" || got.Harness.Agent != "execute" {
		t.Fatalf("stored engine %q, link %+v", got.Engine, got.Harness)
	}
	last := got.Messages[len(got.Messages)-1]
	if !strings.HasPrefix(last.ID, "hns-") || !strings.Contains(last.Text(), "[plot.csv](#open=file:"+got.Harness.Path+"/plot.csv)") {
		t.Errorf("stored %s %q", last.ID, last.Text())
	}
	if !strings.HasPrefix(got.Harness.Path, "ursa/") || !strings.HasSuffix(got.Harness.Path, "-plot-the-data") ||
		f.specs[0].Workspace != filepath.Join(m.kbRoot(), filepath.FromSlash(got.Harness.Path)) {
		t.Errorf("worked in %q (%q)", f.specs[0].Workspace, got.Harness.Path)
	}
	if f.sent[0].Agent != "execute" || !strings.HasSuffix(f.sent[0].Text, "Plot the Data!") {
		t.Errorf("sent %+v", f.sent[0])
	}

	// The next message goes on in that session and folder, the way it last
	// worked, and the files it did not touch are not listed again.
	f.run = says("Again.")
	askIt(t, base, c.ID, "u2", "And again", map[string]any{"parentMessageId": last.ID, "engine": nil})
	got = m.Conv.Get(c.ID)
	if l := got.Messages[len(got.Messages)-1]; l.Text() != "Again." {
		t.Errorf("stored %q", l.Text())
	}
	if f.specs[1].Session != "sess-1" || f.specs[1].Workspace != f.specs[0].Workspace || f.sent[1].Agent != "execute" || f.sent[1].Text != "And again" {
		t.Errorf("the next message: %+v %+v", f.specs[1], f.sent[1])
	}
}

// A model links a file by its path in the folder it works in, which the
// Studio's links do not start at.
func TestAnOutsideHarnesssLinksToItsFiles(t *testing.T) {
	m, _, _ := withHarness(t, &fakeHarness{})
	folder := filepath.Join(m.kbRoot(), "ursa", "x")
	_ = os.MkdirAll(filepath.Join(folder, "out"), 0o755)
	for _, f := range []string{"ursa/x/a.csv", "ursa/x/out/b c.png", "ursa/x/both.md", "both.md"} {
		_ = os.WriteFile(filepath.Join(m.kbRoot(), filepath.FromSlash(f)), nil, 0o644)
	}
	turn := &harnessTurn{m: m, link: &conversations.HarnessLink{Folder: folder, Path: "ursa/x"}}
	for in, want := range map[string]string{
		"[a](#open=file:a.csv)":                    "[a](#open=file:ursa/x/a.csv)",
		"[a](./a.csv), [a](" + folder + "/a.csv)":  "[a](#open=file:ursa/x/a.csv), [a](#open=file:ursa/x/a.csv)",
		"[b](out/b%20c.png)":                       "[b](#open=file:ursa/x/out/b%20c.png)",
		"[g](#open=file:both.md)":                  "[g](#open=file:both.md)",
		"[a](#open=file:ursa/x/a.csv)":             "[a](#open=file:ursa/x/a.csv)",
		"[n](#open=file:none.md) [w](https://a.b)": "[n](#open=file:none.md) [w](https://a.b)",
		"[u](../../both.md)":                       "[u](../../both.md)",
		"f(a.csv) and array[0](a)":                 "f(a.csv) and array[0](a)",
	} {
		if got := turn.ownLinks(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	turn.link.Path = ""
	if in := "[a](a.csv)"; turn.ownLinks(in) != in {
		t.Error("a folder outside the library has no links into it")
	}
}

// A chat that makes no files leaves no folder in the library.
func TestAnOutsideHarnessLeavesNoEmptyFolder(t *testing.T) {
	f := &fakeHarness{run: says("hi")}
	m, base, _ := withHarness(t, f)
	c := m.Conv.Create(nil, "")
	askIt(t, base, c.ID, "u1", "hello", nil)
	if _, err := os.Stat(filepath.Join(m.kbRoot(), "ursa")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder is there: %v", err)
	}
}

// The model calls go through the relay with the chat's model, and the tools
// the model calls show as they run, and how each ended.
func TestTheModelRelay(t *testing.T) {
	f := &fakeHarness{relays: true}
	m, base, gw := withHarness(t, f)
	key, err := m.issueHarnessKey("ursa")
	if err != nil {
		t.Fatal(err)
	}
	call := func(id, name string) map[string]any {
		return map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": `{"query":"mesh"}`}}
	}
	gw.load([]reply{
		{whole: true, body: map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "Looking.", "tool_calls": []any{call("c1", "search_kb")}}}}}},
		{frames: []any{delta(map[string]any{"tool_calls": []any{call("c2", "run_command")}}), finish("tool_calls")}},
		{whole: true, body: map[string]any{"choices": []any{map[string]any{"message": map[string]any{"tool_calls": []any{call("c3", "ReviewVerdict")}}}}}},
	})
	f.run = func(_ context.Context, s *fakeSession, on func(harness.Event)) error {
		user := map[string]any{"role": "user", "content": "q"}
		if st, out := relay(t, base, s.spec, key, map[string]any{"model": "another", "messages": []any{user}}); st != 200 || !strings.Contains(out, "Looking.") {
			t.Errorf("the first call: %d %s", st, out)
		}
		relay(t, base, s.spec, key, map[string]any{"stream": true, "messages": []any{user, map[string]any{"role": "tool", "tool_call_id": "c1", "content": "guide.pdf"}}})
		// An answer in a set form is not a tool.
		relay(t, base, s.spec, key, map[string]any{"tool_choice": "required", "messages": []any{user, map[string]any{"role": "tool", "tool_call_id": "c2", "content": "Error: no such file"}}})
		for _, bad := range []string{"", "k", mustChatToken(t, m, s.spec)} {
			if st, _ := relay(t, base, s.spec, bad, map[string]any{"messages": []any{user}}); st != 401 {
				t.Errorf("the key %q: %d", bad, st)
			}
		}
		on(harness.Event{Kind: harness.Text, Text: "ok"})
		return nil
	}
	c := m.Conv.Create(nil, "")
	sse := askIt(t, base, c.ID, "u1", "q", nil)
	for _, want := range []string{
		`data: {"text":"Looking."}`,
		`"phase":"call","id":"c1","name":"search_kb"`,
		`"phase":"result","id":"c1","name":"search_kb","summary":"guide.pdf","error":false`,
		`"phase":"call","id":"c2","name":"run_command"`,
		`"phase":"result","id":"c2","name":"run_command","summary":"Error: no such file","error":true`,
	} {
		if !strings.Contains(sse, want) {
			t.Errorf("missing %q in\n%s", want, sse)
		}
	}
	if strings.Contains(sse, "ReviewVerdict") {
		t.Error("an answer in a set form shows as a tool")
	}
	if len(gw.requests) != 3 {
		t.Fatalf("%d model calls", len(gw.requests))
	}
	for _, r := range gw.requests {
		if !strings.Contains(string(r), `"model":"test-model"`) {
			t.Errorf("sent on %s", r)
		}
	}
	msgs := m.Conv.Get(c.ID).Messages
	if parts := msgs[len(msgs)-1].Parts; len(parts) != 2 || parts[0].Status != "ok" || parts[1].Status != "error" {
		t.Errorf("stored %+v", parts)
	}
	// With no reply being written, the relay is shut.
	if st, _ := relay(t, base, f.specs[0], key, map[string]any{"messages": []any{}}); st != 409 {
		t.Errorf("after the reply: %d", st)
	}
}

func mustChatToken(t *testing.T, m *Module, s harness.Spec) string {
	t.Helper()
	if s.Tools.Bearer == "" || !strings.HasSuffix(s.Tools.URL, "/api/mcp") {
		t.Fatalf("its tools: %+v", s.Tools)
	}
	return s.Tools.Bearer
}

// A harness asks no one before it acts, so it gets the Studio's tools that
// only read.
func TestAnOutsideHarnessGetsToolsThatOnlyRead(t *testing.T) {
	m := parityModule(t, nil)
	c := m.Conv.Create(nil, "")
	tok, err := m.issueHarnessChatToken(nil, c.ID, "ursa")
	if err != nil {
		t.Fatal(err)
	}
	got := listedTools(t, m, nil, map[string]string{"Authorization": "Bearer " + tok})
	for _, want := range []string{"search_kb", "read_kb_file", "list_libraries"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is not offered: %v", want, got)
		}
	}
	for _, not := range []string{"write_kb_file", "edit_kb_file", "delegate", "use_skill", "run_workflow", "delete_kb_files"} {
		if slices.Contains(got, not) {
			t.Errorf("%s is offered", not)
		}
		_, out := mcpAs(t, m, nil, map[string]string{"Authorization": "Bearer " + tok}, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+not+`","arguments":{}}}`)
		res, _ := out["result"].(map[string]any)
		if out["error"] == nil && res["isError"] != true {
			t.Errorf("%s ran: %v", not, out)
		}
	}
}

// Why a turn ended is in the chat.
func TestAnOutsideHarnessThatFails(t *testing.T) {
	f := &fakeHarness{run: func(_ context.Context, _ *fakeSession, on func(harness.Event)) error {
		on(harness.Event{Kind: harness.Failed, Text: "the model refused"})
		return nil
	}}
	m, base, _ := withHarness(t, f)
	c := m.Conv.Create(nil, "")
	if sse := askIt(t, base, c.ID, "u1", "q", nil); !strings.Contains(sse, "URSA did not finish this reply: the model refused") {
		t.Errorf("%s", sse)
	}
	// With no model, one that runs on the chat's asks for one.
	f.relays = true
	if sse := askIt(t, base, c.ID, "u2", "q", map[string]any{"model": ""}); !strings.Contains(sse, "event: error") && !strings.Contains(sse, "URSA") {
		t.Errorf("%s", sse)
	}
}

// Stop ends the harness's turn too, and the chat says so.
func TestStopEndsAnOutsideHarnesssTurn(t *testing.T) {
	running := make(chan struct{})
	f := &fakeHarness{run: func(ctx context.Context, _ *fakeSession, _ func(harness.Event)) error {
		close(running)
		<-ctx.Done()
		return ctx.Err()
	}}
	m, base, _ := withHarness(t, f)
	c := m.Conv.Create(nil, "")
	done := make(chan string, 1)
	go func() { done <- askIt(t, base, c.ID, "u1", "q", nil) }()
	<-running
	if st, out, _ := send(t, "POST", base+"/api/chat/conversations/"+c.ID+"/stop", ""); st != 200 {
		t.Fatalf("stop: %d %v", st, out)
	}
	<-done
	until(t, "the harness to be told", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.cancelled == 1 })
	msgs := m.Conv.Get(c.ID).Messages
	if last := msgs[len(msgs)-1]; last.Text() != "Stopped." || last.FinishReason != "stopped" {
		t.Errorf("stored %q %q", last.Text(), last.FinishReason)
	}
}

// The harness is told also where following its turn ends first: a context
// says it is done before it starts what waits on it, and starts those one by
// one. With many waiting, the turn has returned long before.
func TestStopTellsAHarnessWhoseTurnReturnsFirst(t *testing.T) {
	running := make(chan struct{})
	f := &fakeHarness{run: func(ctx context.Context, _ *fakeSession, _ func(harness.Event)) error {
		for range 100000 {
			context.AfterFunc(ctx, func() {})
		}
		close(running)
		<-ctx.Done()
		return ctx.Err()
	}}
	m, base, _ := withHarness(t, f)
	c := m.Conv.Create(nil, "")
	done := make(chan string, 1)
	go func() { done <- askIt(t, base, c.ID, "u1", "q", nil) }()
	<-running
	if st, out, _ := send(t, "POST", base+"/api/chat/conversations/"+c.ID+"/stop", ""); st != 200 {
		t.Fatalf("stop: %d %v", st, out)
	}
	<-done
	until(t, "the harness to be told", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.cancelled > 0 })
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancelled != 1 {
		t.Errorf("told %d times", f.cancelled)
	}
}

// The chat's menu lists the harnesses switched on, a chat is put on one and
// back, and one that is switched off answers nothing.
func TestChoosingAnOutsideHarness(t *testing.T) {
	f := &fakeHarness{run: says("hi"), relays: true}
	m, base, _ := withHarness(t, f)
	on := true
	m.harnesses[0].on = func() bool { return on }
	c := m.Conv.Create(nil, "")
	listed := func() []any {
		l, _ := get(t, base+"/api/chat/engine?conversation="+c.ID)["harnesses"].([]any)
		return l
	}
	l := listed()
	if len(l) != 1 || l[0].(map[string]any)["id"] != "ursa" || l[0].(map[string]any)["reason"] != nil || l[0].(map[string]any)["picksModel"] != true {
		t.Fatalf("listed %v", l)
	}
	put := func(engine string) int {
		st, _, _ := send(t, "PUT", base+"/api/chat/conversations/"+c.ID+"/engine", `{"engine":"`+engine+`"}`)
		return st
	}
	if st := put("ursa"); st != 200 || m.Conv.Get(c.ID).Engine != "ursa" {
		t.Errorf("put on it: %d %q", st, m.Conv.Get(c.ID).Engine)
	}
	if st := put("nonesuch"); st != 400 {
		t.Errorf("put on one there is not: %d", st)
	}
	if cur := get(t, base+"/api/chat/engine?conversation="+c.ID)["current"]; cur != "ursa" {
		t.Errorf("current %v", cur)
	}
	// Switched off, its chats say why they are not answered, and the menu
	// does not mention it.
	on = false
	if l := listed(); len(l) != 0 {
		t.Errorf("listed while off: %v", l)
	}
	askIt(t, base, c.ID, "u1", "q", map[string]any{"engine": nil})
	if len(f.sent) != 0 {
		t.Error("it answered while off")
	}
	m.stopHarnesses(false)
	if f.stopped != 1 {
		t.Errorf("stopped %d times", f.stopped)
	}
}

// signInOn makes m a Studio people sign in to, which runs as owner.
func signInOn(t *testing.T, m *Module, owner string) {
	t.Helper()
	was := mainlib.Getenv
	t.Cleanup(func() { mainlib.Getenv = was })
	mainlib.Getenv = func(k string) string { return map[string]string{"PW_USER": owner, "STUDIO_ADMINS": "ada"}[k] }
	m.A.Cfg.Auth.JWKSURL = "https://id.platform.example/jwks"
	m.A.Cfg.FrontAuth = true
	m.Convs.AuthEnabled = func() bool { return true }
}

// On a Studio with sign-in an outside harness answers the person the Studio
// runs as, and no one else: not its other administrators, nor anyone where
// it does not say who it runs as. Every way to it holds to that.
func TestOnlyTheOwnerUsesAnOutsideHarnessWithSignIn(t *testing.T) {
	const signedIn, named, unnamed = "you are signed in as", "so only Olivia.Example, whom the Studio runs as, may use it", "does not say who that is (PW_USER)"
	for _, c := range []struct {
		name, owner, who string
		want             []string // of the refusal; none when it answers
	}{
		{"its owner", "Olivia.Example", "Olivia.Example", nil},
		{"its owner, in another case", "Olivia.Example", "olivia.example", nil},
		{"another person", "Olivia.Example", "bob", []string{named, signedIn + " bob"}},
		{"another administrator", "Olivia.Example", "ada", []string{named, signedIn + " ada"}},
		{"a Studio that names no one", "", "Olivia.Example", []string{unnamed}},
		{"an administrator of one that names no one", " ", "ada", []string{unnamed}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeHarness{run: says("hi")}
			m, _, _ := withHarness(t, f)
			signInOn(t, m, c.owner)
			refused := func(what, said string) {
				t.Helper()
				for _, w := range c.want {
					if !strings.Contains(said, w) {
						t.Errorf("%s: %q does not say %q", what, said, w)
					}
				}
				if len(c.want) == 0 && said != "" {
					t.Errorf("%s: refused: %s", what, said)
				}
			}
			mux := http.NewServeMux()
			route := func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
				mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
					if err := fn(w, r); err != nil {
						http.Error(w, err.Error(), 409)
					}
				})
			}
			m.pwcodeRoutes(route)
			m.harnessRoutes(route)
			do := func(method, path, body string) (int, string) {
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, as(c.who, method, path, body))
				return rec.Code, rec.Body.String()
			}
			answered := len(c.want) == 0

			l := m.harnessList(as(c.who, "GET", "/api/chat/engine", ""))
			b, _ := json.Marshal(l)
			var listed []struct{ Reason *string }
			if json.Unmarshal(b, &listed) != nil || len(listed) != 1 || (listed[0].Reason == nil) != answered {
				t.Fatalf("listed %s", b)
			}
			if !answered {
				refused("the menu", *listed[0].Reason)
			}

			conv := m.Conv.CreateWith(nil, c.who, nil, nil)
			st, out := do("PUT", "/api/chat/conversations/"+conv.ID+"/engine", `{"engine":"ursa"}`)
			if (st == 200) != answered || (m.Conv.Get(conv.ID).Engine == "ursa") != answered {
				t.Errorf("put on it: %d %s", st, out)
			}
			if !answered {
				refused("put on it", out)
			}

			// Settings' check.
			var check struct {
				OK     bool
				Detail string
			}
			_, out = do("POST", "/api/harness/ursa/check", "{}")
			if json.Unmarshal([]byte(out), &check) != nil || check.OK != answered {
				t.Errorf("check: %s", out)
			}
			if !answered {
				refused("check", check.Detail)
			}

			// A message that names it, and one in a chat that is its already.
			sse := sendAs(t, m, c.who, conv.ID, "u1", "", `"engine":"ursa",`)
			if answered != strings.Contains(sse, `{"text":"hi"}`) {
				t.Errorf("a message: %s", sse)
			}
			if !answered {
				refused("a message", sse)
				if !strings.Contains(sse, `"message":"URSA runs`) {
					t.Errorf("the refusal does not begin with what it is of: %s", sse)
				}
			}
			was := len(f.sent)
			m.Conv.SetEngine(conv.ID, "ursa")
			sendAs(t, m, c.who, conv.ID, "u2", "", "")
			if (len(f.sent) > was) != answered {
				t.Errorf("a message in its chat reached it %d times", len(f.sent)-was)
			}
			// Nothing gets past the engine's choice.
			rec := httptest.NewRecorder()
			was = len(f.sent)
			body := streamBody{Messages: []json.RawMessage{json.RawMessage(`{"role":"user","content":"q"}`)}}
			if err := m.answerHarness(as(c.who, "POST", "/api/chat/stream", "{}"), &sseWriter{w: rec}, &body, conv.ID, "m", f); err != nil {
				t.Fatal(err)
			}
			if (len(f.sent) > was) != answered {
				t.Errorf("a message put straight to it: %s", rec.Body)
			}

			// Its model calls, and the Studio's tools. Neither comes signed in.
			key, _ := m.issueHarnessKey("ursa")
			end := m.harnessTurns.begin(&harnessTurn{m: m, r: as(c.who, "POST", "/api/chat/stream", "{}"), convID: conv.ID, info: f.Info(), model: "test-model", tools: map[string]int{}})
			defer end()
			r := httptest.NewRequest("POST", "/api/harness/"+conv.ID+"/v1/chat/completions", strings.NewReader(`{"messages":[]}`))
			r.Header.Set("Authorization", "Bearer "+key)
			rec = httptest.NewRecorder()
			mux.ServeHTTP(rec, r)
			if (rec.Code == 403) == answered || rec.Code == 401 {
				t.Errorf("a model call: %d %s", rec.Code, rec.Body)
			}
			if !answered {
				refused("a model call", rec.Body.String())
			}
			tok, _ := m.issueHarnessChatToken(&auth.User{ID: "user:" + c.who, Username: c.who}, conv.ID, "ursa")
			if st, out := mcpAs(t, m, nil, map[string]string{"Authorization": "Bearer " + tok}, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); (st == 200) != answered {
				t.Errorf("its tools: %d %v", st, out)
			}
		})
	}
}

// With sign-in on, a harness's tool calls run as the person whose chat it
// is, and a token that names no one runs nothing. A chat a harness answered
// whose person may no longer use it is the Studio's, with why.
func TestAnOutsideHarnessWithSignIn(t *testing.T) {
	f := &fakeHarness{run: says("hi")}
	m, _, _ := withHarness(t, f)
	signInOn(t, m, "olivia")
	c := m.Conv.CreateWith(nil, "olivia", nil, nil)
	sendAs(t, m, "olivia", c.ID, "u1", "", `"engine":"ursa",`)
	if len(f.specs) != 1 {
		t.Fatalf("opened %d sessions", len(f.specs))
	}
	tok, ok := m.openChatToken(f.specs[0].Tools.Bearer)
	if !ok || tok.User == nil || tok.User.Username != "olivia" || tok.Harness != "ursa" {
		t.Fatalf("its token is for %+v", tok)
	}
	none, _ := m.issueHarnessChatToken(nil, c.ID, "ursa")
	if st, _ := mcpAs(t, m, nil, map[string]string{"Authorization": "Bearer " + none}, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); st != 401 {
		t.Errorf("a token that names no one: %d", st)
	}
	r := httptest.NewRequest("GET", "/api/chat/engine", nil)
	if why := m.harnessWhy(nil, f); !strings.Contains(why, "you are not signed in") {
		t.Errorf("not signed in: %q", why)
	}
	if v := m.engineState(r, m.Conv.Get(c.ID), ""); v.current != engineStudio || !strings.Contains(v.fallback, "only olivia") {
		t.Errorf("its chat, to someone else: %q %q", v.current, v.fallback)
	}
	if v := m.engineState(as("olivia", "GET", "/api/chat/engine", ""), m.Conv.Get(c.ID), ""); v.current != "ursa" || v.fallback != "" {
		t.Errorf("its chat, to its owner: %q %q", v.current, v.fallback)
	}
}

// Settings' check says where it is, or why it does not answer.
func TestCheckingAnOutsideHarness(t *testing.T) {
	f := &fakeHarness{}
	m, base, _ := withHarness(t, f)
	if st, out, _ := send(t, "POST", base+"/api/harness/ursa/check", `{}`); st != 200 || out["ok"] != true || out["detail"] != "/opt/ursa-dashboard" {
		t.Errorf("%d %v", st, out)
	}
	f.why = "URSA is not installed here."
	if _, out, _ := send(t, "POST", base+"/api/harness/ursa/check", `{}`); out["ok"] != false || out["detail"] != f.why {
		t.Errorf("%v", out)
	}
	m.harnesses[0].on = func() bool { return false }
	if st, _, _ := send(t, "POST", base+"/api/harness/ursa/check", `{}`); st != 404 {
		t.Errorf("switched off: %d", st)
	}
}

// A harness back in a chat after a piko turn with a steer in it hears the
// steer (piko had it, the harness did not) and piko's reply as piko's.
func TestAHarnessHearsASteerPikoTook(t *testing.T) {
	c := &conversations.Conversation{Messages: []conversations.Message{
		{ID: "u1", Role: "user", Content: sp("for ursa")},
		{ID: harnessReplyPrefix + "1", Role: "assistant", Content: sp("ursa's answer"), Model: sp("URSA · m")},
		{ID: "u2", Role: "user", Content: sp("for piko"), PikoTurn: "t1"},
		{ID: "s1", Role: "user", Content: sp("use the winter data instead"), PikoTurn: "t1"},
		{ID: "a2", Role: "assistant", Content: sp("piko's answer"), Model: sp("piko · x")},
		{ID: "u3", Role: "user", Content: sp("back to ursa")},
	}}
	got := contextBetween(c, forHarness, harnessReplyPrefix+"1", "", "u3")
	for _, want := range []string{"The person: for piko", "The person: use the winter data instead", "piko: piko's answer"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Contains(got, "earlier session") {
		t.Errorf("a harness is told piko's reply as its own: %q", got)
	}
	// The same chat as piko's session would read it after its own reply.
	c.Messages = append(c.Messages, conversations.Message{ID: "s2", Role: "user", Content: sp("and the spring data"), PikoTurn: "t2"})
	if piko := contextBetween(c, forPiko, "a2", "", "u3"); strings.Contains(piko, "spring") {
		t.Errorf("piko is told a steer it took: %q", piko)
	}
}
