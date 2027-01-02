package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// changeBed is labeledTree with the main library's own operations on it,
// and files of the chat's, kept, left out and in folders.
type changeBed struct {
	t    *testing.T
	m    *Module
	conv string
}

func newChangeBed(t *testing.T) *changeBed {
	m := labeledTree(t)
	root := m.A.Cfg.KBRoot
	for _, f := range []string{"out/a.md", "out/b.md", "out/c.md", "old/one.md", "old/in/two.md", "signed/src.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte("# secret of "+f+"\n"), 0o644)
	}
	was := kbpkg.Default
	t.Cleanup(func() { kbpkg.Default = was })
	if kbpkg.Default == nil {
		t.Fatal("no kb module")
	}
	kbpkg.Default.Tags = m.Corpus.Search.Tags
	return &changeBed{t: t, m: m}
}

func (b *changeBed) begin(said string) {
	b.conv = b.m.Conv.Create(nil, "").ID
	b.m.Conv.RecordUserTurn(b.conv, "u1", said, nil, "")
}

func (b *changeBed) run(tool, args string) *Outcome {
	b.t.Helper()
	o, ok := b.m.executeInGo(httptest.NewRequest("POST", "/", nil), tool, args, ToolCtx{ConversationID: sp(b.conv), LabelScope: []string{"review"}})
	if !ok {
		b.t.Fatal("no tool", tool)
	}
	return o
}

func (b *changeBed) has(rel string) bool {
	_, err := os.Stat(filepath.Join(b.m.A.Cfg.KBRoot, rel))
	return err == nil
}

func (b *changeBed) reads(rel string) bool {
	return !strings.Contains(b.run("read_kb_file", `{"path":"`+rel+`"}`).Result, "was not read: this chat's Scope")
}

// A tool that changes a file, and show_in_viewer, answer for one the labels
// leave out with the same words as for one that is not there, and change
// nothing.
func TestToolsThatChangeFilesKeepToTheLabels(t *testing.T) {
	b := newChangeBed(t)
	b.begin("Tidy up.")
	before, _ := os.ReadFile(filepath.Join(b.m.A.Cfg.KBRoot, "out/a.md"))
	for _, c := range [][2]string{
		{"edit_kb_file", `{"path":"FILE","edits":[{"find":"secret","replace":"x"}]}`},
		{"edit_kb_file", `{"path":"FILE","edits":[{"find":"nowhere","replace":"x"}]}`},
		{"edit_kb_file", `{"path":"FILE","append":"more"}`},
		{"show_in_viewer", `{"kind":"file","target":"FILE"}`},
		{"show_in_viewer", `{"kind":"file","target":"FILE","library":"kb"}`},
		{"move_kb_files", `{"paths":["FILE"],"dest":"signed"}`},
		{"copy_kb_files", `{"paths":["FILE"],"dest":"signed"}`},
		{"rename_kb_file", `{"path":"FILE","name":"z.md"}`},
		{"apply_labels", `{"paths":"FILE","add":"review"}`},
		{"apply_labels", `{"paths":"FILE","add":"draft"}`},
		{"apply_labels", `{"paths":"FILE","remove":"draft"}`},
		{"write_kb_file", `{"path":"made.docx","source":"FILE"}`},
	} {
		there := b.run(c[0], strings.ReplaceAll(c[1], "FILE", "out/a.md"))
		gone := b.run(c[0], strings.ReplaceAll(c[1], "FILE", "out/zz.md"))
		if !there.Failed || !gone.Failed || strings.ReplaceAll(there.Result, "a.md", "zz.md") != gone.Result || there.Summary != gone.Summary ||
			!strings.Contains(there.Result, "this chat's Scope is limited to files with the label review, and this is not one of them. The person can name") {
			t.Errorf("%v:\n there %q %q\n gone  %q %q", c, there.Summary, there.Result, gone.Summary, gone.Result)
		}
	}
	for _, args := range []string{`{"path":"out/a.md","content":"more","append":true}`, `{"path":"out/a.md","content":"mine","overwrite":true}`} {
		if o := b.run("write_kb_file", args); !o.Failed || !strings.Contains(o.Result, "out/a.md was not changed: this chat's Scope") {
			t.Errorf("%s: %+v", args, o)
		}
	}
	after, _ := os.ReadFile(filepath.Join(b.m.A.Cfg.KBRoot, "out/a.md"))
	if string(before) != string(after) || b.has("signed/a.md") || b.has("made.docx") || b.reads("out/a.md") {
		t.Error("something was changed")
	}
	// A labeled file, and one the person names, are worked on.
	if o := b.run("edit_kb_file", `{"path":"signed/src.md","append":"more"}`); o.Failed {
		t.Errorf("%+v", o)
	}
	b.m.Conv.RecordUserTurn(b.conv, "u2", "I mean out/a.md", nil, "")
	for _, c := range [][2]string{
		{"edit_kb_file", `{"path":"out/a.md","append":"more"}`},
		{"show_in_viewer", `{"kind":"file","target":"out/a.md"}`},
		{"apply_labels", `{"paths":"out/a.md","add":"review"}`},
		{"apply_labels", `{"paths":"out/a.md","remove":"review"}`},
		{"move_kb_files", `{"paths":["out/a.md"],"dest":"signed"}`},
	} {
		if o := b.run(c[0], c[1]); o.Failed || o.ask != nil {
			t.Errorf("%v: %+v", c, o)
		}
	}
}

