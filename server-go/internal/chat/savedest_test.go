package chat

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// saveBed is a Studio people sign in to, with a main library, and alice,
// who has a space of her own, a library on one of her systems, and a
// folder bob shared with her for writing.
type saveBed struct {
	kb    string
	mux   *http.ServeMux
	stand *spaceStandIn
	c     *conversations.Conversation
	rel   string
	admin bool
	adds  bool
}

func newSaveBed(t *testing.T) *saveBed {
	dir := t.TempDir()
	b := &saveBed{kb: filepath.Join(dir, "kb"), adds: true}
	os.MkdirAll(b.kb, 0o755)
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": b.kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"),
			"STUDIO_NODE": "off", "AUTH_JWKS_URL": "http://127.0.0.1:1/jwks"}[k]
	})
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	b.mux = http.NewServeMux()
	kbpkg.Register(b.mux, a)
	Register(b.mux, a)
	b.stand = &spaceStandIn{files: map[string]string{}, libs: []kbpkg.Library{
		{ID: kbpkg.PrimaryID, Label: "Shared library", Writable: true, Primary: true},
		{ID: "u-runs", Label: "Runs", Writable: true, Mine: true, Site: "cluster-a"},
		{ID: "from-bob", Label: "Bob's notes", Space: true, Writable: true, SharedFrom: "bob"},
		{ID: "u-space", Label: "My library", Space: true, Writable: true},
		{ID: "site-docs", Label: "Site docs"},
	}}
	prevR, prevS, prevW, prevA := kbpkg.LibraryResolver, kbpkg.SpaceFiles, kbpkg.MainWriter, kbpkg.MainAdder
	kbpkg.LibraryResolver, kbpkg.SpaceFiles = b.stand, b.stand
	kbpkg.MainWriter = func(*http.Request) (bool, string) {
		return b.admin, "On a Studio with sign-in, the main library is read only: only its administrators change it."
	}
	kbpkg.MainAdder = func(*http.Request) (bool, string) {
		return b.adds, "You may add files to the main library; only its administrators change what is there."
	}
	t.Cleanup(func() {
		kbpkg.LibraryResolver, kbpkg.SpaceFiles, kbpkg.MainWriter, kbpkg.MainAdder = prevR, prevS, prevW, prevA
	})
	title := "Pump curves"
	owner := "alice"
	b.c = Default.Conv.Create(&title, owner)
	Default.Conv.RecordUserTurn(b.c.ID, "u1", "Which pump fits?", nil, "")
	Default.Conv.RecordAssistantTurn(b.c.ID, conversations.Message{ID: "a1", Role: "assistant", Content: sp("The P-200."), ParentID: sp("u1"), Timestamp: Default.Conv.Now()})
	b.rel = "chat-sessions/" + conversations.TranscriptName(b.c)
	return b
}

func alice(method, target, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	return auth.WithUser(r, &auth.User{ID: "1", Username: "alice"})
}

func (b *saveBed) call(t *testing.T, method, query, body string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, alice(method, "/api/chat/conversations/"+b.c.ID+"/save"+query, body))
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (b *saveBed) say(t *testing.T, id, role, text string) {
	t.Helper()
	if role == "user" {
		Default.Conv.RecordUserTurn(b.c.ID, id, text, nil, "")
	} else {
		Default.Conv.RecordAssistantTurn(b.c.ID, conversations.Message{ID: id, Role: "assistant", Content: sp(text), Timestamp: Default.Conv.Now()})
	}
}

func (b *saveBed) tool(t *testing.T, args string) *Outcome {
	t.Helper()
	out, ok := Default.executeInGo(alice("POST", "/api/chat/stream", ""), "save_chat_to_library", args, ToolCtx{ConversationID: sp(b.c.ID)})
	if !ok || out == nil {
		t.Fatalf("tool did not run: %+v", out)
	}
	return out
}

