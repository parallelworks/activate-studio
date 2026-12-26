package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// goesOn is the assistant's routes that go on with the shared library left
// out while it follows its folders' permissions: the chat, its steers,
// piko's continue and restart, the Studio's MCP tools and an outside
// harness's model calls.
var goesOn = []string{"POST /api/chat/stream", "POST /api/chat/steer", "POST /api/chat/pwcode/continue", "POST /api/chat/pwcode/restart",
	"GET /api/mcp", "POST /api/mcp", "POST /api/harness/{id}/v1/chat/completions"}

// gateReq is a request on route pattern with this query and body.
func gateReq(pattern, query, body string) *http.Request {
	method, path, _ := strings.Cut(pattern, " ")
	path = strings.ReplaceAll(path, "{id}", "h1")
	if query != "" {
		path += "?" + query
	}
	var r *http.Request
	if body == "" || method == "GET" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

// TestTheAssistantsRoutesGoOnWithTheSharedLibraryLeftOut: with the setting
// on, and while it is not known, a request on one of goesOn that names
// other libraries, every library or none goes on, closed to the shared
// library; one that names the shared library alone is refused with the
// gate's sentence. Every other route is as it was: attachments, agents,
// past tasks and piko on the library stay refused. With the setting off
// nothing is closed.
func TestTheAssistantsRoutesGoOnWithTheSharedLibraryLeftOut(t *testing.T) {
	s := gateServerWith(t, false)
	for _, st := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		s.App.SetFolderState(st)
		for _, p := range goesOn {
			for _, c := range []struct{ query, body string }{{"", ""}, {"", `{}`}, {"", `{"library":"all"}`}, {"", `{"library":["desktop"]}`},
				{"", `{"library":["kb","desktop"]}`}, {"library=desktop", ""}, {"", `{"library":null}`},
				// The page's own, for someone whose only library is the shared one.
				{"", `{"model":"m","messages":[{"role":"user","content":"hello"}],"conversationId":"c1","labelScope":[],"library":null,"agent":null,"engine":"pwcode","tools":["kb","workflows"]}`}} {
				if strings.HasPrefix(p, "GET") && c.body != "" {
					continue
				}
				r, f := s.folderGate(gateReq(p, c.query, c.body), p)
				if f != nil {
					t.Errorf("%v %s %s%s: refused: %s", st, p, c.query, c.body, f.Reason)
					continue
				}
				if foldergate.Closed(r.Context()) == nil {
					t.Errorf("%v %s %s%s: not closed to the shared library", st, p, c.query, c.body)
				}
			}
			for _, c := range []struct{ query, body string }{{"library=kb", ""}, {"", `{"library":"kb"}`}, {"", `{"library":["kb"]}`}, {"", `{"library":" KB "}`}} {
				if strings.HasPrefix(p, "GET") && c.body != "" {
					continue
				}
				_, f := s.folderGate(gateReq(p, c.query, c.body), p)
				// Without sign-in the one person administers the Studio, so
				// not known they are told what on tells them.
				if f == nil || !strings.Contains(f.Reason, "read it as you yet") {
					t.Errorf("%v %s %s%s: the shared library alone: %+v", st, p, c.query, c.body, f)
				}
			}
		}
		// What the assistant does not reach stays refused, naming no
		// library as it always did.
		for _, p := range []string{"GET /api/chat/attachments/{id}/download", "GET /api/delegated", "GET /api/tasks", "GET /api/tasks/{id}",
			"GET /api/fleet", "GET /api/chat/pwcode/start/library", "POST /api/kb/label-suggestions"} {
			if _, f := s.folderGate(gateReq(p, "", `{}`), p); f == nil {
				t.Errorf("%v %s: let through", st, p)
			}
		}
	}
	// Only goesOn changed in the table: the routes that kept the others
	// before are search and labels.
	for p, e := range foldergate.Routes {
		was := p == "GET /api/search" || p == "GET /api/tags"
		if e.Others != (was || slices.Contains(goesOn, p)) {
			t.Errorf("%s: Others %v", p, e.Others)
		}
	}
	s.App.SetFolderState(app.FoldersOff)
	for _, p := range goesOn {
		in := gateReq(p, "library=kb", "")
		if r, f := s.folderGate(in, p); f != nil || r != in || foldergate.Marked(r.Context()) {
			t.Errorf("off, %s: changed: %+v", p, f)
		}
	}
}