// The rest of a mixed call is done, and the answer says which were not.
func TestTheRestOfAMixedCallIsDone(t *testing.T) {
	b := newChangeBed(t)
	b.begin("Go on.")
	b.run("write_kb_file", `{"path":"new/x.md","content":"mine"}`)
	o := b.run("copy_kb_files", `{"paths":["signed/src.md","out/a.md","new/x.md"],"dest":"copies"}`)
	if o.Failed || !b.has("copies/src.md") || !b.has("copies/x.md") || b.has("copies/a.md") || strings.Count(o.Result, "was not copied") != 1 || !strings.Contains(o.Summary, "1 outside this chat's labels") {
		t.Errorf("%+v", o)
	}
	o = b.run("apply_labels", `{"paths":"new/x.md, out/a.md","add":"draft"}`)
	if o.Failed || !strings.Contains(o.Result, "new/x.md: [draft]") || !strings.Contains(o.Result, "out/a.md was not changed") || o.ask != nil {
		t.Errorf("%+v", o)
	}
	// A folder that holds only the chat's own files is its own.
	if o = b.run("apply_labels", `{"paths":"new","add":"review"}`); o.Failed || o.ask != nil {
		t.Errorf("%+v", o)
	}
	text, some, left := b.m.deleteLimited(httptest.NewRequest("POST", "/", nil), `{"paths":["new/x.md","out/a.md","out/zz.md"]}`, ToolCtx{ConversationID: sp(b.conv), LabelScope: []string{"review"}})
	if !some || text != `{"paths":["new/x.md"]}` || len(left) != 2 || strings.ReplaceAll(left[0], "a.md", "zz.md") != left[1] {
		t.Errorf("%s %v %q", text, some, left)
	}
}

// A folder the person named is moved, but not to where a label of the
// chat's would have its other files read.
func TestAFolderIsNotBroughtIntoTheLabels(t *testing.T) {
	b := newChangeBed(t)
	b.begin("Move the folder old, please.")
	for _, c := range [][2]string{
		{"move_kb_files", `{"paths":["old"],"dest":"signed"}`},
		{"copy_kb_files", `{"paths":["old"],"dest":"signed/deeper"}`},
		{"apply_labels", `{"paths":"old","add":"review"}`},
	} {
		o := b.run(c[0], c[1])
		if !o.Failed || o.ask == nil || len(o.ask.items) != 1 || o.ask.items[0].unread != 2 || !strings.Contains(o.Result, "this folder holds files that are not") {
			t.Errorf("%v: %+v", c, o)
		}
	}
	if !b.has("old/one.md") || b.has("signed/old") || b.has("signed/deeper") {
		t.Error("moved")
	}
	if o := b.run("move_kb_files", `{"paths":["old"],"dest":"elsewhere"}`); o.Failed || !b.has("elsewhere/old/one.md") || b.reads("elsewhere/old/one.md") {
		t.Errorf("%+v", o)
	}
	if o := b.run("apply_labels", `{"paths":"elsewhere/old","add":"draft"}`); o.Failed {
		t.Errorf("%+v", o)
	}
}

