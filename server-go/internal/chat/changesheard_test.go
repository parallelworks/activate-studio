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
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// Each tool that changes a library moves the count an open page follows
// (mainlib.Writes), also where the rest of its call waits for a card; a
// person's own library moves it for them alone.
func TestEveryChangeAChatMakesIsCounted(t *testing.T) {
	b := newChangeBed(t)
	b.begin("Work on the folder old.")
	one := httptest.NewRequest("GET", "/", nil)
	moves := func(what string, r *http.Request, want bool, do func() *Outcome) {
		t.Helper()
		was, _ := mainlib.Writes(r)
		o := do()
		if now, _ := mainlib.Writes(r); now != was != want {
			t.Errorf("%s: counted %v: %+v", what, now != was, o)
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
		moves(c[0]+" "+c[1], one, true, func() *Outcome { return b.run(c[0], c[1]) })
	}
	moves("read", one, false, func() *Outcome { return b.run("read_kb_file", `{"path":"moved/b.md"}`) })
	moves("refused", one, false, func() *Outcome { return b.run("edit_kb_file", `{"path":"out/a.md","append":"more"}`) })
}

func TestAChangeInMyLibraryIsCountedForItsPerson(t *testing.T) {
	newWhereBed(t)
	as := func(name string) *http.Request {
		return auth.WithUser(httptest.NewRequest("POST", "/", nil), &auth.User{ID: name, Username: name})
	}
	ada, bob := as("ada"), as("bob")
	a, own := mainlib.Writes(ada)
	o, _ := mainlib.Writes(bob)
	kbpkg.LabelsChanged(ada, kbpkg.Library{ID: "space-ada", Space: true})
	if a2, own2 := mainlib.Writes(ada); a2 == a || own2 == own {
		t.Error("not counted for ada")
	}
	if o2, _ := mainlib.Writes(bob); o2 != o {
		t.Error("counted for bob")
	}
	kbpkg.LabelsChanged(ada, kbpkg.Library{ID: "field", Local: true})
	if o2, _ := mainlib.Writes(bob); o2 == o {
		t.Error("a library for everyone is not counted for bob")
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
