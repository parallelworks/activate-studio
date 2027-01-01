package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// v1239Said is what v1.239 told a session of a Scope of several libraries:
// their ids.
func v1239Said(ids ...string) string {
	return "The user has scoped this conversation to these libraries: " + strings.Join(ids, ", ") + ". search_kb and query_corpus search them, and only them: \"all\" means all of these, and a library outside them is not searched. read_kb_file, read_original and list_kb_dir work in one library at a time: pass the library a search result names."
}

// asWritten makes the chat's link as a version before ScopeTold left it:
// its Scope, what its session was told of it, and no record by id.
func (b *scopeBed) asWritten(library []string, note string) {
	b.t.Helper()
	b.m.changeLink(b.m.Conv.Get(b.chat), func(l *conversations.PWCodeLink) {
		l.Library, l.LabelScope, l.ScopeNote, l.ScopeTold = library, nil, note, nil
	})
}

// said is what the session was told with the last message, after what
// the person typed ("" for nothing), and whether the typed words stayed
// and the Studio's were closed.
func (b *scopeBed) said(typed string) string {
	b.t.Helper()
	got, note, told := strings.Cut(b.lastSent(), relayInstructionsHead)
	if got != typed {
		b.t.Errorf("typed %q, sent %q", typed, b.lastSent())
	}
	if told && b.m.cutMessage(b.lastSent()) != typed {
		b.t.Errorf("the Studio's words not closed: %q", b.lastSent())
	}
	words, _, _ := strings.Cut(note, toldEndOpen)
	return words
}

// TestAChatFromBeforeIsNotToldItsScopeChanged: a piko chat a version
// before ScopeTold left, its Scope untouched, is told its libraries once
// as they are, without "changed" and the rule on what came earlier; a
// Scope really changed is told as a change.
func TestAChatFromBeforeIsNotToldItsScopeChanged(t *testing.T) {
	two := []string{"kb", "papers"}
	cases := []struct {
		name    string
		library []string
		note    string
		sent    []any
		// want: what the session is told; changed: as a change.
		want    string
		changed bool
	}{
		// v1.239 said the libraries by id, and nothing of one library.
		{"v1.239, two, the same", two, v1239Said("kb", "papers"), []any{"kb", "papers"}, "these libraries: My library, Papers.", false},
		{"v1.239, one, the same", []string{"papers"}, "", []any{"papers"}, "one library: Papers.", false},
		{"v1.239, two, changed", two, v1239Said("kb", "papers"), []any{"desktop"}, "one library: Desktop.", true},
		{"v1.239, one, changed", []string{"papers"}, "", []any{"papers", "notes"}, "these libraries: Papers, Notes.", true},
		// v1.239.4 said them by name: the same words say nothing.
		{"v1.239.4, two, the same", two, "", []any{"kb", "papers"}, "", false},
		{"v1.239.4, one, the same", []string{"papers"}, "", []any{"papers"}, "", false},
		{"v1.239.4, two, changed", two, "", []any{"papers"}, "one library: Papers.", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newScopeBed(t)
			note := c.note
			if strings.HasPrefix(c.name, "v1.239.4") {
				note = b.m.scopeWords(toldReq(), c.library, nil)
			}
			b.asWritten(c.library, note)
			b.viewPost("/messages", `{"text":"Go on.","sendId":"snd-1"}`, scopeOf(c.sent, nil, nil))
			got := b.said("Go on.")
			switch {
			case c.want == "" && got != "":
				t.Errorf("told %q", got)
			case c.want != "" && !strings.Contains(got, c.want):
				t.Errorf("told %q, want %q", got, c.want)
			case strings.Contains(got, "changed") != c.changed || strings.Contains(got, scopeChangeRule) != c.changed:
				t.Errorf("changed %v: %q", c.changed, got)
			}
			// Once: the next message with the same Scope is sent as typed.
			b.viewPost("/messages", `{"text":"And then?","sendId":"snd-2"}`, scopeOf(c.sent, nil, nil))
			if got := b.said("And then?"); got != "" {
				t.Errorf("told again: %q", got)
			}
			if l := b.link(); l.ScopeTold == nil || l.ScopeTold.Before || l.ScopeTold.Note != l.ScopeNote {
				t.Errorf("kept: %+v %q", l.ScopeTold, l.ScopeNote)
			}
		})
	}
	// A change in the Scope menu of a chat from before, then its next
	// message: a change, measured from the Scope it had.
	b := newScopeBed(t)
	b.asWritten(two, v1239Said("kb", "papers"))
	b.scopePost(`{"library":["kb","desktop"]}`)
	b.viewPost("/messages", `{"text":"Go on.","sendId":"snd-1"}`, scopeOf([]any{"kb", "desktop"}, nil, nil))
	if got := b.said("Go on."); !strings.Contains(got, "changed") || !strings.Contains(got, scopeChangeRule) || !strings.Contains(got, "My library, Desktop") {
		t.Errorf("a change in the menu: %q", got)
	}
}

