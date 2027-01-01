package server

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/chat"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// The answers of GET /api/kb/which in the person bed: the shared library
// has the path, it does not, or it could not say for this person.
const (
	whichHas  = `{"libraries":[{"id":"kb","label":"Shared library"}],"unreachable":0}`
	whichNone = `{"libraries":[],"unreachable":0}`
	whichDown = `{"libraries":[],"unreachable":1}`
)

func (b *personBed) which(who, p string) string {
	b.t.Helper()
	code, out := b.as(who, "/api/kb/which?path="+url.QueryEscape(p))
	if code != 200 {
		b.t.Errorf("%s which %s: %d %.200s", who, p, code, out)
	}
	return strings.TrimSpace(out)
}

// While the shared library follows its folders' permissions, "which
// library has this path" is whether the person's own account may open it:
// a file in a folder they may not list, or one they may not read, answers
// exactly as a path that is not there, so no one learns from it that a
// file exists that they may not see. A person who cannot be read as gets
// the same answer for every path.
func TestWhichLibraryHasAPathAsThePerson(t *testing.T) {
	b := newPersonBed(t)
	for p, want := range map[string]string{
		"open/alpha.md":      whichHas,
		"open":               whichHas,
		"blind/hiddenx.md":   whichHas, // opened by its exact name, as the file view does
		"open/closedfile.md": whichNone,
		"nolist/secretx.md":  whichNone,
		"nolist":             whichNone,
		"shutall/a.md":       whichNone,
		"open/nothere.md":    whichNone,
		"nolist/nothere.md":  whichNone,
		"gone/x.md":          whichNone,
	} {
		if got := b.which("ada", p); got != want {
			t.Errorf("ada %s: %s, want %s", p, got, want)
		}
	}
	for _, p := range []string{"open/alpha.md", "open/closedfile.md", "nolist/secretx.md", "gone/x.md"} {
		if got := b.which("frank", p); got != whichDown {
			t.Errorf("frank, who cannot be read as, %s: %s, want %s", p, got, whichDown)
		}
	}
	// Not known: the shared library is its administrators' alone, and a
	// person's answer is the same for a file that is there and one that
	// is not.
	b.a.SetFolderState(app.FoldersNotKnown)
	c1, o1 := b.as("ada", "/api/kb/which?path=open/alpha.md")
	c2, o2 := b.as("ada", "/api/kb/which?path=open/nothere.md")
	if c1 != c2 || o1 != o2 || c1 == 200 && strings.Contains(o1, `"kb"`) {
		t.Errorf("not known: %d %s, and for a path that is not there %d %s", c1, o1, c2, o2)
	}
}

// With the setting off, GET /api/kb/which answers as on main: the shared
// library is read as the Studio's account (here the test's own), which may
// see the closed file and may not enter the folder closed to it.
func TestWhichWithTheSettingOffIsAsBefore(t *testing.T) {
	b := newPersonBed(t)
	b.a.SetFolderState(app.FoldersOff)
	for p, want := range map[string]string{
		"open/alpha.md":      whichHas,
		"open/closedfile.md": whichHas,
		"blind/hiddenx.md":   whichHas,
		"nolist/secretx.md":  whichNone,
		"open/nothere.md":    whichNone,
		"gone/x.md":          whichNone,
	} {
		for _, who := range []string{"ada", "frank"} {
			if got := b.which(who, p); got != want {
				t.Errorf("off, %s %s: %s, want %s", who, p, got, want)
			}
		}
	}
}

// show_in_viewer, with the assistant's piece taken as built so it runs
// while the setting is on: whether the shared library has a file is the
// person's account's word, and a file they may not open answers as one that
// is not there. With the setting off it is as on main.
func TestShowInViewerAsThePerson(t *testing.T) {
	b := newPersonBed(t)
	saved := foldergate.Built
	foldergate.Built = 4
	t.Cleanup(func() { foldergate.Built = saved })
	show := func(who, target string) string {
		t.Helper()
		r := auth.WithUser(httptest.NewRequest("POST", "/api/chat/stream", nil), &auth.User{ID: who, Username: who})
		o, err := chat.Default.Tools.Execute(r, "show_in_viewer", `{"kind":"file","target":"`+target+`"}`, chat.ToolCtx{UserID: &who})
		if err != nil || o == nil {
			t.Fatalf("%s %s: %v", who, target, err)
		}
		// The answer names the path asked; the rest is compared.
		return strings.ReplaceAll(o.Result, target, "PATH")
	}
	if got := show("ada", "open/alpha.md"); !strings.Contains(got, "(#open=file:open%2Falpha.md)") {
		t.Errorf("ada, a file she may open: %q", got)
	}
	missing := show("ada", "open/nothere.md")
	if strings.Contains(missing, "](") || !strings.Contains(missing, "Not found") {
		t.Fatalf("ada, a file that is not there: %q", missing)
	}
	for _, p := range []string{"open/closedfile.md", "nolist/secretx.md", "shutall/a.md"} {
		if got := show("ada", p); got != missing {
			t.Errorf("ada %s: %q, want what a file that is not there gets: %q", p, got, missing)
		}
	}
	if got := show("frank", "open/alpha.md"); strings.Contains(got, "](") || got != show("frank", "open/nothere.md") {
		t.Errorf("frank, who cannot be read as: %q", got)
	}

	b.a.SetFolderState(app.FoldersOff)
	if got := show("ada", "open/closedfile.md"); !strings.Contains(got, "(#open=file:open%2Fclosedfile.md)") {
		t.Errorf("off: the Studio's account sees the closed file, as on main: %q", got)
	}
	if got := show("ada", "open/nothere.md"); got != missing {
		t.Errorf("off, a file that is not there: %q, want %q", got, missing)
	}
}