// In piko there is no card of the Studio's: the same call is refused, with
// what the person can do, and a file named in a steer is then taken.
func TestAPikoChatsChangesKeepToTheLabels(t *testing.T) {
	b := newChangeBed(t)
	b.conv = b.m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Session: "s1", LabelScope: []string{"review"}}).ID
	call := func(tool, args string) *Outcome {
		r := httptest.NewRequest("POST", "/", nil)
		ctx, _ := b.m.chatToolCtx(r, b.conv)
		o, _ := b.m.executeInGo(r, tool, args, ctx)
		return o
	}
	o := call("apply_labels", `{"paths":"out/a.md, signed/src.md","add":"review"}`)
	if o.Failed || !strings.Contains(o.Result, "signed/src.md: [review]") || !strings.Contains(o.Result, "out/a.md was not changed: this chat's Scope is limited to files with the label review, and this is not one of them. The person can name it in a message, or set the label in the Library") {
		t.Errorf("%+v", o)
	}
	if b.reads("out/a.md") {
		t.Error("read")
	}
	b.m.Conv.AddPikoSteer(b.conv, conversations.PikoSteer{Session: "s1", Note: "n", Text: "take out/a.md too"})
	if o := call("apply_labels", `{"paths":"out/a.md","add":"review"}`); o.Failed {
		t.Errorf("%+v", o)
	}
}

// search_kb with hits says once that others are left out.
func TestHitsSayWhatTheLabelsLeaveOut(t *testing.T) {
	m := labeledLibraries(t)
	const says = "Any others are left out: this chat's Scope is limited to files with the label review."
	for _, c := range []struct {
		labels []string
		q      string
		n      int
	}{{[]string{"review"}, "reservoir", 1}, {nil, "reservoir", 0}, {[]string{"review"}, "nothingatall", 0}} {
		if o := labeledSearch(t, m, []string{"all"}, c.labels, map[string]any{"query": c.q}); strings.Count(o.Result, says) != c.n {
			t.Errorf("%v %s: %q", c.labels, c.q, o.Result)
		}
	}
}

// holdingTools are the Studio's own tools, for a person who may allow.
type holdingTools struct{ scopeTools }

func (h holdingTools) Begin(r *http.Request, in map[string]any) (*Begin, error) {
	b, err := h.scopeTools.Begin(r, in)
	b.Viewer, b.KBChanges = h.m.viewerOf(r), Changes{OK: true}
	return b, err
}

func (h holdingTools) Names(r *http.Request, tools []string, has bool, names []string) (*Names, error) {
	return goTools{h.m}.Names(r, tools, has, names)
}

func (h holdingTools) Prepare(r *http.Request, name, args, key string) (*Prepared, error) {
	return goTools{h.m}.Prepare(r, name, args, key)
}

func (h holdingTools) Hold(r *http.Request, in map[string]any) (json.RawMessage, error) {
	return goTools{h.m}.Hold(r, in)
}

func (h holdingTools) Answer(r *http.Request, in map[string]any, key *string) (*Answered, error) {
	return goTools{h.m}.Answer(r, in, key)
}