// renameLibrary gives a library another name, as the person does in the
// Studio.
func renameLibrary(t *testing.T, m *Module, id, name string) {
	t.Helper()
	viewer := libraries.ViewerOf(userID(toldReq()))
	target, err := m.Corpus.Reg.NameTargetOf(context.Background(), id, m.primaryLabel(), viewer, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Corpus.Reg.SetName(target, viewer, name); err != nil {
		t.Fatal(err)
	}
}

// TestARenamedLibraryInAPikoChatsScope: a library renamed between two
// messages is said by its name now in one line, not as a change; a real
// change with a rename is a change, by the names now; only other words
// for the same Scope say nothing.
func TestARenamedLibraryInAPikoChatsScope(t *testing.T) {
	b := newScopeBed(t)
	scope := scopeOf([]any{"desktop", "papers"}, nil, nil)
	b.viewPost("/messages", `{"text":"First.","sendId":"snd-1"}`, scope)
	if got := b.said("First."); !strings.Contains(got, "changed") {
		t.Fatalf("from every library: %q", got)
	}
	renameLibrary(t, b.m, "papers", "Survey papers")
	b.viewPost("/messages", `{"text":"Second.","sendId":"snd-2"}`, scope)
	if got := b.said("Second."); got != "The library Papers in this chat's Scope is now named Survey papers." {
		t.Errorf("renamed: %q", got)
	}
	b.viewPost("/messages", `{"text":"Third.","sendId":"snd-3"}`, scope)
	if got := b.said("Third."); got != "" {
		t.Errorf("told again: %q", got)
	}
	// A rename with a real change: the change, by the names now.
	renameLibrary(t, b.m, "desktop", "Work desktop")
	b.viewPost("/messages", `{"text":"Fourth.","sendId":"snd-4"}`, scopeOf([]any{"desktop", "papers", "notes"}, nil, nil))
	if got := b.said("Fourth."); !strings.Contains(got, "changed") || !strings.Contains(got, "Work desktop, Survey papers, Notes") || strings.Contains(got, "now named") {
		t.Errorf("a change and a rename: %q", got)
	}
	// Words of ours that differ for the same Scope, as a release may
	// reword them: nothing.
	b.m.changeLink(b.m.Conv.Get(b.chat), func(l *conversations.PWCodeLink) {
		l.ScopeNote = "Older words for the same Scope."
		l.ScopeTold.Note = l.ScopeNote
	})
	b.viewPost("/messages", `{"text":"Fifth.","sendId":"snd-5"}`, scopeOf([]any{"desktop", "papers", "notes"}, nil, nil))
	if got := b.said("Fifth."); got != "" {
		t.Errorf("only the words: %q", got)
	}
	if l := b.link(); !strings.Contains(l.ScopeNote, "Work desktop, Survey papers, Notes") || l.ScopeTold.Note != l.ScopeNote {
		t.Errorf("kept: %q", l.ScopeNote)
	}
}

// TestScopeToTell: each case, as a harness chat takes it too.
func TestScopeToTell(t *testing.T) {
	rec := func(note string, before bool, lib, names, labels []string) *conversations.ScopeTold {
		return &conversations.ScopeTold{Library: lib, Names: names, Labels: labels, Note: note, Before: before}
	}
	two, names := []string{"kb", "papers"}, []string{"My library", "Papers"}
	now := rec("these libraries: My library, Papers.", false, two, names, nil)
	for _, c := range []struct {
		name string
		was  *conversations.ScopeTold
		kind scopeTell
		said string
	}{
		{"a new session", nil, tellAsIs, now.Note},
		{"a new session, no limit", nil, tellNothing, ""},
		{"from before, other words", rec("kb, papers", true, two, nil, nil), tellAsIs, now.Note},
		{"from before, the same words", rec(now.Note, true, two, nil, nil), tellNothing, ""},
		{"from before, another Scope", rec(now.Note, true, []string{"papers"}, nil, nil), tellChanged, now.Note},
		{"labels", rec(now.Note, false, two, names, []string{"finance"}), tellChanged, now.Note},
		{"only the words", rec("older words", false, two, names, nil), tellNothing, ""},
		{"renamed", rec("older words", false, two, []string{"kb", "Papers"}, nil), tellRenamed, "The library kb in this chat's Scope is now named My library."},
		{"two renamed", rec(now.Note, false, two, []string{"kb", "Notes"}, nil), tellRenamed, "Libraries in this chat's Scope have new names: kb is now named My library; Notes is now named Papers."},
	} {
		n := now
		if c.name == "a new session, no limit" {
			n = rec("", false, nil, nil, nil)
		}
		if kind, said := scopeToTell(c.was, n); kind != c.kind || said != c.said {
			t.Errorf("%s: %v %q", c.name, kind, said)
		}
	}
	// A chat from before whose Scope now has no limit, told one: that it
	// has none, not that it changed.
	if kind, said := scopeToTell(rec("kb, papers", true, nil, nil, nil), rec("", false, nil, nil, nil)); kind != tellAsIs || said != scopeNoLimitSaid {
		t.Errorf("no limit now: %v %q", kind, said)
	}
}

// toldReq is a request of the person the bed's chats are.
func toldReq() *http.Request { return httptest.NewRequest(http.MethodPost, "/", nil) }

// TestAHarnessChatFromBeforeIsNotToldItsScopeChanged: the same for a chat
// an outside harness answers.
func TestAHarnessChatFromBeforeIsNotToldItsScopeChanged(t *testing.T) {
	env, _ := eightFolders(t, "")
	env["GUFI_BIN"] = "/nonexistent"
	m, srv, _, _ := newTestModule(t, env)
	f := &fakeHarness{relays: true, run: says("Done.")}
	m.harnesses = []harnessEntry{{h: f, on: func() bool { return true }}}
	os.MkdirAll(m.kbRoot(), 0o755)
	c := m.Conv.Create(nil, "")
	two := []any{"kb", "papers"}
	askIt(t, srv.URL, c.ID, "u1", "Find the survey", map[string]any{"library": two})
	sent := func() string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.sent[len(f.sent)-1].Text
	}
	ask := func(id, text string, library any) string {
		t.Helper()
		last := m.Conv.Get(c.ID).Messages
		askIt(t, srv.URL, c.ID, id, text, map[string]any{"library": library, "parentMessageId": last[len(last)-1].ID, "engine": nil})
		s := sent()
		if !strings.HasSuffix(s, text) {
			t.Fatalf("%s: %q", text, s)
		}
		return strings.TrimSuffix(s, text)
	}
	// As v1.239 left it: the libraries by id, no record.
	m.Conv.UpdateHarness(c.ID, m.Conv.Get(c.ID).Harness.ID, func(l *conversations.HarnessLink) {
		l.ScopeNote, l.ScopeTold = v1239Said("kb", "papers"), nil
	})
	if got := ask("u2", "And now?", two); !strings.Contains(got, "these libraries: My library, Papers.") || strings.Contains(got, scopeChangeRule) || strings.Contains(got, "changed") {
		t.Errorf("the same Scope: %q", got)
	}
	if got := ask("u3", "Then?", two); strings.Contains(got, "libraries") {
		t.Errorf("told again: %q", got)
	}
	m.Conv.UpdateHarness(c.ID, m.Conv.Get(c.ID).Harness.ID, func(l *conversations.HarnessLink) {
		l.ScopeNote, l.ScopeTold = v1239Said("kb", "papers"), nil
	})
	if got := ask("u4", "Only papers.", []any{"papers"}); !strings.Contains(got, "one library: Papers.") || !strings.Contains(got, scopeChangeRule) {
		t.Errorf("a changed Scope: %q", got)
	}
}

