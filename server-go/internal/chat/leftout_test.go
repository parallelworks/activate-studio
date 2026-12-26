package chat

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// While the shared library follows its folders' permissions, a chat goes on
// with it left out (leftout.go). These tests run a chat through the gate as
// the server puts it in front of the chat routes, with a stand-in model that
// asks for the shared library every way it can, and look for the shared
// library's text, and the name of a file no one names, in everything the
// Studio sends the model, the page and the chat's record.

// hiddenName is the name of a file of the shared library that nothing asks
// for by name: a listing or a search is the only way to it.
const hiddenName = "zqhidden"

// ownText is in the person's other library.
const ownText = "ZQOWNTEXT"

type closedBed struct {
	m   *Module
	mux *http.ServeMux
	gw  *fakeGateway
	kb  string
}

// newClosedBed is a Studio with sign-in, the shared library and a library
// of the deployment's (Desktop), the setting turned on an hour ago, and a
// model that answers from gw. The shared library holds its text in a file,
// a hidden file, its conventions file, a persona and a chat
// attachment.
func newClosedBed(t *testing.T) *closedBed {
	dir := t.TempDir()
	gw := &fakeGateway{}
	gs := httptest.NewServer(gw)
	t.Cleanup(gs.Close)
	kb := filepath.Join(dir, "kb")
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	write(filepath.Join(kb, "zqreal.md"), "# Budgets "+sharedText+"\nbudgets "+sharedText+"\n")
	write(filepath.Join(kb, "shut", hiddenName+".md"), "budgets "+sharedText+"\n")
	write(filepath.Join(kb, conventionsFile), "Conventions: "+sharedText+"\n")
	write(filepath.Join(kb, "AGENTS.md"), "Agents: "+sharedText+"\n")
	write(filepath.Join(kb, ".agents", "zqpersona.md"), "---\nname: zqpersona\ndescription: "+sharedText+"\n---\nAlways say "+sharedText+".\n")
	write(filepath.Join(kb, "uploads", "chat", "ada", "zqattach.md"), "budgets "+sharedText+"\n")
	src := filepath.Join(dir, "src", "desktop")
	write(filepath.Join(src, "mine.md"), "# Mine\nbudgets "+ownText+"\n")
	ix := filepath.Join(dir, "idx", "desktop")
	write(filepath.Join(ix, "db.db"), "")
	defs, _ := json.Marshal([]map[string]any{{"id": "desktop", "label": "Desktop", "indexRoot": ix, "sourceRoot": src}})
	env := map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "PW_USER": "boss", "HOME": dir, "INDEX_BASE": filepath.Join(dir, "ix"),
		"KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "GUFI_BIN": filepath.Join(dir, "no-gufi"), "PW_CLI": filepath.Join(dir, "no-pw"),
		"STUDIO_LIBRARIES": string(defs), "STUDIO_NODE": "off", "PW_API_KEY": "k", "AI_ENABLED": "1"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	m.setAccess(&Access{GatewayBase: gs.URL + "/v1", DeploymentKey: "k"})
	// ada answers with an endpoint of her own: the stand-in model.
	base := gs.URL + "/v1"
	if err := m.Keys.Set("ada", "sk-adas-endpoint", &base, nil); err != nil {
		t.Fatal(err)
	}
	prevR, prevS := kbpkg.LibraryResolver, kbpkg.SpaceFiles
	kbpkg.LibraryResolver, kbpkg.SpaceFiles = nil, nil
	t.Cleanup(func() { kbpkg.LibraryResolver, kbpkg.SpaceFiles = prevR, prevS })
	b := &closedBed{m: m, mux: mux, gw: gw, kb: kb}
	b.turnedOn(time.Now().Add(-time.Hour))
	return b
}

// turnedOn is the setting in use since at: the start that put it in use
// began then, so this one began then or after.
func (b *closedBed) turnedOn(at time.Time) {
	b.m.A.SetFolderInUse(at.UTC().Format(time.RFC3339Nano))
	b.m.A.SetFolderState(app.FoldersOn)
}

// chat is a chat of ada's, made now.
func (b *closedBed) chat() string {
	title := "a chat"
	return b.m.Conv.Create(&title, "ada").ID
}

// send posts a chat message of ada's through the gate, as the server's
// folderGate does: refused where the gate refuses it and does not keep the
// others, closed where it keeps them.
func (b *closedBed) send(t *testing.T, path string, body map[string]any) (int, string) {
	t.Helper()
	return b.sendWith(t, path, body, nil)
}

