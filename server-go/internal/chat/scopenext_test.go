package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// scopeBed is a piko chat over eight libraries whose first message went
// through the chat stream with every library in its Scope.
type scopeBed struct {
	t    *testing.T
	m    *Module
	f    *fakePW
	base string
	chat string
	sess string
	tok  string
	seen *[][]string
}

func newScopeBed(t *testing.T) *scopeBed {
	t.Helper()
	env, _ := eightFolders(t, "")
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, env)
	var seen [][]string
	m.Tools = scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "library": "all",
		"messages": []any{map[string]any{"role": "user", "content": "Find the reservoir survey."}}})
	link := m.Conv.Get(c.ID).PWCode
	if !strings.Contains(sse, "event: done") || link == nil || link.Session == "" || !scopeAll(link.Library) {
		t.Fatalf("first message: %+v\n%s", link, sse)
	}
	tok, err := m.issueChatToken(nil, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &scopeBed{t: t, m: m, f: f, base: base, chat: c.ID, sess: link.Session, tok: tok, seen: &seen}
}

// scopeOf is the page's X-Studio-Scope header for these libraries and
// labels, as it sends it with a message from piko's view.
func scopeOf(library any, labels []string, tools []string) string {
	o := map[string]any{"library": library, "labelScope": labels}
	if tools != nil {
		o["tools"] = tools
	}
	b, _ := json.Marshal(o)
	return url.QueryEscape(string(b))
}

