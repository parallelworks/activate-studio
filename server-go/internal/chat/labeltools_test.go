package chat

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// labeledTree is labeledLibraries with folders in desktop and the main
// library: "plans" and "deep/in" each with a file labeled "review" and one
// not, "signed", labeled whole, and "other", with no label.
func labeledTree(t *testing.T) *Module {
	t.Helper()
	m := labeledLibraries(t)
	libs, _, err := m.Corpus.Reg.Scope(t.Context(), []string{"all"}, viewerOfCtx(ToolCtx{}), "kb")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range libs {
		if l.ID != "desktop" && l.ID != libraries.PrimaryID {
			continue
		}
		for _, f := range []string{"plans/yes.txt", "plans/no.txt", "deep/in/yes.txt", "deep/in/no.txt", "signed/sub/any.txt", "other/no.txt", "other/site survey.txt", "named/o'neil's [draft] (v2).txt", "named/a]b.txt"} {
			p := filepath.Join(l.SourceRoot, f)
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte("text of "+f), 0o644)
		}
		// Indexed with the text of the files in plans, and learned again.
		bin := m.Corpus.Search.GufiBin
		os.RemoveAll(l.IndexRoot)
		if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", l.SourceRoot, filepath.Dir(l.IndexRoot)).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		sql := "CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT); INSERT INTO words VALUES ('1', 'yes.txt', 'text of plans/yes.txt'), ('2', 'no.txt', 'text of plans/no.txt');"
		if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(l.IndexRoot, "plans", "db.db"), sql).CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatal(err, string(out))
		}
		m.Corpus.Reg.StaleProbe(l.IndexRoot)
		m.Corpus.Reg.Probe(t.Context(), l.IndexRoot)
		for _, f := range []string{"plans/yes.txt", "deep/in/yes.txt", "signed"} {
			if l.ID == "desktop" {
				_, err = m.Corpus.Search.Tags.Library.Set(kbpkg.Library{ID: l.ID, IndexRoot: l.IndexRoot}, f, []string{"review"})
			} else {
				err = m.Corpus.Search.Tags.Overlay.Set(f, []string{"review"})
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	m.Corpus.Reg.CountedForTests()
	m.Corpus.Search.Tags.Invalidate(t.Context())
	return m
}

// runHeld runs a tool, and gives its answer and the GUFI commands it sent.
func runHeld(t *testing.T, m *Module, name string, args map[string]any, ctx ToolCtx) (*Outcome, []string) {
	t.Helper()
	tc, done := gufitrace.Start(t.Context(), "tool")
	o, err := goExecutors[name](m, httptest.NewRequest("POST", "/", nil).WithContext(tc), args, ctx)
	if err != nil {
		o = &Outcome{Result: err.Error(), Failed: true}
	}
	all := done()
	if len(o.Gufi) > 0 {
		var own []gufitrace.Command
		if err := json.Unmarshal(o.Gufi, &own); err != nil {
			t.Fatal(err)
		}
		all = append(all, own...)
	}
	var sent []string
	for _, c := range all {
		_, args, _ := strings.Cut(c.Command, "gufi_query ")
		sent = append(sent, args)
	}
	return o, sent
}

// A chat limited to a label reads and lists only what carries it, its own
// or a folder's, in the main library and another; the tool says what it
// left out; and a file the person named, linked or attached is read.
func TestReadingAndListingKeepToTheLabels(t *testing.T) {
	m := labeledTree(t)
	for _, lib := range []string{"desktop", "kb"} {
		ctx := ToolCtx{Library: []string{lib}, LabelScope: []string{"review"}}
		with := "this chat's Scope is limited to files with the label review"
		for _, tool := range []string{"read_kb_file", "read_original"} {
			for _, rel := range []string{"plans/yes.txt", "signed/sub/any.txt", "./deep/in/yes.txt"} {
				if o, _ := runHeld(t, m, tool, map[string]any{"path": rel}, ctx); !strings.Contains(o.Result, "text of "+strings.TrimPrefix(rel, "./")) {
					t.Errorf("%s %s %s: %q", lib, tool, rel, o.Result)
				}
			}
			for _, rel := range []string{"plans/no.txt", "other/no.txt", "signed/../other/no.txt", "never/there.txt"} {
				o, _ := runHeld(t, m, tool, map[string]any{"path": rel}, ctx)
				if strings.Contains(o.Result, "text of") || !strings.Contains(o.Result, "was not read: "+with+", and this is not one of them.") || len(o.Files) != 0 {
					t.Errorf("%s %s %s: %q", lib, tool, rel, o.Result)
				}
			}
			o, sent := runHeld(t, m, tool, map[string]any{"paths": []any{"plans/yes.txt", "plans/no.txt"}}, ctx)
			if !strings.Contains(o.Result, "text of plans/yes.txt") || strings.Contains(o.Result, "text of plans/no.txt") || !strings.Contains(o.Result, "### plans/no.txt\nnot read: "+with) || len(o.Files) != 1 {
				t.Errorf("%s %s two: %q", lib, tool, o.Result)
			}
			// The file that is refused is in no query.
			if strings.Contains(strings.Join(sent, " "), "no.txt") {
				t.Errorf("%s %s: %q", lib, tool, sent)
			}
		}
		for dir, want := range map[string]string{
			"plans":   "- plans/yes.txt (21b)\n1 other is left out: " + with + ".",
			"deep":    "d deep/in/",
			"deep/in": "- deep/in/yes.txt (23b)\n1 other is left out: " + with + ".",
			"signed":  "d signed/sub/",
			"other":   "(empty)\n2 others are left out: " + with + ".",
		} {
			if o, _ := runHeld(t, m, "list_kb_dir", map[string]any{"path": dir}, ctx); o.Result != want {
				t.Errorf("%s list %s: %q, want %q", lib, dir, o.Result, want)
			}
		}
		o, _ := runHeld(t, m, "list_kb_dir", map[string]any{"path": ""}, ctx)
		for _, d := range []string{"d plans/", "d deep/", "d signed/", "- " + labelFarName} {
			if !strings.Contains(o.Result, d) {
				t.Errorf("%s list: no %s in %.300q", lib, d, o.Result)
			}
		}
		if strings.Contains(o.Result, "other/") || strings.Contains(o.Result, "reservoir-001") || o.Listing.Total != len(o.Listing.Entries) {
			t.Errorf("%s list: %.300q", lib, o.Result)
		}
	}
}

// What the person named is read whatever its label; what is like it is not.
func TestAFileThePersonNamedIsRead(t *testing.T) {
	m := labeledTree(t)
	other := "other/no.txt"
	id := base64.RawURLEncoding.EncodeToString([]byte("uploads/chat/plan.txt"))
	up := filepath.Join(m.A.Cfg.KBRoot, "uploads", "chat", "plan.txt")
	os.MkdirAll(filepath.Dir(up), 0o755)
	os.WriteFile(up, []byte("text of plan"), 0o644)
	for _, c := range []struct {
		said, rel string
		want      bool
	}{
		{"Read other/no.txt please.", other, true},
		{"Read OTHER/No.txt, then stop", other, true},
		{"what is in no.txt?", other, true},
		{"see `no.txt`.", other, true},
		{"see /other/no.txt", other, true},
		{"see @[other/no.txt]", other, true},
		{"see @[Desktop:other/no.txt]", other, true},
		{"see @[Papers:elsewhere.txt]", other, false},
		{"see [it](#open=file:other/site%20survey.txt&lib=desktop)", "other/site survey.txt", true},
		// Named by a link with brackets in its name, written as the page
		// writes it, or pasted.
		{"see @[named/o'neil's [draft] (v2).txt]", "named/o'neil's [draft] (v2).txt", true},
		{`see @[Desktop:named/a\]b.txt] now`, "named/a]b.txt", true},
		{"see [it](#open=file:named/o'neil's%20%5Bdraft%5D%20(v2).txt&lib=desktop)", "named/o'neil's [draft] (v2).txt", true},
		{"see @[named/o'neil's [draft]", "named/o'neil's [draft] (v2).txt", false},
		{"compare the site survey.txt", "other/site survey.txt", true},
		{"no text here", other, false},
		{"no.txt.bak is old", other, false},
		{"casino.txt", other, false},
		{"another/no.txt", other, false},
		{"third/no.txt", other, false},
		{"everything in other/", other, false},
		{"", other, false},
	} {
		conv := m.Conv.Create(nil, "")
		m.Conv.RecordUserTurn(conv.ID, "u1", c.said, nil, "")
		m.Conv.RecordUserTurn(conv.ID, "u2", "and go on", sp("u1"), "")
		for how, ctx := range map[string]ToolCtx{
			"kept in the chat": {ConversationID: sp(conv.ID)},
			"in this turn":     {said: []string{c.said}},
		} {
			ctx.Library, ctx.LabelScope = []string{"desktop"}, []string{"review"}
			if o, _ := runHeld(t, m, "read_kb_file", map[string]any{"path": c.rel}, ctx); strings.Contains(o.Result, "text of") != c.want {
				t.Errorf("said %q, %s, %s: %q", c.said, how, c.rel, o.Result)
			}
		}
	}
	// Not by what the assistant said, nor in another chat.
	conv := m.Conv.Create(nil, "")
	m.Conv.RecordUserTurn(conv.ID, "u1", "go on", nil, "")
	m.Conv.RecordAssistantTurn(conv.ID, conversations.Message{ID: "a1", Role: "assistant", Content: sp("I will read other/no.txt"), ParentID: sp("u1")})
	ctx := ToolCtx{Library: []string{"desktop"}, LabelScope: []string{"review"}, ConversationID: sp(conv.ID)}
	if o, _ := runHeld(t, m, "read_kb_file", map[string]any{"path": other}, ctx); strings.Contains(o.Result, "text of") {
		t.Errorf("named by the assistant: %q", o.Result)
	}
	// Attached, and written to piko while it works.
	ctx.Library = []string{"kb"}
	if o, _ := runHeld(t, m, "read_kb_file", map[string]any{"path": "uploads/chat/plan.txt"}, ctx); strings.Contains(o.Result, "text of") {
		t.Errorf("not attached: %q", o.Result)
	}
	m.Conv.RecordUserTurnWith(conv.ID, "u2", "see this", sp("a1"), "", m.attachmentRefs(httptest.NewRequest("POST", "/", nil), []string{id}))
	m.Conv.AddPikoSteer(conv.ID, conversations.PikoSteer{Session: "s", Note: "n", Text: "and other/no.txt"})
	for _, rel := range []string{"uploads/chat/plan.txt", other} {
		if o, _ := runHeld(t, m, "read_kb_file", map[string]any{"path": rel}, ctx); !strings.Contains(o.Result, "text of") {
			t.Errorf("%s: %q", rel, o.Result)
		}
	}
}

// A library whose labels cannot be read gives no file and no listing,
// but a file the person named.
func TestToolsGiveNothingWhereLabelsAreNotRead(t *testing.T) {
	m := labeledTree(t)
	os.WriteFile(m.Corpus.Search.Tags.Library.LabelsFile("desktop"), []byte("{"), 0o644)
	os.WriteFile(filepath.Join(m.A.Cfg.IndexBase, "tags-overlay.json"), []byte("{"), 0o644)
	m.Corpus.Search.Tags.Invalidate(t.Context())
	for _, lib := range []string{"desktop", "kb"} {
		ctx := ToolCtx{Library: []string{lib}, LabelScope: []string{"review"}, said: []string{"read no.txt"}}
		for _, tool := range []string{"read_kb_file", "read_original", "list_kb_dir"} {
			args := map[string]any{"path": "plans/yes.txt"}
			if tool == "list_kb_dir" {
				args["path"] = "plans"
			}
			if o, _ := runHeld(t, m, tool, args, ctx); !strings.Contains(o.Result, "its labels could not be read") || strings.Contains(o.Result, "text of") || strings.Contains(o.Result, "- plans") {
				t.Errorf("%s %s: %q", lib, tool, o.Result)
			}
		}
		if o, _ := runHeld(t, m, "read_kb_file", map[string]any{"path": "plans/no.txt"}, ctx); !strings.Contains(o.Result, "text of") {
			t.Errorf("%s, named: %q", lib, o.Result)
		}
	}
}

// A chat with no label sends what it sent, and answers what it answered,
// before a label could hold a tool: no command for the labels, no line.
func TestToolsWithNoLabelAreAsBefore(t *testing.T) {
	m := labeledTree(t)
	for _, lib := range []string{"desktop", "kb"} {
		l, err := m.namedLibrary(lib, ToolCtx{})
		if err != nil {
			t.Fatal(err)
		}
		ctx := ToolCtx{Library: []string{lib}}
		for _, c := range []struct {
			tool string
			args map[string]any
			want []string
		}{
			{"read_kb_file", map[string]any{"path": "plans/no.txt"}, []string{"-n 1 --min-level 0 --max-level 0 -E 'SELECT wordf FROM words WHERE fname = '\\''no.txt'\\'' LIMIT 1;' " + filepath.Join(l.IndexRoot, "plans")}},
			{"list_kb_dir", map[string]any{"path": "plans"}, nil},
			{"read_original", map[string]any{"path": "plans/no.txt"}, nil},
		} {
			o, got := runHeld(t, m, c.tool, c.args, ctx)
			if !slices.Equal(got, c.want) {
				t.Errorf("%s %s: %q, want %q", lib, c.tool, got, c.want)
			}
			if strings.Contains(o.Result, "label") || c.tool == "list_kb_dir" && o.Result != "- plans/no.txt (20b)\n- plans/yes.txt (21b)" {
				t.Errorf("%s %s: %q", lib, c.tool, o.Result)
			}
		}
	}
}

// A file the person names while an answer runs is read when the model asks
// for it again in that answer: the refusal before it is not repeated.
func TestAFileNamedWhileTheAnswerRunsIsRead(t *testing.T) {
	env, _ := eightFolders(t, "")
	m, srv, gw, _ := newTestModule(t, env)
	var seen [][]string
	m.Tools = scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}
	c := m.Conv.Create(nil, "")
	ask := call("read_original", `{"path":"reservoir-desktop.txt","library":"desktop"}`)
	gw.load([]reply{
		{fn: func([]byte) reply {
			if code, out, _ := send(t, "POST", srv.URL+"/api/chat/steer", `{"conversationId":"`+c.ID+`","id":"q1","text":"it is reservoir-desktop.txt"}`); code != 200 {
				t.Errorf("steer: %d %v", code, out)
			}
			return ask
		}},
		ask, text("Read."),
	})
	post(t, srv.URL, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "library": []any{"desktop"}, "labelScope": []any{"review"},
		"messages": []any{map[string]any{"role": "user", "content": "Find the survey."}}})
	asked := modelAsked(t, gw)
	refused := strings.Index(asked, "was not read: this chat's Scope is limited to files with the label review")
	read := strings.LastIndex(asked, "Reservoir survey notes kept in desktop.")
	if len(seen) != 2 || refused < 0 || read < refused {
		t.Errorf("run %d times, refused at %d, read at %d: %s", len(seen), refused, read, asked)
	}
}