// The person chooses where a chat goes: their own library by default,
// the shared main library, said to be read by everyone, or another
// library they may write in; never one they may only read.
func TestSaveChatWhereThePersonChooses(t *testing.T) {
	b := newSaveBed(t)
	st, d := b.call(t, "GET", "", "")
	if st != 200 || d["library"] != "u-space" || d["space"] != true || d["readers"] != "Only you can read it there." {
		t.Fatalf("default %d %v", st, d)
	}
	var ids, readers []string
	for _, c := range d["choices"].([]any) {
		m := c.(map[string]any)
		ids = append(ids, m["library"].(string))
		readers = append(readers, m["readers"].(string))
	}
	if strings.Join(ids, ",") != "u-space,kb,u-runs,from-bob" {
		t.Errorf("choices %v", ids)
	}
	if readers[1] != "Everyone who uses this Studio can read it there." || !strings.Contains(readers[3], "bob's folder") || !strings.Contains(readers[2], "your account") {
		t.Errorf("readers %q", readers)
	}

	// Saved to a library by its name, then by its id.
	if st, d := b.call(t, "POST", "", `{"library":"runs"}`); st != 200 || d["library"] != "u-runs" {
		t.Errorf("by name %d %v", st, d)
	}
	if st, _ := b.call(t, "POST", "?library=from-bob", ""); st != 200 || b.stand.files["from-bob:"+b.rel] == "" || b.stand.files["u-runs:"+b.rel] == "" {
		t.Errorf("by id %d %v", st, b.stand.files)
	}
	if _, err := os.Stat(filepath.Join(b.kb, b.rel)); !os.IsNotExist(err) {
		t.Errorf("saved to the shared library too: %v", err)
	}
	// A library she may only read, or does not have, is refused.
	for _, want := range []string{`{"library":"site-docs"}`, `{"library":"nope"}`} {
		if st, _ := b.call(t, "POST", "", want); st != 404 {
			t.Errorf("%s: %d", want, st)
		}
	}
	if st, _ := b.call(t, "POST", "", `{"library":`); st != 400 {
		t.Errorf("bad body: %d", st)
	}

	// The shared library: everyone who signs in may add, so it is a choice,
	// and the copy there is not replaced by a later save.
	st, d = b.call(t, "POST", "", `{"library":"kb"}`)
	got, _ := os.ReadFile(filepath.Join(b.kb, b.rel))
	if st != 200 || d["shared"] != true || d["replaces"] != false || !strings.Contains(string(got), "The P-200.") {
		t.Fatalf("shared %d %v %q", st, d, got)
	}
	b.say(t, "u2", "user", "One more thing.")
	if st, d := b.call(t, "POST", "", `{"library":"Shared library"}`); st != 409 || !strings.Contains(d["error"].(string), "only an administrator can replace") {
		t.Errorf("again %d %v", st, d)
	}
	if got2, _ := os.ReadFile(filepath.Join(b.kb, b.rel)); string(got2) != string(got) {
		t.Errorf("the copy there was replaced")
	}
	// An administrator replaces it.
	b.admin = true
	if st, d := b.call(t, "POST", "?library=kb", ""); st != 200 || d["replaces"] != true {
		t.Errorf("admin %d %v", st, d)
	}
	if got2, _ := os.ReadFile(filepath.Join(b.kb, b.rel)); !strings.Contains(string(got2), "One more thing.") {
		t.Errorf("the administrator's save did not replace it")
	}
	// Settings keeps adding to administrators: the shared library is no
	// choice for her, and naming it says why.
	b.admin, b.adds = false, false
	st, d = b.call(t, "GET", "", "")
	for _, c := range d["choices"].([]any) {
		if c.(map[string]any)["library"] == "kb" {
			t.Errorf("the main library offered to one who may not add: %v", d)
		}
	}
	if st, d := b.call(t, "POST", "", `{"library":"kb"}`); st != 403 || !strings.Contains(d["error"].(string), "only its administrators") {
		t.Errorf("refused %d %v", st, d)
	}
}