// The Studio's own assistant does what it may of a call, and asks the
// person for the files that would come into the labels: a yes does those, a
// no does not, and the model is told of both parts.
func TestTheStudioAsksBeforeFilesComeIntoTheLabels(t *testing.T) {
	env, _ := eightFolders(t, "")
	env["GUFI_BIN"] = t.TempDir()
	was := kbpkg.Default
	t.Cleanup(func() { kbpkg.Default = was })
	m, srv, gw, _ := newTestModule(t, env)
	root := m.A.Cfg.KBRoot
	kbpkg.Register(http.NewServeMux(), m.A)
	var seen [][]string
	m.Tools = holdingTools{scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}}
	m.Corpus.Search.Tags = kbpkg.Default.Tags
	for _, f := range []string{"out/a.md", "old/one.md", "old/two.md", "gone/x.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte("text"), 0o644)
	}
	labels := func(rel string) string {
		l, _ := kbpkg.Default.Tags.Overlay.Get(rel)
		return strings.Join(append(l, kbpkg.ReadTags(filepath.Join(root, rel))...), ",")
	}
	turn := func(conv string, body map[string]any, replies ...reply) string {
		t.Helper()
		gw.load(replies)
		body["conversationId"], body["labelScope"] = conv, []any{"review"}
		return post(t, srv.URL, body)
	}
	for n, allowed := range []bool{false, true} {
		conv := "c-" + itoaInt(n)
		out := turn(conv, map[string]any{"userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "Label them."}}},
			call("write_kb_file", `{"path":"mine/`+conv+`.md","content":"mine"}`),
			call("apply_labels", `{"paths":"mine/`+conv+`.md, out/a.md, old, out/zz.md","add":"review"}`))
		for _, want := range []string{`"header":"Add the label review to 2 items?"`, `"command":"out/a.md\nold/ (a folder, 2 files)"`, "This chat is limited to files with the label review. These files would then be read in it. The rest of the call is done already."} {
			if !strings.Contains(out, want) {
				t.Errorf("no %s in %s", want, out)
			}
		}
		if labels("mine/"+conv+".md") != "review" || labels("out/a.md") != "" || labels("old") != "" {
			t.Errorf("before the answer: %q %q %q", labels("mine/"+conv+".md"), labels("out/a.md"), labels("old"))
		}
		held := m.held.in(conv)
		if len(held) != 1 {
			t.Fatalf("held %d: %s", len(held), out)
		}
		out = turn(conv, map[string]any{"resume": map[string]any{"messageId": held[0].MessageID, "toolCallId": held[0].ToolCallID, "allowed": allowed}, "messages": []any{map[string]any{"role": "user", "content": "Label them."}}}, text("Done."))
		asked := modelAsked(t, gw)
		asked = asked[strings.LastIndex(asked, `"role":"tool"`):]
		want := map[bool]string{false: "The user declined this call", true: "The user allowed it. Labels updated"}[allowed]
		if !strings.Contains(asked, want) || !strings.Contains(asked, "mine/"+conv+".md: [review]") || !strings.Contains(asked, "out/zz.md was not changed: this chat's Scope") || strings.Contains(asked, "out/a.md was not") {
			t.Errorf("allowed %v: the model is told %s", allowed, asked)
		}
		if got := labels("out/a.md") + labels("old"); got != map[bool]string{false: "", true: "reviewreview"}[allowed] {
			t.Errorf("allowed %v: labels %q: %s", allowed, got, out)
		}
	}
	// A delete lists only what the chat may read, and a move of a folder
	// the person named is asked about.
	out := turn("c-3", map[string]any{"userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "Move gone into old."}}},
		call("move_kb_files", `{"paths":["gone"],"dest":"old"}`))
	if !strings.Contains(out, `"header":"Move gone into old?"`) || !strings.Contains(out, `gone/ (a folder, 1 file)`) || strings.Contains(out, "is done already") {
		t.Error(out)
	}
	held := m.held.in("c-3")[0]
	turn("c-3", map[string]any{"resume": map[string]any{"messageId": held.MessageID, "toolCallId": held.ToolCallID, "allowed": true}, "messages": []any{map[string]any{"role": "user", "content": "Move gone into old."}}}, text("Done."))
	if _, err := os.Stat(filepath.Join(root, "old/gone/x.md")); err != nil {
		t.Error(err, modelAsked(t, gw))
	}
	os.WriteFile(filepath.Join(root, "out/b.md"), []byte("text"), 0o644)
	out = turn("c-4", map[string]any{"userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "Clean up."}}},
		call("delete_kb_files", `{"paths":["old/one.md","out/b.md"]}`))
	if !strings.Contains(out, `"header":"Delete old/one.md?"`) || !strings.Contains(m.held.in("c-4")[0].Before, "out/b.md was not deleted: this chat's Scope") {
		t.Error(out)
	}
}

// In a person's own library too, whether or not the call names it: a file
// left out is not changed, and one the person named is.
func TestChangesInMyLibraryKeepToTheLabels(t *testing.T) {
	b := newWhereBed(t)
	r := b.req(true)
	conv := b.m.Conv.Create(nil, "ada").ID
	b.m.Conv.RecordUserTurn(conv, "u1", "Add a line to notes/todo.md", nil, "")
	run := func(tool, args string) *Outcome {
		o, _ := b.m.executeInGo(r, tool, args, ToolCtx{ConversationID: sp(conv), UserID: sp("1"), LabelScope: []string{"review"}})
		return o
	}
	for _, c := range [][2]string{
		{"edit_kb_file", `{"path":"My library/notes/idea.md","append":"more"}`},
		{"edit_kb_file", `{"path":"notes/idea.md","append":"more"}`},
		{"edit_kb_file", `{"path":"notes/zz.md","append":"more"}`},
		{"move_kb_files", `{"paths":["notes/zz.md","notes/idea.md"],"dest":"My library/moved"}`},
		{"copy_kb_files", `{"paths":["My library/notes/idea.md"],"dest":"My library/moved"}`},
	} {
		if o := run(c[0], c[1]); !o.Failed || !strings.Contains(o.Result, "this chat's Scope is limited to files with the label review") || strings.Contains(o.Result, "neither") {
			t.Errorf("%v: %+v", c, o)
		}
	}
	o := run("move_kb_files", `{"paths":["notes/zz.md","notes/todo.md"],"dest":"My library/moved"}`)
	if o.Failed || b.space.files["space-ada:moved/todo.md"] == "" || b.space.files["space-ada:notes/idea.md"] != "# Idea\n" || !strings.Contains(o.Result, "notes/zz.md was not moved") {
		t.Errorf("%+v %v", o, b.space.files)
	}
}

// A folder the person named that the look does not find, or cannot look
// through, is not taken for a file, and hidden files in it count.
func TestAFolderThatCannotBeLookedAtIsAskedAbout(t *testing.T) {
	b := newChangeBed(t)
	root := b.m.A.Cfg.KBRoot
	for _, f := range []string{"top/old/one.md", "top/.drafts/one.md", "top/new/.in/two.md", "top/new/build/x.md", "top/shut/in/three.md", "top/mine/.DS_Store"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte("secret text"), 0o644)
	}
	if err := os.Symlink(filepath.Join(root, "signed"), filepath.Join(root, "way")); err != nil {
		t.Fatal(err)
	}
	b.begin("Work on the folders top/old, top/.drafts, top/new, top/shut, top/mine and top/none, please.")
	if o := b.run("write_kb_file", `{"path":"top/mine/a.md","content":"mine"}`); o.Failed {
		t.Fatalf("%+v", o)
	}
	asked := func(tool, args string, unread int, more bool) {
		t.Helper()
		o := b.run(tool, args)
		if !o.Failed || o.ask == nil || len(o.ask.items) != 1 || o.ask.items[0].unread != unread || o.ask.items[0].more != more {
			t.Errorf("%s %s: %+v %+v", tool, args, o, o.ask)
		}
	}
	each := func() {
		t.Helper()
		for _, c := range []struct {
			rel    string
			unread int
			more   bool
		}{{"top/old", 1, false}, {"top/.drafts", 1, false}, {"top/new", 2, false}, {"top/shut", 0, true}} {
			asked("apply_labels", `{"paths":"`+c.rel+`","add":"review"}`, c.unread, c.more)
			asked("copy_kb_files", `{"paths":["`+c.rel+`"],"dest":"signed"}`, c.unread, c.more)
		}
	}
	os.Chmod(filepath.Join(root, "top/shut"), 0o300)
	each()
	os.Chmod(filepath.Join(root, "top"), 0o300)
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "top"), 0o755); os.Chmod(filepath.Join(root, "top/shut"), 0o755) })
	each()
	// To where the label holds under another name.
	asked("copy_kb_files", `{"paths":["top/old"],"dest":"way/deeper"}`, 1, false)
	asked("copy_kb_files", `{"paths":["top/old"],"dest":"Signed"}`, 1, false)
	for _, f := range []string{"signed/old", "signed/new", "signed/.drafts", "signed/shut", "signed/deeper", "Signed"} {
		if b.has(f) {
			t.Errorf("%s was copied", f)
		}
	}
	// One that is not there is the tool's to answer, and the chat's own
	// files, with what a Mac leaves beside them, need no card.
	if o := b.run("copy_kb_files", `{"paths":["top/none"],"dest":"signed"}`); !o.Failed || o.ask != nil {
		t.Errorf("%+v", o)
	}
	if o := b.run("copy_kb_files", `{"paths":["top/mine"],"dest":"signed"}`); o.Failed || o.ask != nil || !b.has("signed/mine/a.md") {
		t.Errorf("%+v", o)
	}
}