// query_corpus counts the labeled files alone and says so, in one library
// and in all; one whose labels cannot be read is refused alone, and named
// among others.
func TestQueryCorpusCountsTheLabeledFiles(t *testing.T) {
	m := labeledLibraries(t)
	ctx := ToolCtx{Library: []string{"all"}, LabelScope: []string{"review"}}
	only := "\nOnly files with the label review are counted: this chat's Scope is limited to them."
	for _, lib := range []string{"desktop", "kb"} {
		o, _ := runHeld(t, m, "query_corpus", map[string]any{"canned": "by_extension", "library": lib}, ctx)
		if o.Result != "extension | files | bytes\ntxt | 1 | 1"+only {
			t.Errorf("%s: %q", lib, o.Result)
		}
	}
	o, _ := runHeld(t, m, "query_corpus", map[string]any{"canned": "largest", "n": 50.0}, ctx)
	if strings.Count(o.Result, labelFarName) != 2 || strings.Contains(o.Result, "reservoir-0") || !strings.HasSuffix(o.Result, only) || len(o.cite) != 2 {
		t.Errorf("all: %q, cites %v", o.Result, o.cite)
	}
	os.WriteFile(m.Corpus.Search.Tags.Library.LabelsFile("desktop"), []byte("{"), 0o644)
	if o, sent := runHeld(t, m, "query_corpus", map[string]any{"canned": "largest", "library": "desktop"}, ctx); !strings.Contains(o.Result, "Desktop cannot be queried: its labels could not be read") || len(sent) != 0 {
		t.Errorf("not read: %q %q", o.Result, sent)
	}
	o, _ = runHeld(t, m, "query_corpus", map[string]any{"canned": "largest"}, ctx)
	if strings.Count(o.Result, labelFarName) != 1 || !strings.Contains(o.Result, only+"\nLeft out or searched in part: Desktop (its labels could not be read") {
		t.Errorf("one not read: %q", o.Result)
	}
	o, _ = runHeld(t, m, "query_corpus", map[string]any{"canned": "by_extension", "library": "desktop"}, ToolCtx{Library: []string{"all"}})
	if strings.Contains(o.Result, "label") || !strings.Contains(o.Result, "txt | 122 |") {
		t.Errorf("no label: %q", o.Result)
	}
}

