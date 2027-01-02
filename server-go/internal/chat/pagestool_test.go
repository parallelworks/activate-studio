package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/pagesrest"
)

// readerStub is a reader of remaining pages that reads every library here,
// with each file's state, the off words, and what it was asked.
type readerStub struct {
	off   string
	state map[string]kb.PagesState
	asked []kb.PagesAsk
}

func (p *readerStub) Has(string) bool          { return true }
func (p *readerStub) Off(string) string        { return p.off }
func (p *readerStub) Stop(string, string) bool { return true }
func (p *readerStub) Ask(library, rel string, o kb.PagesAsk) error {
	p.asked, p.state[rel] = append(p.asked, o), kb.PagesState{Asked: true, SecondsPerPage: 1.2}
	return nil
}
func (p *readerStub) NotedIn(string, string) int { return 0 }

func (p *readerStub) State(library, rel string) kb.PagesState {
	if st, ok := p.state[rel]; ok {
		return st
	}
	return kb.PagesState{SecondsPerPage: 1.2}
}

// pagesBed is a chat module whose main library holds long.pdf, a scan of
// 180 pages of which 30 were read, with a reader stub and the right to
// have the library indexed as may says.
func pagesBed(t *testing.T) (*Module, *readerStub, *bool, func(string)) {
	m, _, _, _ := newTestModule(t, nil)
	roots := kb.RootsFrom(m.A.Cfg)
	stamp := "<!-- studio source 10 1700000000000000000 1700000000000000000 " + strings.Repeat("a", 64) + " -->"
	put := func(name string) {
		os.MkdirAll(filepath.Dir(filepath.Join(roots.KBRoot, name)), 0o755)
		os.WriteFile(filepath.Join(roots.KBRoot, name), []byte("%PDF-1.4\n"), 0o644)
		p := roots.ExtractPath(name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(stamp+" <!-- studio pages 180, not read: p31-180 -->\nSCANNED-TEXT\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("long.pdf")
	stub := &readerStub{state: map[string]kb.PagesState{}}
	may := true
	oldReader, oldMay := kb.PagesReader, kb.MayIndex
	t.Cleanup(func() { kb.PagesReader, kb.MayIndex = oldReader, oldMay })
	kb.PagesReader = stub
	kb.MayIndex = func(*http.Request, kb.Library) (bool, string) {
		return may, "Only an administrator can have this library indexed."
	}
	return m, stub, &may, put
}

// The card is held only where the file's button would be offered: it
// says the file, its pages and the time; otherwise the call answers at
// once with why, and a file already asked answers how far it is.
func TestTheCardOfTheRemainingPages(t *testing.T) {
	m, stub, may, _ := pagesBed(t)
	r := httptest.NewRequest("POST", "/", nil)
	prep := m.preparePages(r, `{"path":"x/../long.pdf"}`)
	if prep.Problem != "" || prep.Answer != "" {
		t.Fatalf("not held: %+v", prep)
	}
	args, _ := jsonobj.Parse(prep.Args)
	card := approvalPart(readPagesTool, args, "call-1", "2030-01-01T00:00:00Z")
	b, _ := json.Marshal(card)
	for _, want := range []string{`"header":"Read the remaining pages of long.pdf?"`, `"command":"long.pdf"`, `150 pages, about 3 minutes at this computer's pace.`, `a note is added here when it ends`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("card without %q: %s", want, b)
		}
	}
	*may = false
	if p := m.preparePages(r, `{"path":"long.pdf"}`); !strings.Contains(p.Problem, "Only an administrator") {
		t.Errorf("to one who may not: %+v", p)
	}
	*may = true
	stub.off = "This library does not read scanned pages."
	if p := m.preparePages(r, `{"path":"long.pdf"}`); !strings.Contains(p.Problem, stub.off) {
		t.Errorf("OCR off: %+v", p)
	}
	stub.off = ""
	if p := m.preparePages(r, `{"path":"gone.pdf"}`); !strings.Contains(p.Problem, "no such file") {
		t.Errorf("a file not there: %+v", p)
	}
	stub.state["long.pdf"] = kb.PagesState{Asked: true, Reading: true, Read: 8, Left: 142}
	if p := m.preparePages(r, `{"path":"long.pdf"}`); p.Problem != "" || !strings.Contains(p.Answer, "already asked. They are being read now: 8 read, 142 left") {
		t.Errorf("already asked: %+v", p)
	}
	if len(stub.asked) != 0 {
		t.Errorf("asked before an answer: %+v", stub.asked)
	}
}

// The card is judged again at the answer: one who lost the right, a file
// gone, or one read since, asks nothing; otherwise the file is asked as a
// press, from the chat and the person, first where it is attached there.
func TestTheCardIsJudgedAgainAtTheAnswer(t *testing.T) {
	m, stub, may, put := pagesBed(t)
	put("uploads/chat/att.pdf")
	r := httptest.NewRequest("POST", "/", nil)
	conv := m.Conv.CreateWith(nil, "", []conversations.Message{{ID: "u1", Role: "user", Content: sp("see this"), Timestamp: "2030-01-01T00:00:00.000Z",
		Attachments: json.RawMessage(`[{"id":"` + encodeAttachID("uploads/chat/att.pdf") + `","filename":"att.pdf"}]`)}}, nil).ID
	rec := &HeldCall{ConversationID: conv, Viewer: "person-1"}
	call := func(path string) (string, bool) {
		args, _ := jsonobj.Parse([]byte(`{"library":"kb","path":"` + path + `","pages":150}`))
		return m.runPages(r, rec, args)
	}
	*may = false
	if out, failed := call("long.pdf"); !failed || !strings.Contains(out, "Nothing was asked: Only an administrator") {
		t.Errorf("the right lost: %v %q", failed, out)
	}
	*may = true
	if out, failed := call("gone.pdf"); !failed || !strings.Contains(out, "no such file") {
		t.Errorf("the file gone: %v %q", failed, out)
	}
	roots := kb.RootsFrom(m.A.Cfg)
	whole := "<!-- studio source 10 1700000000000000000 1700000000000000000 " + strings.Repeat("a", 64) + " -->\nALL-TEXT\n"
	os.WriteFile(roots.ExtractPath("read.pdf"), []byte(whole), 0o644)
	os.WriteFile(filepath.Join(roots.KBRoot, "read.pdf"), []byte("%PDF-1.4\n"), 0o644)
	if out, failed := call("read.pdf"); !failed || !strings.Contains(out, "No page of read.pdf is left") {
		t.Errorf("read since: %v %q", failed, out)
	}
	if len(stub.asked) != 0 {
		t.Fatalf("asked: %+v", stub.asked)
	}
	if out, failed := call("long.pdf"); failed || !strings.Contains(out, "Asked: the remaining 150 pages of long.pdf are read in the background, about 3 minutes") {
		t.Errorf("asked: %v %q", failed, out)
	}
	if out, _ := call("uploads/chat/att.pdf"); !strings.Contains(out, "Asked:") {
		t.Errorf("the attached file: %q", out)
	}
	if len(stub.asked) != 2 || stub.asked[0] != (kb.PagesAsk{Failed: true, Chat: conv, By: "person-1"}) || !stub.asked[1].AttachedHere {
		t.Errorf("asks %+v", stub.asked)
	}
}

// While its pages are read, a file's line says how far, in place of how
// to read them; an attached long scan has the same line as read_kb_file.
func TestTheLineWhileThePagesAreRead(t *testing.T) {
	m, stub, _, put := pagesBed(t)
	put("uploads/chat/att.pdf")
	r := httptest.NewRequest("POST", "/", nil)
	got := m.attachmentContext(r, []string{encodeAttachID("uploads/chat/att.pdf")})
	if !strings.Contains(got, "[Pages 31 to 180 of 180 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library. To read them, open the file's Indexed text and press Read the remaining pages. Say so when the answer may be on those pages.]") {
		t.Errorf("attached:\n%s", got)
	}
	stub.state["uploads/chat/att.pdf"] = kb.PagesState{Asked: true, Reading: true, Read: 8, Left: 142}
	got = m.attachmentContext(r, []string{encodeAttachID("uploads/chat/att.pdf")})
	if !strings.Contains(got, "a library. They are being read now: 8 read, 142 left; the text grows as they are read. Say so") || strings.Contains(got, "To read them") {
		t.Errorf("attached, being read:\n%s", got)
	}
	// Before its first batch has said how far, and while it waits.
	for st, want := range map[kb.PagesState]string{
		{Asked: true, Reading: true}: "They are being read now; the text grows as they are read.",
		{Asked: true}:                "They are asked and wait to be read.",
	} {
		if got := beingRead(st); got != want {
			t.Errorf("%+v: %q", st, got)
		}
	}
	o, handled := m.executeInGo(r, "read_kb_file", callJSON(map[string]any{"path": "long.pdf"}), ToolCtx{})
	if !handled || o == nil || strings.Contains(o.Result, "being read") || !strings.Contains(o.Result, "To read them") {
		t.Errorf("another file says nothing of the one being read: %+v", o)
	}
}

// The note at the end is written once in the chat the file was asked
// from, in words that say what to do next; a chat deleted since gets
// none, and nothing is logged of it. One held back while a reply streams
// is done with only once it is in the store.
func TestTheNoteAtTheEnd(t *testing.T) {
	m, _, _, _ := pagesBed(t)
	conv := m.Conv.Create(nil, "").ID
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	note := kb.PagesNote{Chat: conv, By: "person-1", Library: "kb", Path: "reports/x.pdf", Why: pagesrest.EndedWhole, Read: 150, At: at}
	dones := 0
	m.pagesNoted(note, func() { dones++ })
	m.pagesNoted(note, func() { dones++ })
	c := m.Conv.Get(conv)
	if dones != 2 || len(c.Messages) != 1 || c.Messages[0].Text() != "The remaining pages of reports/x.pdf are read. Ask again to have them used." {
		t.Fatalf("%d done, notes %+v", dones, c.Messages)
	}
	for why, want := range map[string]string{
		pagesrest.EndedFailedPages: "The remaining pages of reports/x.pdf are read, but for 3 pages that could not be read. Ask again to have them used.",
		pagesrest.EndedStopped:     "The reading of the remaining pages of reports/x.pdf was stopped; 150 pages were read.",
		pagesrest.EndedChanged:     "The remaining pages of reports/x.pdf: the file changed since it was read; the next build reads it again. 150 pages were read and kept.",
	} {
		if got := pagesNote(kb.PagesNote{Path: "reports/x.pdf", Why: why, Failed: 3, Read: 150}); got != want {
			t.Errorf("%s: %q", why, got)
		}
	}
	// A reply streaming there holds the note back, and done with it, so
	// the page's number moves only once the note is in the store.
	release := m.notes.begin(conv)
	note.At, note.Why = at.Add(time.Minute), pagesrest.EndedStopped
	there := false
	m.pagesNoted(note, func() { dones++; there = len(m.Conv.Get(conv).Messages) == 2 })
	if dones != 2 || len(m.Conv.Get(conv).Messages) != 1 {
		t.Fatalf("held: %d done", dones)
	}
	release()
	if dones != 3 || !there {
		t.Fatalf("released: %d done, the note there first: %v", dones, there)
	}
	m.Conv.Delete(map[string]bool{conv: true}, func(*conversations.Conversation) bool { return true })
	note.At = at.Add(time.Hour)
	m.pagesNoted(note, func() { dones++ })
	if dones != 4 || m.Conv.Get(conv) != nil {
		t.Errorf("a deleted chat: %d done", dones)
	}
}

// The chat's library, as read_kb_file takes it: a call without library in
// a chat with an added library ticked names its file, not the main
// library's of the same name, and says which on the card, in the answer
// and in the note; several ticked and none named is read_kb_file's answer;
// a file without the chat's labels is not asked, at the call or the yes.
func TestTheCardIsOfTheChatsLibrary(t *testing.T) {
	m, stub, _, _ := pagesBed(t)
	dir := t.TempDir()
	src, cache := filepath.Join(dir, "notes"), filepath.Join(dir, "cache")
	os.MkdirAll(filepath.Join(src, "reports"), 0o755)
	os.WriteFile(filepath.Join(src, "reports", "x.pdf"), []byte("%PDF-1.4\n"), 0o644)
	entry := filepath.Join(cache, kb.ExtractRel("reports/x.pdf"))
	os.MkdirAll(filepath.Dir(entry), 0o755)
	os.WriteFile(entry, []byte("<!-- studio source 10 1700000000000000000 1700000000000000000 "+strings.Repeat("a", 64)+" --> <!-- studio pages 60, not read: p31-60 -->\nFIELD\n"), 0o644)
	roots := kb.RootsFrom(m.A.Cfg)
	os.MkdirAll(filepath.Join(roots.KBRoot, "reports"), 0o755)
	os.WriteFile(filepath.Join(roots.KBRoot, "reports", "x.pdf"), []byte("%PDF-1.4\n"), 0o644)
	os.MkdirAll(filepath.Dir(roots.ExtractPath("reports/x.pdf")), 0o755)
	os.WriteFile(roots.ExtractPath("reports/x.pdf"), []byte("<!-- studio source 10 1700000000000000000 1700000000000000000 "+strings.Repeat("a", 64)+" --> <!-- studio pages 180, not read: p31-180 -->\nMAIN\n"), 0o644)
	defs, _ := json.Marshal([]map[string]any{{"id": "field", "label": "Field notes", "indexRoot": filepath.Join(dir, "ix"), "sourceRoot": src, "build": map[string]any{"state": "ready", "cacheRoot": cache}}})
	os.WriteFile(filepath.Join(m.A.Cfg.IndexBase, "libraries.json"), defs, 0o644)

	r := withChatCtx(httptest.NewRequest("POST", "/", nil), ToolCtx{Library: []string{"field"}})
	prep := m.preparePages(r, `{"path":"reports/x.pdf"}`)
	args, _ := jsonobj.Parse(prep.Args)
	b, _ := json.Marshal(approvalPart(readPagesTool, args, "call-1", "2030-01-01T00:00:00Z"))
	if !strings.Contains(string(b), `"header":"Read the remaining pages of reports/x.pdf in Field notes?"`) || !strings.Contains(string(b), "30 pages") {
		t.Fatalf("the card of the chat's library: %+v %s", prep, b)
	}
	if out, failed := m.runPages(r, &HeldCall{ConversationID: "c", Viewer: "p"}, args); failed || !strings.Contains(out, "of reports/x.pdf in Field notes are read") {
		t.Errorf("the answer: %q", out)
	}
	if got := pagesNoteIn(m, "field", "reports/x.pdf"); got != "The remaining pages of reports/x.pdf in Field notes are read. Ask again to have them used." {
		t.Errorf("the note: %q", got)
	}
	several := withChatCtx(httptest.NewRequest("POST", "/", nil), ToolCtx{Library: []string{"field", "other"}})
	if p := m.preparePages(several, `{"path":"reports/x.pdf"}`); !strings.HasPrefix(p.Problem, "Tool error: name one library") {
		t.Errorf("several ticked: %+v", p)
	}
	// Labels: a chat held to a label no file has.
	held := withChatCtx(httptest.NewRequest("POST", "/", nil), ToolCtx{LabelScope: []string{"nothing-has-it"}})
	if p := m.preparePages(held, `{"path":"long.pdf"}`); !strings.Contains(p.Problem, "long.pdf is not asked: ") {
		t.Errorf("outside the labels: %+v", p)
	}
	if p := m.preparePages(held, `{"path":"gone.pdf"}`); !strings.Contains(p.Problem, "gone.pdf is not asked: ") {
		t.Errorf("a file not there, outside the labels, is said the same: %+v", p)
	}
	args, _ = jsonobj.Parse([]byte(`{"library":"kb","path":"long.pdf"}`))
	if out, failed := m.runPages(held, &HeldCall{ConversationID: "c", Viewer: "p"}, args); !failed || !strings.Contains(out, "is not asked: ") {
		t.Errorf("outside the labels at the yes: %q", out)
	}
	if len(stub.asked) != 1 {
		t.Errorf("asks %+v", stub.asked)
	}
}

// pagesNoteIn is the note written for an ask of rel in library that read
// to the end, in a new chat.
func pagesNoteIn(m *Module, library, rel string) string {
	conv := m.Conv.Create(nil, "").ID
	m.pagesNoted(kb.PagesNote{Chat: conv, Library: library, Path: rel, Why: pagesrest.EndedWhole, At: time.Now()}, func() {})
	if c := m.Conv.Get(conv); c != nil && len(c.Messages) == 1 {
		return c.Messages[0].Text()
	}
	return ""
}