// The assistant saves to the person's own library, and to the shared one
// only when the person asked for it there.
func TestSaveChatToolKeepsToThePersonsLibrary(t *testing.T) {
	b := newSaveBed(t)
	b.say(t, "u2", "user", "Save this chat.")
	out := b.tool(t, `{}`)
	if !strings.Contains(out.Result, "to My library as "+b.rel) || !strings.Contains(out.Result, "only they can read") || b.stand.files["u-space:"+b.rel] == "" {
		t.Errorf("own %+v", out)
	}
	// The model picks the shared library on its own: refused.
	out = b.tool(t, `{"library":"kb"}`)
	if !strings.Contains(out.Result, "Not saved") || !strings.Contains(out.Result, "everyone who uses this Studio can read it") {
		t.Errorf("unasked %+v", out)
	}
	if _, err := os.Stat(filepath.Join(b.kb, b.rel)); !os.IsNotExist(err) {
		t.Fatalf("saved to the shared library unasked: %v", err)
	}
	// Asked for by name: saved.
	b.say(t, "a2", "assistant", "Saved to My library.")
	b.say(t, "u3", "user", "Put a copy in the shared library too.")
	out = b.tool(t, `{"library":"Shared library"}`)
	if !strings.Contains(out.Result, "to Shared library as") || !strings.Contains(out.Result, "Everyone who uses this Studio can read that library") {
		t.Errorf("asked %+v", out)
	}
	if _, err := os.Stat(filepath.Join(b.kb, b.rel)); err != nil {
		t.Errorf("not saved there: %v", err)
	}
	// Another library by name.
	out = b.tool(t, `{"library":"Runs"}`)
	if !strings.Contains(out.Result, "to Runs as") || !strings.Contains(out.Result, "user's account") {
		t.Errorf("runs %+v", out)
	}
}

// With no library of their own, the assistant asks before the shared one,
// and a yes to its question saves there.
func TestSaveChatToolAsksBeforeTheSharedLibrary(t *testing.T) {
	b := newSaveBed(t)
	b.stand.libs = b.stand.libs[:1]
	b.say(t, "u2", "user", "Save this chat.")
	out := b.tool(t, `{}`)
	if !strings.Contains(out.Result, "Not saved") || !strings.Contains(out.Result, "no library of their own") || !strings.Contains(out.Result, "Ask the user") {
		t.Errorf("no own %+v", out)
	}
	if _, err := os.Stat(filepath.Join(b.kb, b.rel)); !os.IsNotExist(err) {
		t.Fatalf("saved unasked: %v", err)
	}
	b.say(t, "a2", "assistant", "You have no library of your own here. Save it to Shared library, which everyone can read?")
	b.say(t, "u3", "user", "Yes please.")
	// The route, too, saves there only when the library is named.
	st, d := b.call(t, "GET", "", "")
	if st != 200 || d["library"] != "kb" || d["shared"] != true {
		t.Errorf("where %d %v", st, d)
	}
	if st, d := b.call(t, "POST", "", ""); st != 409 || !strings.Contains(d["error"].(string), "no library of your own") {
		t.Errorf("unnamed %d %v", st, d)
	}
	if _, err := os.Stat(filepath.Join(b.kb, b.rel)); !os.IsNotExist(err) {
		t.Fatalf("saved unnamed: %v", err)
	}
	if out := b.tool(t, `{"library":"kb"}`); !strings.Contains(out.Result, "to Shared library as") {
		t.Errorf("after yes %+v", out)
	}
	// "no" to the question is not a yes.
	if askedFor(&conversations.Conversation{Messages: []conversations.Message{
		{Role: "assistant", Content: sp("Save it to Shared library?")}, {Role: "user", Content: sp("No, leave it.")},
	}}, "Shared library") {
		t.Error("a no counted as asking")
	}
}
