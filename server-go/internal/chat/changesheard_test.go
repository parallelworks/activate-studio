package chat

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// Each tool that changes a library moves the count an open page follows
// (mainlib.Writes), also where the rest of its call waits for a card; a
// person's own library moves it for them alone.
func TestEveryChangeAChatMakesIsCounted(t *testing.T) {
	b := newChangeBed(t)
	b.begin("Work on the folder old.")
	one := httptest.NewRequest("GET", "/", nil)
	// want is the one library counted, "" for none.
	moves := func(what, want string, do func() *Outcome) {
		t.Helper()
		was, _ := mainlib.Writes(one)
		o := do()
		now, _ := mainlib.Writes(one)
		for id, n := range now {
			if n != was[id] != (id == want) {
				t.Errorf("%s: %s counted %v: %+v", what, id, n != was[id], o)
			}
		}
		if want != "" && now[want] == was[want] {
			t.Errorf("%s: not counted in %s: %+v", what, want, o)
		}
	}
	for _, c := range [][2]string{
		{"write_kb_file", `{"path":"mine/a.md","content":"mine"}`},
		{"edit_kb_file", `{"path":"mine/a.md","append":"more"}`},
		{"apply_labels", `{"paths":"mine/a.md, old","add":"review"}`}, // old waits for the card
		{"apply_labels", `{"paths":"plans/yes.txt","add":"draft","library":"desktop"}`},
		{"copy_kb_files", `{"paths":["mine/a.md","old"],"dest":"signed"}`},
		{"rename_kb_file", `{"path":"mine/a.md","name":"b.md"}`},
		{"move_kb_files", `{"paths":["mine/b.md"],"dest":"moved"}`},
	} {
		in := kbpkg.PrimaryID
		if strings.Contains(c[1], "desktop") {
			in = "desktop"
		}
		moves(c[0]+" "+c[1], in, func() *Outcome { return b.run(c[0], c[1]) })
	}
	moves("read", "", func() *Outcome { return b.run("read_kb_file", `{"path":"moved/b.md"}`) })
	moves("refused", "", func() *Outcome { return b.run("edit_kb_file", `{"path":"out/a.md","append":"more"}`) })
}

// A label a chat puts on a file of a person's library on another computer is
// counted under the id a page that shows the library has.
func TestALabelInALibraryElsewhereIsCountedUnderItsID(t *testing.T) {
	b := newChangeBed(t)
	b.begin("Label data/run.md.")
	u := b.m.Corpus.Reg.Users()
	owner := u.OwnerOf("")
	if err := u.Save(owner, []libraries.UserDef{{ID: "u-proj", Label: "Proj", Site: "cluster", SourceRoot: sp("/work/proj"), IndexRoot: sp("/work/.ix/proj"), GufiBin: sp("/opt/gufi/bin"), State: "ready"}}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	bob := auth.WithUser(r, &auth.User{ID: "bob", Username: "bob"})
	o := b.run("apply_labels", `{"paths":"data/run.md","add":"draft","library":"u-proj"}`)
	if all, _ := mainlib.Writes(r); o.Failed || all["u-proj"] != 1 {
		t.Errorf("%+v %v", o, all)
	}
	if all, _ := mainlib.Writes(bob); all["u-proj"] != 0 {
		t.Errorf("a person's library is named to another: %v", all)
	}
}

func TestAChangeInMyLibraryIsCountedForItsPerson(t *testing.T) {
	newWhereBed(t)
	as := func(name string) *http.Request {
		return auth.WithUser(httptest.NewRequest("POST", "/", nil), &auth.User{ID: name, Username: name})
	}
	ada, bob := as("ada"), as("bob")
	count := func(r *http.Request, id string) [2]int64 {
		all, own := mainlib.Writes(r)
		return [2]int64{all[id], own[id]}
	}
	for _, c := range []struct {
		lib  kbpkg.Library
		mine bool
	}{
		{kbpkg.Library{ID: "u-space-ada", Space: true}, true},
		{kbpkg.Library{ID: "u-work", Mine: true, Site: "cluster"}, true},
		{kbpkg.Library{ID: "own-bucket", Bucket: true, Personal: true}, true},
		{kbpkg.Library{ID: "team-bucket", Bucket: true}, false},
		{kbpkg.Library{ID: "field", Local: true}, false},
	} {
		a, b := count(ada, c.lib.ID), count(bob, c.lib.ID)
		kbpkg.Wrote(ada, c.lib)
		if now := count(ada, c.lib.ID); now[0] == a[0] || now[1] == a[1] {
			t.Errorf("%s: not counted for ada", c.lib.ID)
		}
		if now := count(bob, c.lib.ID); now[0] != b[0] == c.mine || now[1] != b[1] {
			t.Errorf("%s: for bob %v, before %v", c.lib.ID, now, b)
		}
		if all, _ := mainlib.Writes(bob); c.mine {
			if _, there := all[c.lib.ID]; there {
				t.Errorf("%s is named to bob", c.lib.ID)
			}
		}
	}
}

// In a chat with labels, suggest_labels reads only what the chat may read,
// and says that others were left out.
func TestSuggestLabelsKeepsToTheLabels(t *testing.T) {
	env, _ := eightFolders(t, "")
	env["GUFI_BIN"] = t.TempDir()
	m, _, gw, _ := newTestModule(t, env)
	kbpkg.Register(http.NewServeMux(), m.A)
	m.Corpus.Search.Tags = kbpkg.Default.Tags
	root := m.A.Cfg.KBRoot
	for _, f := range []string{"set/in.md", "set/named.md", "set/above.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte("words of "+f), 0o644)
	}
	if _, _, _, err := kbpkg.Default.ApplyLabelsInLibrary(t.Context(), kbpkg.Library{ID: kbpkg.PrimaryID}, []string{"set/in.md"}, []string{"review"}, nil); err != nil {
		t.Fatal(err)
	}
	conv := m.Conv.Create(nil, "").ID
	m.Conv.RecordUserTurn(conv, "u1", "Label set/named.md", nil, "")
	ctx := ToolCtx{ConversationID: sp(conv), Model: sp("m"), LabelScope: []string{"review"}}
	run := func(args string, ctx ToolCtx) (string, string) {
		t.Helper()
		gw.load([]reply{text(`[{"path":"set/named.md","labels":["draft"],"why":"w"}]`)})
		o, _ := m.executeInGo(httptest.NewRequest("POST", "/", nil), "suggest_labels", args, ctx)
		if o.Failed {
			t.Fatalf("%+v", o)
		}
		return o.Result, modelAsked(t, gw)
	}
	const said = "Others are left out: this chat's Scope is limited to files with the label review."
	got, asked := run(`{"dir":"set","include_labelled":true,"limit":2}`, ctx)
	if !strings.Contains(asked, "set/in.md") || !strings.Contains(asked, "set/named.md") || strings.Contains(asked, "set/above.md") || !strings.Contains(got, said) {
		t.Errorf("%s\n%s", got, asked)
	}
	ctx.LabelScope = nil
	if got, asked = run(`{"dir":"set"}`, ctx); !strings.Contains(asked, "set/above.md") || strings.Contains(got, "left out") {
		t.Errorf("no labels chosen: %s\n%s", got, asked)
	}
}