// sendWith is send with these headers.
func (b *closedBed) sendWith(t *testing.T, path string, body map[string]any, hdr map[string]string) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", path, strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	r = auth.WithUser(r, &auth.User{ID: "ada", Username: "ada"})
	pattern := "POST " + path
	e, ok := foldergate.Routes[pattern]
	if !ok {
		t.Fatalf("%s is not in the gate's table", pattern)
	}
	w := httptest.NewRecorder()
	if b.m.foldersOn() {
		f := foldergate.Decide(true, e, pattern, r, false)
		if b.m.A.FolderState() == app.FoldersNotKnown {
			f = foldergate.DecideNotKnown(e, pattern, r)
			if f == nil || foldergate.KeepsOthers(e, r) {
				f = foldergate.NotKnownRefusal()
				r = r.WithContext(foldergate.Close(r.Context(), f))
				f = nil
			}
		}
		switch {
		case f != nil && !foldergate.KeepsOthers(e, r):
			w.WriteHeader(f.Status)
			json.NewEncoder(w).Encode(map[string]any{"error": f.Reason, "folderPermissions": true})
			return w.Code, w.Body.String()
		case f != nil:
			r = r.WithContext(foldergate.Close(r.Context(), f))
		case !foldergate.Marked(r.Context()):
			// Let through: closed all the same, for what is not built to
			// read the shared library as the person.
			if c := foldergate.ClosedFor(e, false); c != nil {
				r = r.WithContext(foldergate.Close(r.Context(), c))
			} else {
				r = r.WithContext(foldergate.Open(r.Context()))
			}
		}
	}
	b.mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// message is a chat message's body: the Studio assistant answers it.
func message(conv, text string, more map[string]any) map[string]any {
	body := map[string]any{"conversationId": conv, "userMessageId": "u-" + conv + "-" + time.Now().Format("150405.000000000"), "model": "test-model", "engine": "studio",
		"messages": []any{map[string]any{"role": "user", "content": text}}}
	for k, v := range more {
		body[k] = v
	}
	return body
}

// callsEach is a model's turn that calls each tool with its arguments.
func callsEach(cs ...[2]string) reply {
	var list []any
	for i, c := range cs {
		list = append(list, map[string]any{"index": i, "id": "c" + string(rune('a'+i)), "type": "function", "function": map[string]any{"name": c[0], "arguments": c[1]}})
	}
	return reply{frames: []any{delta(map[string]any{"tool_calls": list}), finish("tool_calls")}}
}

// everyWayIn is every tool call on the shared library a model can make,
// and the same reads on Desktop.
var everyWayIn = []([2]string){
	{"search_kb", `{"query":"budgets"}`},
	{"search_kb", `{"query":"budgets","library":"kb"}`},
	{"search_kb", `{"query":"budgets","library":"all"}`},
	{"search_kb", `{"query":"budgets","library":["kb","desktop"]}`},
	{"read_kb_file", `{"path":"zqreal.md"}`},
	{"read_kb_file", `{"path":"zqreal.md","library":"kb"}`},
	{"read_kb_file", `{"path":"kb:zqreal.md"}`},
	{"read_original", `{"path":"zqreal.md"}`},
	{"list_kb_dir", `{"path":""}`},
	{"list_kb_dir", `{"path":"shut","library":"kb"}`},
	{"get_labels", `{}`},
	{"query_corpus", `{"question":"budgets"}`},
	{"read_kb_file", `{"path":"mine.md","library":"desktop"}`},
	{"list_kb_dir", `{"path":"","library":"desktop"}`},
}

// saysNothingOfTheSharedLibrary fails where s holds the shared library's
// text or the hidden file's name.
func saysNothingOfTheSharedLibrary(t *testing.T, what, s string) {
	t.Helper()
	for _, w := range []string{sharedText, hiddenName} {
		if strings.Contains(s, w) {
			i := strings.Index(s, w)
			t.Errorf("%s holds %q: …%s…", what, w, s[max(0, i-200):min(len(s), i+100)])
		}
	}
}

// everything is what the Studio sent the model, the page and the record.
func (b *closedBed) everything(t *testing.T, conv, sse string) {
	t.Helper()
	b.gw.mu.Lock()
	reqs := append([]json.RawMessage(nil), b.gw.requests...)
	b.gw.mu.Unlock()
	for i, q := range reqs {
		saysNothingOfTheSharedLibrary(t, "model call "+string(rune('1'+i)), string(q))
	}
	saysNothingOfTheSharedLibrary(t, "the page's stream", sse)
	if c := b.m.Conv.Get(conv); c != nil {
		rec, _ := json.Marshal(c)
		saysNothingOfTheSharedLibrary(t, "the chat's record", string(rec))
	}
}