// A file the chat's own tools wrote is read in a chat with labels, under
// the name it has now; a write that failed, a change of a file the labels
// leave out, and a copy, a move or a document made of one open nothing.
func TestAFileTheChatWroteIsRead(t *testing.T) {
	m := labeledTree(t)
	kbRoot := m.A.Cfg.KBRoot
	for _, f := range []string{"out/a.md", "out/b.md", "out/c.md", "out/d.md", "out/e.md", "named/src.md", "signed/src.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(kbRoot, f)), 0o755)
		os.WriteFile(filepath.Join(kbRoot, f), []byte("# kept text of "+f+"\n"), 0o644)
	}
	labels := []string{"review"}
	conv := ""
	begin := func(said string) {
		conv = m.Conv.Create(nil, "").ID
		m.Conv.RecordUserTurn(conv, "u1", said, nil, "")
	}
	run := func(fails bool, tool, args string) string {
		t.Helper()
		o, _ := m.executeInGo(httptest.NewRequest("POST", "/", nil), tool, args, ToolCtx{ConversationID: sp(conv), LabelScope: labels})
		if o.Failed != fails {
			t.Fatalf("%s %s: %+v", tool, args, o)
		}
		return o.Result
	}
	reads := func(want bool, rels ...string) {
		t.Helper()
		for _, rel := range rels {
			o, _ := m.executeInGo(httptest.NewRequest("POST", "/", nil), "read_kb_file", `{"path":"`+rel+`"}`, ToolCtx{ConversationID: sp(conv), LabelScope: []string{"review"}})
			if refused := strings.Contains(o.Result, "was not read: this chat's Scope"); refused == want {
				t.Errorf("%s: read %v, want %v: %.200q", rel, !refused, want, o.Result)
			}
		}
	}

	begin("Write a summary and check it.")
	run(false, "write_kb_file", `{"path":"new/sum.md","content":"# Sum\n\nFirst.","also":"docx"}`)
	reads(true, "new/sum.md", "new/sum.docx")
	run(false, "edit_kb_file", `{"path":"new/sum.md","edits":[{"find":"First.","replace":"Second."}]}`)
	run(false, "edit_kb_file", `{"path":"new/sum.md","edits":[{"find":"Second.","replace":"Third."}]}`)
	run(false, "write_kb_file", `{"path":"new/log.txt","content":"one\n","append":true}`)
	run(false, "write_kb_file", `{"path":"new/log.txt","content":"two\n","append":true}`)
	reads(true, "new/sum.md", "new/log.txt")
	// Under its new name alone.
	run(false, "rename_kb_file", `{"path":"new/sum.md","name":"total.md"}`)
	run(false, "copy_kb_files", `{"paths":["new/total.md"],"dest":"copies"}`)
	run(false, "move_kb_files", `{"paths":["new"],"dest":"moved"}`)
	reads(true, "moved/new/total.md", "moved/new/log.txt", "copies/total.md")
	reads(false, "new/sum.md", "new/total.md", "new/log.txt")
	// Another chat's.
	was := conv
	begin("Go on.")
	reads(false, "moved/new/total.md")
	conv = was

	// What failed wrote nothing.
	begin("Go on.")
	run(true, "write_kb_file", `{"path":"out/a.md","content":"mine"}`)
	run(true, "edit_kb_file", `{"path":"out/a.md","edits":[{"find":"not in it","replace":"x"}]}`)
	// A file left out is not changed, copied, renamed, moved or made into a
	// document, nor written over (labelchange_test.go).
	run(true, "edit_kb_file", `{"path":"out/a.md","append":"more"}`)
	run(true, "write_kb_file", `{"path":"out/a.md","content":"more","append":true}`)
	run(true, "write_kb_file", `{"path":"out/e.md","content":"mine","overwrite":true}`)
	run(true, "copy_kb_files", `{"paths":["out/a.md"],"dest":"opened"}`)
	run(true, "rename_kb_file", `{"path":"out/b.md","name":"b2.md"}`)
	run(true, "move_kb_files", `{"paths":["out/c.md"],"dest":"opened"}`)
	run(true, "write_kb_file", `{"path":"opened/d.docx","source":"out/d.md"}`)
	reads(false, "out/a.md", "out/b.md", "out/c.md", "out/e.md")
	// Done while the chat had no labels, none of it opens the file; one
	// written over whole is the chat's own, and taken by another file is not.
	labels = nil
	run(false, "edit_kb_file", `{"path":"out/a.md","append":"more"}`)
	run(false, "write_kb_file", `{"path":"out/a.md","content":"more","append":true}`)
	run(false, "copy_kb_files", `{"paths":["out/a.md"],"dest":"opened"}`)
	run(false, "rename_kb_file", `{"path":"out/b.md","name":"b2.md"}`)
	run(false, "move_kb_files", `{"paths":["out/c.md"],"dest":"opened"}`)
	run(false, "write_kb_file", `{"path":"opened/d.docx","source":"out/d.md"}`)
	reads(false, "out/a.md", "opened/a.md", "out/b2.md", "opened/c.md", "opened/d.docx")
	run(false, "write_kb_file", `{"path":"out/e.md","content":"mine","overwrite":true}`)
	reads(true, "out/e.md")
	run(false, "write_kb_file", `{"path":"out/e.docx","content":"mine"}`)
	reads(true, "out/e.docx")
	run(false, "write_kb_file", `{"path":"out/e.docx","source":"out/d.md","overwrite":true}`)
	reads(false, "out/e.docx")
	labels = []string{"review"}
	// Made of a file the labels keep, or one the person named.
	run(false, "write_kb_file", `{"path":"made/signed.docx","source":"signed/src.md"}`)
	reads(true, "made/signed.docx")
	begin("Copy named/src.md for me.")
	run(false, "copy_kb_files", `{"paths":["named/src.md"],"dest":"made"}`)
	run(false, "rename_kb_file", `{"path":"made/src.md","name":"fresh.md"}`)
	reads(true, "made/fresh.md")

	// Written before the chat had labels: its own file is read once it
	// has; a copy made then of one they leave out is not.
	begin("Go on.")
	labels = nil
	run(false, "write_kb_file", `{"path":"early/mine.md","content":"mine"}`)
	run(false, "copy_kb_files", `{"paths":["out/a.md"],"dest":"early"}`)
	reads(true, "early/mine.md")
	reads(false, "early/a.md")
}