// viewPost is a POST from piko's view to the chat's session, with the
// Scope the page had when the person sent it ("" for none).
func (b *scopeBed) viewPost(rest, body, scope string) (int, string) {
	b.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.base+"/api/code/machines/"+directMachine+"/sessions/"+url.PathEscape(b.sess)+rest, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(chatHeader, b.chat)
	if scope != "" {
		req.Header.Set(scopeHeader, scope)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

// call is a tool call of the chat's session, through /api/mcp.
func (b *scopeBed) call(name, args string) string {
	b.t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
	req, _ := http.NewRequest(http.MethodPost, b.base+"/api/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+b.tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return string(out)
}

// lastSent is the last message the session was sent.
func (b *scopeBed) lastSent() string {
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	if len(b.f.messages) == 0 {
		return ""
	}
	return b.f.messages[len(b.f.messages)-1]
}

// allBut is every library of eightIDs but these.
func allBut(out ...string) []any {
	var ids []any
	for _, id := range eightIDs {
		keep := true
		for _, o := range out {
			keep = keep && id != o
		}
		if keep {
			ids = append(ids, id)
		}
	}
	return ids
}

// TestAnUntickedLibraryIsNotSearchedFromTheNextMessage: a piko chat began
// with every library; the person unticked one, and sent the next message
// from piko's view. Its tool calls are held to the Scope the page shows:
// search_kb naming the library left out by its id searches nothing there.
func TestAnUntickedLibraryIsNotSearchedFromTheNextMessage(t *testing.T) {
	b := newScopeBed(t)
	if code, out := b.viewPost("/messages", `{"text":"And the older survey?","sendId":"snd-2"}`, scopeOf(allBut("papers"), nil, nil)); code != 200 {
		t.Fatalf("send: %d %s", code, out)
	}
	got := b.call("search_kb", `{"query":"reservoir","library":"papers"}`)
	if !strings.Contains(got, "Not searched: Papers is outside this chat's scope") || strings.Contains(got, "kept in papers") {
		t.Errorf("search_kb in the unticked library: %s", got)
	}
	// By its name as well.
	if got := b.call("search_kb", `{"query":"reservoir","library":"Papers"}`); !strings.Contains(got, "outside this chat's scope") {
		t.Errorf("by name: %s", got)
	}
	// Told once, after what the person typed, which stays as they typed it.
	sent := b.lastSent()
	typed, note, _ := strings.Cut(sent, relayInstructionsHead)
	if typed != "And the older survey?" || !strings.Contains(note, "The person changed this chat's Scope") || !strings.Contains(note, "not to be used") || strings.Contains(note, "papers") {
		t.Errorf("sent: %q", sent)
	}
	b.viewPost("/messages", `{"text":"Thanks.","sendId":"snd-3"}`, scopeOf(allBut("papers"), nil, nil))
	if sent := b.lastSent(); sent != "Thanks." {
		t.Errorf("told again: %q", sent)
	}
}

// scopePost is a change the person made in the open chat's Scope menu.
func (b *scopeBed) scopePost(body string) int {
	b.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.base+"/api/chat/pwcode/"+b.chat+"/scope", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func (b *scopeBed) link() *conversations.PWCodeLink { return b.m.Conv.Get(b.chat).PWCode }

// TestAScopeChangeInARunningPikoChat: each way a message leaves piko's
// view, and a change in the Scope menu while the chat is open.
func TestAScopeChangeInARunningPikoChat(t *testing.T) {
	b := newScopeBed(t)
	outside := func(lib string) bool {
		return strings.Contains(b.call("search_kb", `{"query":"reservoir","library":"`+lib+`"}`), "outside this chat's scope")
	}
	// Opening the chat, reading it, and a message from a page that sends
	// no Scope (one from before this) change nothing.
	if code, _ := b.viewPost("/messages", `{"text":"Hello again.","sendId":"snd-1"}`, ""); code != 200 || !scopeAll(b.link().Library) || b.lastSent() != "Hello again." {
		t.Fatalf("no Scope sent: %d %+v %q", code, b.link(), b.lastSent())
	}
	// A steer into a running turn carries the Scope: the next tool call is
	// held to it. The steer itself is sent as typed; the session is told
	// by the first tool answer after it (tooltold.go), or else with the
	// next message.
	b.viewPost("/direction", `{"text":"only the recent ones","sendId":"snd-2"}`, scopeOf(allBut("papers"), nil, nil))
	if b.link().ScopeNote != "" {
		t.Errorf("told with a steer: %q", b.link().ScopeNote)
	}
	if !outside("papers") || outside("desktop") {
		t.Errorf("after a steer: %+v", b.link().Library)
	}
	if told := b.link().ScopeTold; told == nil || slices.Contains(told.Library, "papers") || len(told.Library) != len(eightIDs)-1 {
		t.Errorf("not told by the tool answer: %+v", told)
	}
	// A change in the Scope menu counts at once, from the next tool call.
	// With no call before it, the next message tells the session once, by
	// name, with what not to use; the person's words stay as typed.
	if code := b.scopePost(`{"library":["desktop","projects"],"labelScope":[]}`); code != 200 {
		t.Errorf("a change while open: %d", code)
	}
	b.viewPost("/messages", `{"text":"What changed?","sendId":"snd-3"}`, scopeOf([]any{"desktop", "projects"}, nil, nil))
	typed, note, _ := strings.Cut(b.lastSent(), relayInstructionsHead)
	if typed != "What changed?" || !strings.Contains(note, "these libraries: Desktop, Projects.") || !strings.Contains(note, scopeChangeRule) {
		t.Errorf("told: %q", b.lastSent())
	}
	if !outside("archive") || outside("projects") {
		t.Errorf("after the menu's change: %+v", b.link().Library)
	}
	// A command carries it as well, and is not told (pw code reads the line
	// as a command); the next message is.
	b.viewPost("/commands", `{"name":"review","args":""}`, scopeOf([]any{"desktop"}, nil, nil))
	if !outside("projects") {
		t.Errorf("a command's Scope: %+v", b.link().Library)
	}
	// Widening back to every library says so.
	b.viewPost("/messages", `{"text":"Look everywhere.","sendId":"snd-4"}`, scopeOf("all", nil, nil))
	if _, note, _ := strings.Cut(b.lastSent(), relayInstructionsHead); !strings.Contains(note, "no longer limits") || outside("papers") {
		t.Errorf("widened: %q", b.lastSent())
	}
	// Labels and the tools left on under +, Tools come with it; a Scope
	// that does not name the tools leaves them as they were.
	b.viewPost("/messages", `{"text":"Only finance.","sendId":"snd-5"}`, scopeOf("all", []string{"finance"}, []string{"workflows"}))
	if l := b.link(); len(l.LabelScope) != 1 || l.LabelScope[0] != "finance" || l.Tools == nil {
		t.Errorf("labels and tools: %+v", l)
	}
	if got := b.call("search_kb", `{"query":"reservoir"}`); !strings.Contains(got, "switched off") {
		t.Errorf("a kind of tool switched off: %s", got)
	}
	if _, note, _ := strings.Cut(b.lastSent(), relayInstructionsHead); !strings.Contains(note, "labeled: finance") {
		t.Errorf("labels told: %q", b.lastSent())
	}
	b.viewPost("/messages", `{"text":"And now?","sendId":"snd-6"}`, scopeOf("all", nil, nil))
	if l := b.link(); l.Tools == nil || len(l.LabelScope) != 0 {
		t.Errorf("tools kept, labels cleared: %+v", l)
	}
}

// TestTwoBrowsersWithTheirOwnScopeOnOneChat: the Scope is kept per
// browser. The one that sends decides for its turn, as in a chat the
// Studio answers; the other, open on the chat, changes nothing until it
// sends.
func TestTwoBrowsersWithTheirOwnScopeOnOneChat(t *testing.T) {
	b := newScopeBed(t)
	first, second := scopeOf([]any{"desktop", "papers"}, nil, nil), scopeOf([]any{"archive", "notes"}, nil, nil)
	b.viewPost("/messages", `{"text":"From the first.","sendId":"a-1"}`, first)
	if l := b.link().Library; len(l) != 2 || l[0] != "desktop" {
		t.Fatalf("first: %q", l)
	}
	b.viewPost("/messages", `{"text":"From the second.","sendId":"b-1"}`, second)
	if l := b.link().Library; len(l) != 2 || l[0] != "archive" || !strings.Contains(b.lastSent(), "Archive, Notes") {
		t.Errorf("second: %q %q", l, b.lastSent())
	}
	b.viewPost("/messages", `{"text":"The first again.","sendId":"a-2"}`, first)
	if l := b.link().Library; l[0] != "desktop" || !strings.Contains(b.lastSent(), "Desktop, Papers") {
		t.Errorf("first again: %q %q", l, b.lastSent())
	}
}

// namedLibraries is a module whose libraries have names that are hard to
// tell apart: one with a comma in it, one whose name is another's id, and
// two with one name. Each library's folder has a file that says which it
// is.
func namedLibraries(t *testing.T) *Module {
	t.Helper()
	dir := t.TempDir()
	defs := []map[string]any{}
	for _, l := range []struct{ id, label string }{
		{"r26", "Reports, 2026"}, {"notes", "Papers"}, {"papers", "Field notes"}, {"sn1", "Site notes"}, {"sn2", "Site notes"},
	} {
		src := filepath.Join(dir, "src", l.id)
		os.MkdirAll(src, 0o755)
		os.WriteFile(filepath.Join(src, "which.txt"), []byte("This is the library "+l.id+".\n"), 0o644)
		ix := filepath.Join(dir, "idx", l.id)
		os.MkdirAll(ix, 0o755)
		os.WriteFile(filepath.Join(ix, "db.db"), nil, 0o644)
		defs = append(defs, map[string]any{"id": l.id, "label": l.label, "indexRoot": ix, "sourceRoot": src})
	}
	os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
	raw, _ := json.Marshal(defs)
	t.Setenv("STUDIO_LIBRARIES", string(raw))
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	env := map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": filepath.Join(dir, "kb"), "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "GUFI_BIN": filepath.Join(dir, "no-gufi")}
	m, _, _, _ := newTestModule(t, env)
	return m
}

// TestALibraryIsReachedByTheNameTheModelIsShown: the model is shown each
// library by its name, with its id where the name alone does not tell it
// apart, and a name reaches the library it names, never another.
func TestALibraryIsReachedByTheNameTheModelIsShown(t *testing.T) {
	m := namedLibraries(t)
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	run := func(name, args string, scope []string) *Outcome {
		t.Helper()
		out, ok := m.executeInGo(r, name, args, ToolCtx{Library: scope})
		if !ok || out == nil {
			t.Fatalf("%s %s: not run", name, args)
		}
		return out
	}
	// How each is shown.
	said := calledOf(m.Corpus.Reg.List(m.primaryLabel(), viewerOfCtx(ToolCtx{})))
	for id, want := range map[string]string{"r26": "Reports, 2026 (id r26)", "notes": "Papers (id notes)", "papers": "Field notes", "sn1": "Site notes (id sn1)", "sn2": "Site notes (id sn2)"} {
		if said[id] != want {
			t.Errorf("%s is shown as %q, want %q", id, said[id], want)
		}
	}
	reads := func(lib, want string) {
		t.Helper()
		out := run("read_original", `{"path":"which.txt","library":`+strconv.Quote(lib)+`}`, nil)
		if !strings.Contains(out.Result, "This is the library "+want+".") {
			t.Errorf("library %q read %q, want %s", lib, out.Result, want)
		}
	}
	// A name with a comma is one library; so is its id.
	reads("Reports, 2026", "r26")
	reads("r26", "r26")
	// A name that is another library's id: the id is that library, the
	// name as shown the one it names.
	reads("papers", "papers")
	reads("Papers", "notes")
	reads("notes", "notes")
	reads("Field notes", "papers")
	// Two with one name: each by its id, and the name is not guessed at.
	reads("sn1", "sn1")
	reads("sn2", "sn2")
	if out := run("read_original", `{"path":"which.txt","library":"Site notes"}`, nil); !out.Failed || !strings.Contains(out.Result, "Site notes (id sn1); Site notes (id sn2)") || strings.Contains(out.Result, "This is the library") {
		t.Errorf("two with one name: %+v", out)
	}
	// The scope holds the library a name reaches: Papers is notes, outside
	// a chat scoped to papers (Field notes), and the refusal names them.
	out := run("read_original", `{"path":"which.txt","library":"Papers"}`, []string{"papers", "r26"})
	if !strings.Contains(out.Result, "Not searched: Papers (id notes) is outside this chat's scope. The person chose Field notes; Reports, 2026 (id r26) in") {
		t.Errorf("outside by a name that is an id in scope: %s", out.Result)
	}
	// A search among several, with a comma in a name, searches that one.
	out = run("search_kb", `{"query":"library","library":"Reports, 2026"}`, []string{"papers", "r26"})
	if strings.Contains(out.Result, "outside this chat's scope") || strings.Contains(out.Result, "no library named") {
		t.Errorf("search by a name with a comma: %s", out.Result)
	}
	// list_libraries names each first.
	if out := run("list_libraries", `{}`, nil); !strings.Contains(out.Result, "Reports, 2026, id r26 (") || !strings.Contains(out.Result, "Papers, id notes (") {
		t.Errorf("list_libraries: %s", out.Result)
	}
}

// TestAHarnessChatsScopeChange: a chat an outside harness answers
// (harnesschat.go) takes its Scope with each message through the
// chat stream; a change in the open chat counts from its next tool call,
// and its next message says what not to use.
func TestAHarnessChatsScopeChange(t *testing.T) {
	env, _ := eightFolders(t, "")
	env["GUFI_BIN"] = "/nonexistent"
	m, srv, _, _ := newTestModule(t, env)
	f := &fakeHarness{relays: true, run: says("Done.")}
	m.harnesses = []harnessEntry{{h: f, on: func() bool { return true }}}
	os.MkdirAll(m.kbRoot(), 0o755)
	c := m.Conv.Create(nil, "")
	askIt(t, srv.URL, c.ID, "u1", "Find the survey", map[string]any{"library": "all"})
	if l := m.Conv.Get(c.ID).Harness; l == nil || !scopeAll(l.Library) {
		t.Fatalf("first: %+v", l)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/chat/pwcode/"+c.ID+"/scope", strings.NewReader(`{"library":["desktop","papers"]}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	tok := &chatToken{Conv: c.ID, Harness: m.Conv.Get(c.ID).Harness.ID}
	if tc, _ := m.harnessToolCtx(httptest.NewRequest(http.MethodPost, "/", nil), tok); res.StatusCode != 200 || len(tc.Library) != 2 || tc.Library[0] != "desktop" {
		t.Errorf("a change while open: %d %q", res.StatusCode, tc.Library)
	}
	last := m.Conv.Get(c.ID).Messages
	askIt(t, srv.URL, c.ID, "u2", "And now?", map[string]any{"library": []any{"desktop", "papers"}, "parentMessageId": last[len(last)-1].ID, "engine": nil})
	f.mu.Lock()
	sent := f.sent[len(f.sent)-1].Text
	f.mu.Unlock()
	if !strings.Contains(sent, "Desktop, Papers") || !strings.Contains(sent, scopeChangeRule) || !strings.HasSuffix(sent, "And now?") {
		t.Errorf("told: %q", sent)
	}
}

// TestARelayedSessionTakesNoChatScope: a session on another computer over
// a relay calls the Studio's tools as the person, not as the chat, so a
// Scope sent with its message is not kept on the chat, and it is not told
// one.
func TestARelayedSessionTakesNoChatScope(t *testing.T) {
	local := &fakePW{script: helloTurn}
	remote := &fakePW{script: helloTurn, detail: map[string]any{"history": earlierTurns, "model": "m9", "workspace": "/home/me/solver"}}
	m, base, _, _ := relayModule(t, local, remote)
	_, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/continue", `{"machine":"m2","session":"s1","confirmed":true}`)
	id, _ := out["conversationId"].(string)
	if id == "" {
		t.Fatalf("continue: %v", out)
	}
	req, _ := http.NewRequest(http.MethodPost, base+"/api/code/machines/m2/sessions/s1/messages", strings.NewReader(`{"text":"try a finer mesh","sendId":"r-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(chatHeader, id)
	req.Header.Set(scopeHeader, scopeOf([]any{"desktop"}, []string{"finance"}, nil))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if l := m.Conv.Get(id).PWCode; len(l.Library) != 0 || len(l.LabelScope) != 0 {
		t.Errorf("kept: %+v", l)
	}
	remote.mu.Lock()
	defer remote.mu.Unlock()
	for _, sent := range remote.messages {
		if strings.Contains(sent, "Scope") {
			t.Errorf("told: %q", sent)
		}
	}
}

// A Scope naming a library that is gone, or only such, is held as a chat
// the Studio answers holds it (chatLibraries): the gone one is dropped,
// and where none is left the chat searches every library.
func TestAScopeNamingALibraryThatIsGone(t *testing.T) {
	b := newScopeBed(t)
	for _, c := range []struct {
		library []any
		want    []string
	}{{[]any{"gone", "papers"}, []string{"papers"}}, {[]any{"gone"}, []string{"all"}}} {
		if code, out := b.viewPost("/messages", `{"text":"And now?","sendId":"snd-`+c.library[0].(string)+strconv.Itoa(len(c.library))+`"}`, scopeOf(c.library, nil, nil)); code != 200 {
			t.Fatalf("send: %d %s", code, out)
		}
		got := b.link().Library
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%v: the chat holds %v, want %v", c.library, got, c.want)
		}
	}
}

// TestWhatASessionIsToldOfEachScope: narrowed to one library, moved to
// another, a label taken off (said as no longer limiting), the main
// library alone, and back to every library: each said as it is, and that
// nothing limits it only where the chat has no limit. Read back from the message the session got each time.
func TestWhatASessionIsToldOfEachScope(t *testing.T) {
	b := newScopeBed(t)
	for i, c := range []struct {
		library any
		labels  []string
		want    string
	}{
		{[]any{"desktop"}, nil, "one library: Desktop."},
		{[]any{"desktop", "papers"}, nil, "these libraries: Desktop, Papers."},
		{[]any{"desktop"}, nil, "one library: Desktop."},
		{[]any{"archive"}, nil, "one library: Archive."},
		{[]any{"desktop"}, []string{"finance"}, "labeled: finance."},
		{[]any{"desktop"}, nil, "Scope: " + labelsLifted + " The user has scoped this conversation to one library: Desktop."},
		{[]any{"desktop", "papers"}, nil, "these libraries: Desktop, Papers."},
		{[]any{"kb"}, nil, "one library: " + b.m.primaryLabel() + "."},
		{"all", nil, "no longer limits the libraries or labels"},
	} {
		text := "Step " + strconv.Itoa(i) + "."
		if code, out := b.viewPost("/messages", `{"text":"`+text+`","sendId":"step-`+strconv.Itoa(i)+`"}`, scopeOf(c.library, c.labels, nil)); code != 200 {
			t.Fatalf("step %d: %d %s", i, code, out)
		}
		typed, note, _ := strings.Cut(b.lastSent(), relayInstructionsHead)
		limited := c.library != "all"
		if typed != text || !strings.Contains(note, c.want) || strings.Contains(note, "no longer limits the libraries or labels") == limited || strings.Contains(note, scopeChangeRule) != limited {
			t.Errorf("step %d %v %v: %q", i, c.library, c.labels, b.lastSent())
		}
	}
	// The main library alone, closed to the person: the chat reads none,
	// and is told so, not that it has no limit.
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	closed := r.WithContext(foldergate.Close(r.Context(), &foldergate.Refusal{Status: 403, Reason: "closed for the test"}))
	if said := b.m.scopeWords(closed, []string{"kb"}, nil); said != noLibrarySaid {
		t.Errorf("closed: %q", said)
	}
	if said := b.m.scopeWords(closed, []string{"kb", "papers"}, nil); !strings.Contains(said, "one library: Papers.") {
		t.Errorf("closed, with another: %q", said)
	}
	if said := b.m.scopeWords(r, []string{"all"}, nil); said != "" {
		t.Errorf("every library: %q", said)
	}
}

// TestAMessageSentAgainKeepsALaterChange: a message that went with every
// library, whose answer the page did not get; the person unticks one; the
// page sends the message again, with the Scope it began with. The chat
// keeps the person's later choice.
func TestAMessageSentAgainKeepsALaterChange(t *testing.T) {
	b := newScopeBed(t)
	body := `{"text":"Look again.","sendId":"snd-again"}`
	if code, out := b.viewPost("/messages", body, scopeOf("all", nil, nil)); code != 200 {
		t.Fatalf("send: %d %s", code, out)
	}
	if code := b.scopePost(`{"library":` + mustJSON(allBut("papers")) + `}`); code != 200 {
		t.Fatalf("scope: %d", code)
	}
	if code, out := b.viewPost("/messages", body, scopeOf("all", nil, nil)); code != 200 {
		t.Fatalf("again: %d %s", code, out)
	}
	if lib := b.link().Library; scopeAll(lib) || slices.Contains(lib, "papers") {
		t.Errorf("widened back: %v", lib)
	}
	if got := b.call("search_kb", `{"query":"reservoir","library":"papers"}`); !strings.Contains(got, "outside this chat's scope") {
		t.Errorf("search_kb: %s", got)
	}
}