// requestOf is model call i as sent.
func (b *closedBed) requestOf(t *testing.T, i int) (system string, tools []string, raw string) {
	t.Helper()
	b.gw.mu.Lock()
	defer b.gw.mu.Unlock()
	if i >= len(b.gw.requests) {
		t.Fatalf("model call %d of %d", i+1, len(b.gw.requests))
	}
	var q struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Function struct{ Name string } `json:"function"`
		} `json:"tools"`
	}
	json.Unmarshal(b.gw.requests[i], &q)
	if len(q.Messages) > 0 {
		system, _ = q.Messages[0].Content.(string)
	}
	for _, x := range q.Tools {
		tools = append(tools, x.Function.Name)
	}
	return system, tools, string(b.gw.requests[i])
}

// TestAChatInAllLibrariesGoesOnWithTheSharedLibraryLeftOut: with every
// library chosen, a message goes on with Desktop. Each tool call on the
// shared library is refused by itself, whatever it names (none, kb, all,
// kb among others, kb at a path's front), the Studio's own search first
// reads Desktop alone, and the model is told that the shared library is
// left out. Its text and its files' names reach neither the model nor the
// page nor the chat's record, by any tool, by that first search, by the
// file linked with @, by an attachment of it already in the chat, by a
// persona kept in it, or by its conventions; Desktop's text reaches the
// model.
func TestAChatInAllLibrariesGoesOnWithTheSharedLibraryLeftOut(t *testing.T) {
	b := newClosedBed(t)
	conv := b.chat()
	b.gw.load([]reply{callsEach(everyWayIn...), text("Done.")})
	att := encodeAttachID("uploads/chat/ada/zqattach.md")
	st, sse := b.send(t, "/api/chat/stream", message(conv, "What do our notes say about budgets? See @[shut/"+hiddenName+".md] too", map[string]any{
		"library": "all", "agent": "zqpersona",
		"messages": []any{
			map[string]any{"role": "user", "content": "Here is a file", "attachment_ids": []any{att}},
			map[string]any{"role": "assistant", "content": "Thanks."},
			map[string]any{"role": "user", "content": "What do our notes say about budgets? See @[kb:zqreal.md] too"},
		},
	}))
	if st != 200 || !strings.Contains(sse, "Done.") {
		t.Fatalf("%d %s", st, sse)
	}
	b.everything(t, conv, sse)
	system, tools, first := b.requestOf(t, 0)
	if !strings.Contains(system, sharedLeftOutSaid) {
		t.Errorf("the model is not told that the shared library is left out: %.600s", system)
	}
	if !slices.Contains(tools, "search_kb") {
		t.Errorf("the library tools are not offered: %v", tools)
	}
	if strings.Contains(first, "zqattach") && !strings.Contains(first, "Attachment left out: zqattach.md") {
		t.Errorf("the attachment is read: %.400s", first)
	}
	_, _, second := b.requestOf(t, 1)
	// The calls that name the shared library, by kb, by kb among others or
	// by a list, each say why they did not run; "all", none named, and a
	// path, read Desktop.
	results := toolResults(t, second)
	if len(results) != len(everyWayIn) {
		t.Fatalf("%d results for %d calls", len(results), len(everyWayIn))
	}
	for i, c := range everyWayIn {
		refused := strings.HasPrefix(results[i], "Not available while the shared library follows its folders' permissions (Preview): ")
		if want := strings.Contains(c[1], `"kb"`) || c[0] == "get_labels"; refused != want {
			t.Errorf("%s %s: refused %v, want %v: %s", c[0], c[1], refused, want, results[i])
		}
	}
	if !strings.Contains(second, ownText) {
		t.Errorf("Desktop was not read: %.3000s", second)
	}
}

// TestAChatWithNoLibraryAnswersWithoutOne: a message that names no library,
// as someone whose only library is the shared one sends, goes on with no
// library: never the shared one in its place. No tool that reads a library
// is offered, the Studio searches nothing first, the model is told the
// chat reads none, and a call of one all the same does not run.
func TestAChatWithNoLibraryAnswersWithoutOne(t *testing.T) {
	// Without the key, and with null, as the page sends it for someone
	// whose only library is the shared one.
	for _, more := range []map[string]any{nil, {"library": nil}} {
		b := newClosedBed(t)
		conv := b.chat()
		b.gw.load([]reply{callsEach(everyWayIn...), text("A general answer.")})
		st, sse := b.send(t, "/api/chat/stream", message(conv, "What do our notes say about budgets?", more))
		if st != 200 || !strings.Contains(sse, "A general answer.") {
			t.Fatalf("%v: %d %s", more, st, sse)
		}
		b.everything(t, conv, sse)
		system, tools, first := b.requestOf(t, 0)
		if !strings.Contains(system, noLibrarySaid) {
			t.Errorf("%v: the model is not told the chat reads no library: %.600s", more, system)
		}
		for _, n := range tools {
			if libraryTool(n) {
				t.Errorf("%v: %s is offered to a chat that reads no library", more, n)
			}
		}
		if strings.Contains(first, `"role":"tool"`) {
			t.Errorf("%v: the Studio searched first: %.800s", more, first)
		}
		_, _, second := b.requestOf(t, 1)
		if strings.Contains(second, ownText) {
			t.Errorf("%v: a library was read in a chat that reads none: %.2000s", more, second)
		}
	}
}