// walkingSpace is a space on another computer whose listings fail and whose
// files are found in one answer.
type walkingSpace struct {
	*spaceFake
	shut  bool
	files []string
	whole bool
}

func (s *walkingSpace) List(r *http.Request, lib kbpkg.Library, rel string) ([]kbpkg.Entry, error) {
	if s.shut {
		return nil, apierr.New(502, "no answer")
	}
	return s.spaceFake.List(r, lib, rel)
}

func (s *walkingSpace) FilesUnder(*http.Request, kbpkg.Library, string, int) ([]string, bool, error) {
	return s.files, s.whole, nil
}

// The same in a person's own library on another computer, and the card's
// yes there does what was asked.
func TestAFolderInMyLibraryIsAskedAbout(t *testing.T) {
	b := newWhereBed(t)
	space := &walkingSpace{spaceFake: b.space, whole: true, files: []string{"notes/idea.md", "notes/todo.md"}}
	kbpkg.SpaceFiles = space
	r := b.req(true)
	conv := b.m.Conv.Create(nil, "ada").ID
	b.m.Conv.RecordUserTurn(conv, "u1", "Move the folder notes of My library, and notes/none", nil, "")
	ctx := ToolCtx{ConversationID: sp(conv), UserID: sp("1"), LabelScope: []string{"review"}}
	run := func(args string) *Outcome {
		o, _ := b.m.executeInGo(r, "move_kb_files", args, ctx)
		return o
	}
	const move = `{"paths":["notes"],"library":"space-ada","dest":"moved"}`
	if _, err := b.m.Corpus.Search.Tags.Library.Set(b.space.libs[1], "moved", []string{"review"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		shut, whole bool
		unread      int
		more        bool
	}{{false, true, 2, false}, {false, false, 2, true}, {true, true, 0, true}} {
		space.shut, space.whole = c.shut, c.whole
		o := run(move)
		if !o.Failed || o.ask == nil || o.ask.items[0].unread != c.unread || o.ask.items[0].more != c.more || o.ask.library != "My library" {
			t.Errorf("%+v: %+v %+v", c, o, o.ask)
		}
	}
	space.shut = false
	if o := run(`{"paths":["notes/none"],"library":"space-ada","dest":"moved"}`); o.ask != nil {
		t.Errorf("%+v", o)
	}
	o := run(move)
	if o.ask == nil {
		t.Fatalf("%+v", o)
	}
	b.space.handed = nil
	if said, _, failed := b.m.answerLabels(r, heldAsk(conv, "move_kb_files", o)); failed || !contains(b.space.handed, "moved") {
		t.Errorf("after the yes: %s %v", said, b.space.handed)
	}
}

// heldAsk is the call as it is held for the card.
func heldAsk(conv, tool string, o *Outcome) *HeldCall {
	args, _ := json.Marshal(o.ask.args)
	return &HeldCall{ConversationID: conv, Tool: tool, Args: string(args), Labels: &labelHold{Scope: []string{"review"}}}
}

// In an added library of a folder on this computer a folder copied or moved
// under a label is asked about, hidden files counted, and a yes does it.
func TestAFolderInAnAddedLibraryIsAskedAbout(t *testing.T) {
	b := newWhereBed(t)
	src := t.TempDir()
	for _, f := range []string{"up/old/one.md", "up/old/.in/two.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(src, f)), 0o755)
		os.WriteFile(filepath.Join(src, f), []byte("text"), 0o644)
	}
	lib := kbpkg.Library{ID: "field", Label: "Field notes", Local: true, Writable: true, SourceRoot: src, IndexRoot: filepath.Join(t.TempDir(), "field")}
	b.space.libs = append(b.space.libs, lib)
	kbpkg.SetLocalHooks(&kbpkg.LocalHooks{Allowed: func() bool { return true }})
	t.Cleanup(func() { kbpkg.SetLocalHooks(nil) })
	if _, err := b.m.Corpus.Search.Tags.Library.Set(lib, "signed", []string{"review"}); err != nil {
		t.Fatal(err)
	}
	r := b.req(true)
	conv := b.m.Conv.Create(nil, "ada").ID
	b.m.Conv.RecordUserTurn(conv, "u1", "Work on the folder up/old of Field notes", nil, "")
	ctx := ToolCtx{ConversationID: sp(conv), UserID: sp("1"), LabelScope: []string{"review"}}
	os.Chmod(filepath.Join(src, "up"), 0o300)
	t.Cleanup(func() { os.Chmod(filepath.Join(src, "up"), 0o755) })
	for _, c := range [][2]string{{"copy_kb_files", "signed/copied"}, {"move_kb_files", "signed"}} {
		if c[0] == "move_kb_files" {
			os.Chmod(filepath.Join(src, "up"), 0o755)
		}
		at := filepath.Join(src, c[1], "old/.in/two.md")
		o, _ := b.m.executeInGo(r, c[0], `{"paths":["up/old"],"library":"field","dest":"`+c[1]+`"}`, ctx)
		if _, err := os.Stat(at); err == nil || !o.Failed || o.ask == nil || o.ask.items[0].unread != 2 || o.ask.items[0].more {
			t.Fatalf("%v: %+v %+v", c, o, o.ask)
		}
		said, _, failed := b.m.answerLabels(r, heldAsk(conv, c[0], o))
		if _, err := os.Stat(at); err != nil || failed {
			t.Errorf("%v after the yes: %s %v", c, said, err)
		}
	}
}