// TestANewPikoChatsFirstMessageHasItsScopeAfterTheTypedWords: the Scope a
// new chat's session is told of goes after what the person typed, behind
// the Studio's head, as every later message has it: the chat, piko's
// transcript and the session's name have only their words. A first
// message a chat made before sent with the Scope first is read as they
// typed it.
func TestANewPikoChatsFirstMessageHasItsScopeAfterTheTypedWords(t *testing.T) {
	env, _ := eightFolders(t, "")
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, env)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "library": []any{"papers"},
		"messages": []any{map[string]any{"role": "user", "content": "Find the reservoir survey."}}})
	if !strings.Contains(sse, "event: done") {
		t.Fatalf("first message: %s", sse)
	}
	f.mu.Lock()
	sent, paths := f.messages[0], slices.Clone(f.paths)
	f.mu.Unlock()
	typed, note, _ := strings.Cut(sent, relayInstructionsHead)
	if typed != "Find the reservoir survey." || !strings.Contains(note, "one library: Papers.") || strings.Contains(sent, scopeOpening) || strings.Contains(note, "changed") {
		t.Errorf("sent: %q", sent)
	}
	// Named after the person's words, not the Studio's.
	named := false
	for i := 0; i < 50 && !named; i++ {
		f.mu.Lock()
		named = slices.Contains(f.paths, "POST /v1/sessions/s1/rename")
		f.mu.Unlock()
		if !named {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !named {
		t.Errorf("not named after the typed words: %q", paths)
	}
	if l := m.Conv.Get(c.ID).PWCode; l.ScopeTold == nil || l.ScopeTold.Note != l.ScopeNote || !slices.Equal(l.ScopeTold.Library, []string{"papers"}) {
		t.Errorf("kept: %+v", l.ScopeTold)
	}
	// A first message as a chat made before sent it, read back.
	for _, old := range []string{
		scopeOpening + "The user has scoped this conversation to these libraries: kb, papers. search_kb and query_corpus search them.\n\nFind it.",
		scopeOpening + "The person has scoped this conversation to material labeled: finance. " + labelsHold + "\n\nThe user has scoped this conversation to these libraries: kb, papers.\n\nFind it.\n\nAnd the older one.",
		scopeOpening + "the person's default libraries.\n\nFind it." + relayInstructionsHead + "You are answering in ACTIVATE Studio.",
	} {
		want := "Find it."
		if strings.Contains(old, "older") {
			want = "Find it.\n\nAnd the older one."
		}
		if got := typedOf(m.cutMessage(old)); got != want {
			t.Errorf("typedOf(%q) = %q", old, got)
		}
	}
}