// TestAMessageAboutTheSharedLibraryAloneIsRefused: a message that names
// the shared library alone is refused with the gate's sentence, and so is
// one whose piko session would start in it: nothing reaches the model.
func TestAMessageAboutTheSharedLibraryAloneIsRefused(t *testing.T) {
	b := newClosedBed(t)
	conv := b.chat()
	for _, lib := range []any{"kb", []any{"kb"}, " KB "} {
		st, body := b.send(t, "/api/chat/stream", message(conv, "What is here?", map[string]any{"library": lib}))
		if st != 403 || !strings.Contains(body, "the assistant does not read it as you yet") {
			t.Errorf("library %v: %d %s", lib, st, body)
		}
	}
	st, sse := b.send(t, "/api/chat/stream", message(conv, "What is here?", map[string]any{"library": "desktop", "pwcodeLibrary": "kb"}))
	if st != 200 || !strings.Contains(sse, "event: error") || !strings.Contains(sse, "the assistant does not read it as you yet") {
		t.Errorf("a piko chat started in the shared library: %d %s", st, sse)
	}
	if len(b.gw.requests) != 0 {
		t.Errorf("%d model calls", len(b.gw.requests))
	}
}

// TestAChatFromBeforeDoesNotGoOn: a chat made before the setting was on
// may hold what the shared library gave it then, in its history and in a
// piko session's own: its next message is refused, saying to start a new
// chat, its words kept, and nothing reaches the model. A chat made since
// goes on. Not known when the permissions came into use, a chat begun
// since this start goes on, and one begun before is told that.
func TestAChatFromBeforeDoesNotGoOn(t *testing.T) {
	b := newClosedBed(t)
	old := b.chat()
	on := time.Now().Add(time.Second)
	b.turnedOn(on)
	time.Sleep(1100 * time.Millisecond)
	fresh := b.chat()
	b.gw.load([]reply{text("Answered.")})
	st, sse := b.send(t, "/api/chat/stream", message(old, "And the budgets?", map[string]any{"library": "desktop"}))
	if st != 200 || !strings.Contains(sse, chatFromBefore) || len(b.gw.requests) != 0 {
		t.Fatalf("a chat from before: %d %s (%d model calls)", st, sse, len(b.gw.requests))
	}
	if c := b.m.Conv.Get(old); c == nil || !slices.ContainsFunc(c.Messages, func(m conversations.Message) bool { return m.Unsent && m.Text() == "And the budgets?" }) {
		t.Errorf("its words were not kept: %+v", c)
	}
	st, sse = b.send(t, "/api/chat/stream", message(fresh, "And the budgets?", map[string]any{"library": "desktop"}))
	if st != 200 || !strings.Contains(sse, "Answered.") {
		t.Errorf("a chat made since: %d %s", st, sse)
	}
	// Not known when, with this start between the two chats.
	b.m.A.SetFolderInUse("")
	b.m.startedAt = on.Truncate(time.Millisecond)
	if why := b.m.fromBefore(b.closedReq(), b.m.Conv.Get(fresh)); why != "" {
		t.Errorf("not known when, a chat begun since this start: %q", why)
	}
	if why := b.m.fromBefore(b.closedReq(), b.m.Conv.Get(old)); why != chatNotKnownSince {
		t.Errorf("not known when, a chat begun before this start: %q", why)
	}
	if why := b.m.sessionFromBefore(b.closedReq(), time.Now().UTC().Format(time.RFC3339Nano)); why != "" {
		t.Errorf("a session made since this start, not known when: %q", why)
	}
	if why := b.m.sessionFromBefore(b.closedReq(), time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)); why != sessionNotKnownSince {
		t.Errorf("a session made before this start, not known when: %q", why)
	}
	b.turnedOn(time.Now().Add(-time.Minute))
	if why := b.m.sessionFromBefore(b.closedReq(), time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)); why != sessionFromBeforeSaid {
		t.Errorf("a session from before: %q", why)
	}
	if why := b.m.sessionFromBefore(b.closedReq(), time.Now().UTC().Format(time.RFC3339Nano)); why != "" {
		t.Errorf("a session made since: %q", why)
	}
	if why := b.m.sessionFromBefore(httptest.NewRequest("POST", "/", nil), time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)); why != "" {
		t.Errorf("a request the gate did not close: %q", why)
	}
}