// In a person's own library too, and in the chat as it is kept.
func TestAFileWrittenInMyLibraryIsTheChats(t *testing.T) {
	b := newWhereBed(t)
	r := b.req(false)
	conv := b.m.Conv.Create(nil, "ada").ID
	for _, c := range [][2]string{
		{"write_kb_file", `{"path":"My library/notes/new.md","content":"mine"}`},
		{"copy_kb_files", `{"paths":["My library/notes/new.md","My library/notes/idea.md"],"dest":"My library/copies"}`},
		{"rename_kb_file", `{"path":"My library/notes/new.md","name":"newer.md"}`},
		{"move_kb_files", `{"paths":["My library/notes/newer.md","My library/notes/todo.md"],"dest":"My library/moved"}`},
		{"edit_kb_file", `{"path":"My library/notes/idea.md","append":"more"}`},
	} {
		if o := b.call(r, conv, c[0], c[1]); o.Failed {
			t.Fatalf("%v: %+v", c, o)
		}
	}
	var got []string
	for _, f := range b.m.Conv.Get(conv).Wrote {
		got = append(got, f.Library+":"+f.Path)
	}
	slices.Sort(got)
	if want := []string{"space-ada:copies/new.md", "space-ada:moved/newer.md"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// In the turn that writes it, the first of a chat, the Studio's loop reads
// the file back.
func TestTheLoopReadsBackWhatItWrote(t *testing.T) {
	env, _ := eightFolders(t, "")
	m, srv, gw, _ := newTestModule(t, env)
	var seen [][]string
	m.Tools = scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}
	gw.load([]reply{call("read_original", `{"path":"sum.md"}`), call("write_kb_file", `{"path":"sum.md","content":"What the survey says."}`), call("read_original", `{"path":"sum.md"}`), text("Checked.")})
	post(t, srv.URL, map[string]any{"conversationId": "c-new", "userMessageId": "u1", "labelScope": []any{"review"}, "approvals": "auto",
		"messages": []any{map[string]any{"role": "user", "content": "Write a summary and check it."}}})
	asked := modelAsked(t, gw)
	refused, read := strings.Index(asked, "was not read: this chat's Scope"), strings.LastIndex(asked, `"role":"tool"`)
	if len(seen) != 3 || refused < 0 || !strings.Contains(asked[read:], "What the survey says.") {
		t.Errorf("run %d times, refused at %d: %s", len(seen), refused, asked)
	}
}

// A piko chat's calls reach its own files too, as its tools make them.
func TestAPikoChatReadsBackWhatItWrote(t *testing.T) {
	m := labeledTree(t)
	conv := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Session: "s1", LabelScope: []string{"review"}}).ID
	for _, c := range []struct{ tool, args, want string }{
		{"read_kb_file", `{"path":"other/no.txt"}`, "was not read: this chat's Scope"},
		{"write_kb_file", `{"path":"new/sum.md","content":"What the survey says."}`, "Wrote new/sum.md"},
		{"read_kb_file", `{"path":"new/sum.md"}`, "What the survey says."},
	} {
		r := httptest.NewRequest("POST", "/", nil)
		ctx, _ := m.chatToolCtx(r, conv)
		if o, _ := m.executeInGo(r, c.tool, c.args, ctx); !strings.Contains(o.Result, c.want) {
			t.Errorf("%s %s: %q, want %q", c.tool, c.args, o.Result, c.want)
		}
	}
}
