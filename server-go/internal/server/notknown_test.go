package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

const notKnownSays = "until its access setting is checked"

// notKnownStops is whether the first line refuses a route about the shared
// library while the setting is not known, to someone who does not
// administer the Studio: everything that reads or changes it, but what
// reads nothing of it, a route that leaves the shared part out itself (the
// second line), and ids made up here, which name nothing.
func notKnownStops(e foldergate.Entry) bool {
	switch e.Target {
	case foldergate.OwnPart, foldergate.Upload, foldergate.Link, foldergate.Job, foldergate.Selection:
		return false
	}
	return e.Reach != foldergate.None
}

// While it is not known whether the shared library follows its folders'
// permissions, it is its administrators' alone. Everyone else is refused
// every route that reads or changes it, by the route table and again where
// the table lets a request through, with one sentence; routes about their
// own libraries, and the index's brief state, answer them as before. An
// administrator gets what the setting on gives.
func TestNotKnownIsTheAdministratorsAlone(t *testing.T) {
	s, do := managesServer(t)
	s.App.SetFolderState(app.FoldersNotKnown)
	registered := muxPatterns(t, s.ported)
	ask := func(who, p, lib string) (int, string) {
		e := foldergate.Routes[p]
		r := sample(p, e, lib)
		body := ""
		if r.Body != nil && r.Method != "GET" {
			body = "{}"
		}
		return do(who, r.Method, r.URL.RequestURI(), body)
	}
	refused := 0
	for _, p := range registered {
		e, listed := foldergate.Routes[p]
		if !listed {
			continue
		}
		code, out := ask("ada", p, "kb")
		if notKnownStops(e) {
			refused++
			if code != http.StatusForbidden || !strings.Contains(out, notKnownSays) {
				t.Errorf("%s by a person who administers nothing, not known: %d %.200s", p, code, out)
			}
		} else if p != "GET /api/changelog" && strings.Contains(out, "folders' permissions") && !strings.Contains(out, notKnownSays) {
			// Refused, then, in the words of the setting on (which the change
			// log has too, as the title of the setting's own entry).
			t.Errorf("%s, not known: %d %.200s", p, code, out)
		}
		switch e.Target {
		case foldergate.LibParam, foldergate.Scope, foldergate.IDPath:
			// About another library: answered as with the setting on, or
			// refused where the setting on did not answer it either (a
			// library that is not there, or a route that reads the shared
			// library whatever it is asked).
			code, out := ask("ada", p, "u-own")
			s.App.SetFolderState(app.FoldersOn)
			onCode, onOut := ask("ada", p, "u-own")
			s.App.SetFolderState(app.FoldersNotKnown)
			// A route that keeps the other libraries (Entry.Others) answers
			// with the sentence in its omitted list: refused means a refusal.
			refusedNK := strings.Contains(out, notKnownSays) && code >= 300
			if refusedNK && onCode < 300 || !refusedNK && code != onCode {
				t.Errorf("%s about another library, not known: %d %.150s; on: %d %.150s", p, code, out, onCode, onOut)
			}
		}
	}
	if refused < 80 {
		t.Fatalf("only %d routes asked", refused)
	}

	// The administrator: as with the setting on, route by route.
	for _, p := range registered {
		e, listed := foldergate.Routes[p]
		if !listed || !strings.HasPrefix(p, "GET ") {
			continue
		}
		s.App.SetFolderState(app.FoldersOn)
		onCode, onOut := ask("boss", p, "kb")
		s.App.SetFolderState(app.FoldersNotKnown)
		code, out := ask("boss", p, "kb")
		if code != onCode || gateSaid(out) != gateSaid(onOut) {
			t.Errorf("%s by the administrator: %d %.150s, with the setting on %d %.150s (%v)", p, code, out, onCode, onOut, e.Target)
		}
	}

	// The second line: with a route's table entry made to read nothing,
	// a person who administers nothing is refused where its library
	// becomes the shared one.
	for _, c := range []struct{ pattern, url string }{
		{"GET /api/kb/tree", "/api/kb/tree?library=kb"},
		{"GET /api/kb/file", "/api/kb/file?library=kb&path=a.txt"},
		{"GET /api/kb/tree", "/api/kb/tree?library=all&path=kb"},
		{"GET /api/search", "/api/search?q=x&library=kb"},
		{"GET /api/kb/details", "/api/kb/details?library=kb&path=a.txt"},
		{"GET /api/kb/stats", "/api/kb/stats"},
		{"GET /api/transfers/browse", "/api/transfers/browse?location=library:kb"},
		{"POST /api/index/sweep", "/api/index/sweep"},
	} {
		was := foldergate.Routes[c.pattern]
		foldergate.Routes[c.pattern] = foldergate.Entry{}
		method, _, _ := strings.Cut(c.pattern, " ")
		body := ""
		if method != "GET" {
			body = "{}"
		}
		code, out := do("ada", method, c.url, body)
		foldergate.Routes[c.pattern] = was
		if code != http.StatusForbidden || !strings.Contains(out, notKnownSays) {
			t.Errorf("%s with the route marked as reading nothing, not known: %d %.200s", c.url, code, out)
		}
	}

	// The index's brief state, which names nothing, answers everyone.
	code, out := do("ada", "GET", "/api/index/status", "")
	var st map[string]any
	json.Unmarshal([]byte(out), &st)
	if code != 200 || st["running"] == nil {
		t.Errorf("the index's state, not known: %d %.200s", code, out)
	}
	// No look for changes runs: null, which the page reads, never true.
	if v, ok := st["scan"]; !ok || v != nil {
		t.Errorf("the index's state's scan, not known: %v (%.200s)", v, out)
	}
	for k := range st {
		switch k {
		case "running", "indexed", "lastSweepAt", "sweepIntervalSec", "scan", "writes": // writes: of what they changed themselves
		default:
			t.Errorf("the index's state shows %s, not known: %.300s", k, out)
		}
	}
	// With no sign-in at all, a request is refused as anyone else's.
	r := httptest.NewRequest("GET", "/api/kb/tree?library=kb", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code == 200 {
		t.Errorf("a request with no person, not known: %d %.200s", w.Code, w.Body)
	}
}

// gateSaid is the gate's refusal in an answer, "" for none.
func gateSaid(out string) string {
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || m["folderPermissions"] != true {
		return ""
	}
	said, _ := m["error"].(string)
	return said
}