// closedReq is a request of ada's the gate closed.
func (b *closedBed) closedReq() *http.Request {
	r := auth.WithUser(httptest.NewRequest("POST", "/api/chat/stream", nil), &auth.User{ID: "ada", Username: "ada"})
	return r.WithContext(foldergate.Close(r.Context(), &foldergate.Refusal{Status: 403, Reason: "closed"}))
}

// TestWhileNotKnownAChatGoesOnClosed: while it is not known whether the
// shared library follows its folders' permissions, a chat goes on with it
// left out, as with the setting on: nothing of it reaches the model.
func TestWhileNotKnownAChatGoesOnClosed(t *testing.T) {
	b := newClosedBed(t)
	b.m.A.SetFolderState(app.FoldersNotKnown)
	conv := b.chat()
	b.gw.load([]reply{callsEach(everyWayIn...), text("Done.")})
	st, sse := b.send(t, "/api/chat/stream", message(conv, "What do our notes say about budgets?", map[string]any{"library": "all"}))
	if st != 200 || !strings.Contains(sse, "Done.") {
		t.Fatalf("%d %s", st, sse)
	}
	b.everything(t, conv, sse)
	if st, body := b.send(t, "/api/chat/stream", message(conv, "What is here?", map[string]any{"library": "kb"})); st != 403 || !strings.Contains(body, "Only administrators") {
		t.Errorf("the shared library alone: %d %s", st, body)
	}
}

// TestNotKnownWithNoRecordOfWhenAChatBegunSinceGoesOn: not known, the
// choice's record unread and its at missing, nothing says when the
// permissions came into use. A chat begun since this start goes on closed,
// and a new one too; one begun before is told that whether the library
// followed its folders' permissions then is not known, never that it began
// before they did.
func TestNotKnownWithNoRecordOfWhenAChatBegunSinceGoesOn(t *testing.T) {
	b := newClosedBed(t)
	old := b.chat()
	time.Sleep(5 * time.Millisecond)
	b.m.startedAt = time.Now().Truncate(time.Millisecond)
	b.m.A.SetFolderInUse("")
	b.m.A.Cfg.IndexInUse.Choice = config.IndexAccess{}
	b.m.A.SetFolderState(app.FoldersNotKnown)
	for _, conv := range []string{b.chat(), b.chat()} {
		b.gw.load([]reply{text("Answered.")})
		st, sse := b.send(t, "/api/chat/stream", message(conv, "And the budgets?", map[string]any{"library": "desktop"}))
		if st != 200 || !strings.Contains(sse, "Answered.") {
			t.Errorf("a chat begun since this start: %d %s", st, sse)
		}
	}
	st, sse := b.send(t, "/api/chat/stream", message(old, "And the budgets?", map[string]any{"library": "desktop"}))
	if st != 200 || !strings.Contains(sse, chatNotKnownSince) || strings.Contains(sse, chatFromBefore) {
		t.Errorf("a chat begun before this start: %d %s", st, sse)
	}
}

// TestWhenItCameIntoUseIsTheLineAlone: known, the time the folder
// permissions came into use is the line by itself, not the earlier of it
// and this start, so a start with its clock set back does not let a chat
// begun before that time go on.
func TestWhenItCameIntoUseIsTheLineAlone(t *testing.T) {
	b := newClosedBed(t)
	b.m.startedAt = time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	before := b.chat()
	time.Sleep(5 * time.Millisecond)
	b.turnedOn(time.Now())
	time.Sleep(5 * time.Millisecond)
	st, sse := b.send(t, "/api/chat/stream", message(before, "And the budgets?", map[string]any{"library": "desktop"}))
	if st != 200 || !strings.Contains(sse, chatFromBefore) {
		t.Errorf("a chat begun after this start but before it came into use: %d %s", st, sse)
	}
	b.gw.load([]reply{text("Answered.")})
	st, sse = b.send(t, "/api/chat/stream", message(b.chat(), "And the budgets?", map[string]any{"library": "desktop"}))
	if st != 200 || !strings.Contains(sse, "Answered.") {
		t.Errorf("a chat begun since: %d %s", st, sse)
	}
}

// TestTheAgentsToolsAreRefusedWhileClosed: sessions and tasks delegated
// before may work in the shared library's folders, so their lists, their
// results and what moves them on are refused on a closed call, an
// administrator's too, as agent_status is; with the setting off they run.
func TestTheAgentsToolsAreRefusedWhileClosed(t *testing.T) {
	b := newClosedBed(t)
	for _, name := range []string{"task_status", "agent_sessions", "agent_steer", "agent_goal", "agent_approve", "agent_status"} {
		args := map[string]any{"id": "t1", "session": "s1", "site": "local", "text": "go on"}
		for _, who := range []string{"ada", "boss"} {
			r := auth.WithUser(httptest.NewRequest("POST", "/api/chat/stream", nil), &auth.User{ID: who, Username: who})
			r = r.WithContext(foldergate.Close(r.Context(), &foldergate.Refusal{Status: 403, Reason: "closed"}))
			out := b.m.folderRefusal(r, name, args, ToolCtx{Library: []string{"desktop"}}, false, false)
			if out == nil || !strings.Contains(out.Result, "Not available while the shared library follows its folders' permissions (Preview)") {
				t.Errorf("%s, %s: %+v", name, who, out)
			}
		}
	}
	b.m.A.SetFolderState(app.FoldersOff)
	if out := b.m.folderRefusal(b.closedReq(), "task_status", map[string]any{"id": "t1"}, ToolCtx{}, false, false); out != nil {
		t.Errorf("with the setting off: %+v", out)
	}
}

// TestPikoIsToldInItsInstructionsNotInThePersonsMessage: a piko session
// made for a closed chat is told in its own instructions that the shared
// library is left out (sessionClosedNote, in pwcodeSession's prompt, a
// relayed session's instructions and a harness's first message), worded
// to stay true for the session's life, the setting off again included;
// what goes with the person's message says
// only a scope the person set, as before, less the shared library. (On a
// Studio with sign-in only, where piko works in the person's own folder:
// the bed's walk shows the message as the person wrote it.)
func TestPikoIsToldInItsInstructionsNotInThePersonsMessage(t *testing.T) {
	b := newClosedBed(t)
	none := withNoLibrary(b.closedReq(), []string{noLibrary})
	if got := sessionClosedNote(none); got != "\n\n"+sessionNoLibrarySaid {
		t.Errorf("no library: %q", got)
	}
	// It stays true after the setting goes off and the session is used
	// again: left out for now, and a tool that answers from it may be used.
	if got := sessionClosedNote(b.closedReq()); got != "\n\n"+sessionLeftOutSaid || !strings.Contains(got, "for now") || !strings.Contains(got, "the setting has changed") || strings.Contains(got, "Never") {
		t.Errorf("other libraries: %q", got)
	}
	if got := sessionClosedNote(httptest.NewRequest("POST", "/", nil)); got != "" {
		t.Errorf("not closed: %q", got)
	}
	said := func(r *http.Request, body map[string]any) string {
		raw, _ := json.Marshal(body)
		var sb streamBody
		json.Unmarshal(raw, &sb)
		var l conversations.PWCodeLink
		return b.m.pwScope(r, &sb, &l)
	}
	for _, body := range []map[string]any{{}, {"library": nil}, {"library": "all"}} {
		if got := said(none, body); got != "" {
			t.Errorf("%v: said with the message: %q", body, got)
		}
	}
	if got := said(b.closedReq(), map[string]any{"labelScope": []any{"finance"}}); !strings.Contains(got, "labeled: finance") || strings.Contains(got, "folders' permissions") {
		t.Errorf("a label scope: %q", got)
	}
	if got := saidScope(b.closedReq(), []string{"kb", "desktop", "other"}); !slices.Equal(got, []string{"desktop", "other"}) {
		t.Errorf("the shared library among others: %v", got)
	}
	for _, scope := range [][]string{nil, {"all"}} {
		if got := saidScope(b.closedReq(), scope); !slices.Equal(got, scope) {
			t.Errorf("%v: %v", scope, got)
		}
	}
	if got := saidScope(httptest.NewRequest("POST", "/", nil), []string{"kb", "desktop"}); !slices.Equal(got, []string{"kb", "desktop"}) {
		t.Errorf("not closed, as before: %v", got)
	}
}

// TestScopeLeftOut: the scope a closed chat reads.
func TestScopeLeftOut(t *testing.T) {
	b := newClosedBed(t)
	r := b.closedReq()
	for _, c := range []struct {
		in, want []string
	}{
		{nil, []string{noLibrary}},
		{[]string{"kb"}, []string{noLibrary}},
		{[]string{"all"}, []string{"desktop"}},
		{[]string{"kb", "desktop"}, []string{"desktop"}},
		{[]string{"desktop"}, []string{"desktop"}},
		{[]string{"KB"}, []string{noLibrary}},
	} {
		if got := b.m.leftOut(r, c.in); !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.in, got, c.want)
		}
		if got := b.m.leftOut(httptest.NewRequest("POST", "/", nil), c.in); !slices.Equal(got, c.in) {
			t.Errorf("not closed, %v: %v", c.in, got)
		}
	}
	if _, err := defaultLibrary(ToolCtx{Library: []string{noLibrary}}); err == nil {
		t.Error("a chat that reads no library has a default library")
	}
	if one := scopeOne([]string{noLibrary}); one != "" {
		t.Errorf("scopeOne: %q", one)
	}
}

// toolResults is the tool messages of a model call, in order.
func toolResults(t *testing.T, raw string) []string {
	t.Helper()
	var q struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	json.Unmarshal([]byte(raw), &q)
	var out []string
	for _, mm := range q.Messages {
		if mm.Role == "tool" {
			out = append(out, mm.Content)
		}
	}
	return out
}

// TestTheSameChatWithTheSettingOffReadsTheSharedLibrary: the control. The
// same message and calls, with the setting off, reach the shared library:
// its text and its hidden file's name come back, so the tests above would
// see them where the gate let them through.
func TestTheSameChatWithTheSettingOffReadsTheSharedLibrary(t *testing.T) {
	b := newClosedBed(t)
	b.m.A.SetFolderState(app.FoldersOff)
	conv := b.chat()
	b.gw.load([]reply{callsEach(everyWayIn...), text("Done.")})
	st, sse := b.send(t, "/api/chat/stream", message(conv, "What do our notes say about budgets?", map[string]any{"library": "all"}))
	if st != 200 || !strings.Contains(sse, "Done.") {
		t.Fatalf("%d %s", st, sse)
	}
	_, _, second := b.requestOf(t, 1)
	for _, w := range []string{sharedText, hiddenName} {
		if !strings.Contains(second, w) {
			t.Errorf("with the setting off the calls did not reach %q: %.3000s", w, second)
		}
	}
	system, _, _ := b.requestOf(t, 0)
	if strings.Contains(system, sharedLeftOutSaid) || strings.Contains(system, noLibrarySaid) {
		t.Errorf("with the setting off the model is told of a closed library")
	}
}

// mcp is a JSON-RPC call to /api/mcp with the piko session token of ada's
// chat conv, through the gate.
func (b *closedBed) mcp(t *testing.T, conv, method string, params map[string]any) string {
	t.Helper()
	tok, err := b.m.issueChatToken(&auth.User{ID: "ada", Username: "ada"}, conv)
	if err != nil {
		t.Fatal(err)
	}
	st, out := b.sendWith(t, "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, map[string]string{"Authorization": "Bearer " + tok})
	if st != 200 {
		t.Fatalf("%s: %d %s", method, st, out)
	}
	return out
}

// pikoChat is a chat of ada's with a piko session made now, its scope lib.
func (b *closedBed) pikoChat(lib []string) string {
	conv := b.chat()
	b.m.Conv.SetPWCode(conv, &conversations.PWCodeLink{Site: "local", Session: "s-" + conv, CreatedAt: b.m.Conv.Now(), Library: lib})
	return conv
}

// TestPikoReachesTheToolsWithTheSharedLibraryLeftOut: piko's session
// reaches the Studio's tools through /api/mcp while the shared library is
// closed, and each call on the shared library is refused by itself; one in
// all libraries reads the person's others. A chat that reads no library
// lists no tool that reads one, and a call of one is no tool. A session of
// a chat from before is refused on each call.
func TestPikoReachesTheToolsWithTheSharedLibraryLeftOut(t *testing.T) {
	b := newClosedBed(t)
	call := func(conv, name, args string) string {
		var a map[string]any
		json.Unmarshal([]byte(args), &a)
		out := b.mcp(t, conv, "tools/call", map[string]any{"name": name, "arguments": a})
		saysNothingOfTheSharedLibrary(t, "piko's "+name+" "+args, out)
		return out
	}
	all := b.pikoChat([]string{"all"})
	if list := b.mcp(t, all, "tools/list", nil); !strings.Contains(list, `"search_kb"`) {
		t.Errorf("all libraries: no library tools: %.300s", list)
	}
	for _, c := range everyWayIn {
		out := call(all, c[0], c[1])
		refused := strings.Contains(out, "Not available while the shared library follows its folders' permissions (Preview)")
		if want := strings.Contains(c[1], `"kb"`) || c[0] == "get_labels"; refused != want {
			t.Errorf("all libraries, %s %s: refused %v, want %v: %.300s", c[0], c[1], refused, want, out)
		}
	}
	if out := call(all, "read_kb_file", `{"path":"mine.md","library":"desktop"}`); !strings.Contains(out, ownText) {
		t.Errorf("all libraries: Desktop not read: %.300s", out)
	}
	for _, lib := range [][]string{nil, {"kb"}} {
		none := b.pikoChat(lib)
		list := b.mcp(t, none, "tools/list", nil)
		for n := range foldergate.Tools {
			if libraryTool(n) && strings.Contains(list, `"name":"`+n+`"`) {
				t.Errorf("scope %v: %s is listed to a chat that reads no library", lib, n)
			}
		}
		if out := call(none, "search_kb", `{"query":"budgets"}`); !strings.Contains(out, "unknown tool") {
			t.Errorf("scope %v: search_kb ran: %.300s", lib, out)
		}
	}
	old := b.pikoChat([]string{"desktop"})
	b.turnedOn(time.Now().Add(time.Second))
	time.Sleep(1100 * time.Millisecond)
	if out := call(old, "read_kb_file", `{"path":"mine.md","library":"desktop"}`); !strings.Contains(out, chatFromBefore) {
		t.Errorf("a session of a chat from before: %.300s", out)
	}
}

// TestASessionListsWhatTheStudioChecks: as a piko session is made, before
// the chat holds it, the Studio checks that it lists the tools the chat is
// offered; through the session's own token the Studio's MCP lists each of
// them, in a chat that reads no library and in one in all libraries, and
// none that reads a library where the chat reads none.
func TestASessionListsWhatTheStudioChecks(t *testing.T) {
	b := newClosedBed(t)
	// With the platform, so its tools and the agents' are offered too.
	b.m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	for _, scope := range [][]string{nil, {"all"}} {
		r := httptest.NewRequest("POST", "/api/chat/stream", nil)
		r = auth.WithUser(r, &auth.User{ID: "ada", Username: "ada"})
		r = r.WithContext(foldergate.Close(r.Context(), &foldergate.Refusal{Status: 403, Reason: "closed"}))
		r = withNoLibrary(r, b.m.leftOut(r, scope))
		want := specNames(b.m.chatTools(r, true))
		conv := b.chat()
		tok, err := b.m.issueSessionToken(r, conv)
		if err != nil {
			t.Fatal(err)
		}
		st, list := b.sendWith(t, "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, map[string]string{"Authorization": "Bearer " + tok})
		if st != 200 {
			t.Fatalf("scope %v: %d %s", scope, st, list)
		}
		for _, n := range want {
			if !strings.Contains(list, `"name":"`+n+`"`) {
				t.Errorf("scope %v: the session does not list %s, which the Studio checks for", scope, n)
			}
		}
		for n := range foldergate.Tools {
			if listed := strings.Contains(list, `"name":"`+n+`"`); libraryTool(n) && listed && scope == nil {
				t.Errorf("scope %v: %s is listed to a chat that reads no library", scope, n)
			}
		}
		if scope != nil && !strings.Contains(list, `"name":"search_kb"`) {
			t.Errorf("all libraries: search_kb is not listed: %.300s", list)
		}
	}
}

// TestContinueRefusesASessionFromBeforeWhileClosed: continuing a piko
// session in a chat, while the shared library is closed, is refused for a
// session made before the setting was on, saying why, before anything is
// asked of the person or attached; one made since goes on.
func TestContinueRefusesASessionFromBeforeWhileClosed(t *testing.T) {
	f := &fakePW{script: helloTurn, detail: map[string]any{"history": earlierTurns, "model": "m1", "workspace": "/home/me/repo",
		"createdAt": time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339Nano)}}
	m, base, _ := continueModule(t, f, "d1")
	h := lastTestServer.Config.Handler
	lastTestServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(foldergate.Close(r.Context(), &foldergate.Refusal{Status: 403, Reason: "closed"})))
	})
	m.A.SetFolderInUse(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano))
	m.A.SetFolderState(app.FoldersOn)
	code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/continue", `{"machine":"m1","session":"s1","confirmed":true}`)
	if code != 409 || !strings.Contains(mustJSON(out), sessionFromBeforeSaid) || f.attached != 0 {
		t.Fatalf("a session from before: %d %v (attached %d)", code, out, f.attached)
	}
	f.detail["createdAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/continue", `{"machine":"m1","session":"s1"}`); code != 200 || out["confirm"] == nil {
		t.Errorf("a session made since: %d %v", code, out)
	}
}
