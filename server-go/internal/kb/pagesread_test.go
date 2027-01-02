package kb

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// pagesStub stands in for the reader of remaining pages, noting what it
// was asked and about which files.
type pagesStub struct {
	asked, stopped, looked []string
	off                    string
}

func (p *pagesStub) Has(library string) bool   { return library != "elsewhere" }
func (p *pagesStub) Off(library string) string { return p.off }
func (p *pagesStub) Ask(library, rel string, o PagesAsk) error {
	failed := o.Failed
	if !failed {
		rel += " (without the failed pages)"
	}
	p.asked = append(p.asked, rel)
	return nil
}
func (p *pagesStub) Stop(library, rel string) bool { p.stopped = append(p.stopped, rel); return true }
func (p *pagesStub) NotedIn(chat, by string) int {
	if chat == "c1" && (by == "u1" || by == "local") {
		return 2
	}
	return 0
}

func (p *pagesStub) State(library, rel string) PagesState {
	p.looked = append(p.looked, rel)
	return PagesState{Ahead: 2, SecondsPerPage: 1.5}
}

// The route of the remaining pages: a file the person may open, with its
// state and how many pages a press would read; a press and Stop only with
// the right to have the library indexed; nothing of a file that is not
// there, or that has nothing left to read.
func TestTheRouteOfTheRemainingPages(t *testing.T) {
	m, roots := previewModule(t, false)
	stamp := StampPrefix + "10 1 1 " + strings.Repeat("b", 64) + " -->"
	put := func(name, record string) {
		os.MkdirAll(roots.KBRoot, 0o755)
		os.WriteFile(filepath.Join(roots.KBRoot, name), []byte("%PDF-1.4\n"), 0o644)
		p := filepath.Join(m.Roots.ExtractCache(), ExtractRel(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(stamp+" "+record+"\nwords\n"), 0o644)
	}
	put("long.pdf", "<!-- studio pages 40, not read: f7 p31-38 x39-40 -->")
	put("full.pdf", "<!-- studio pages 40, not read: x31-40 -->")
	stub := &pagesStub{}
	oldReader, oldMay := PagesReader, MayIndex
	t.Cleanup(func() { PagesReader, MayIndex = oldReader, oldMay })
	PagesReader = stub
	may, why := true, ""
	MayIndex = func(*http.Request, Library) (bool, string) { return may, why }
	call := func(method, target, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		apierr.Handler(m.A.Log, m.pagesRead).ServeHTTP(w, r)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, out := call("GET", "/api/pages/read?path=long.pdf", "")
	if code != 200 || out["may"] != true || out["readable"] != float64(9) || out["state"].(map[string]any)["ahead"] != float64(2) {
		t.Fatalf("GET: %d %v", code, out)
	}
	if code, _ := call("POST", "/api/pages/read", `{"path":"long.pdf","failed":true}`); code != 200 || len(stub.asked) != 1 || stub.asked[0] != "long.pdf" {
		t.Errorf("POST: %d %q", code, stub.asked)
	}
	if code, _ := call("DELETE", "/api/pages/read?path=long.pdf", ""); code != 200 || len(stub.stopped) != 1 {
		t.Errorf("DELETE: %d %q", code, stub.stopped)
	}
	// Another way to write the same path is the same file, one ask.
	for _, p := range []string{"x/../long.pdf", "./long.pdf", "/long.pdf"} {
		if code, _ := call("POST", "/api/pages/read", `{"path":"`+p+`","failed":true}`); code != 200 || stub.asked[len(stub.asked)-1] != "long.pdf" {
			t.Errorf("POST %s: %d %q", p, code, stub.asked)
		}
	}
	stub.asked = stub.asked[:1]
	// OCR off, or no tesseract: said in GET, and the press refused with it.
	stub.off = "This library does not read scanned pages."
	if code, out := call("GET", "/api/pages/read?path=long.pdf", ""); code != 200 || out["off"] != stub.off {
		t.Errorf("GET off: %d %v", code, out)
	}
	if code, out := call("POST", "/api/pages/read", `{"path":"long.pdf"}`); code != 409 || out["error"] != stub.off || len(stub.asked) != 1 {
		t.Errorf("POST off: %d %v", code, out)
	}
	if ok := PressHere(httptest.NewRequest("GET", "/", nil), "kb", true); ok {
		t.Error("the press offered with OCR off")
	}
	stub.off = ""
	if ok := PressHere(httptest.NewRequest("GET", "/", nil), "kb", true); !ok {
		t.Error("the press not offered")
	}
	// Only the text limit's pages are left: nothing to read.
	if code, out := call("GET", "/api/pages/read?path=full.pdf", ""); code != 200 || out["readable"] != float64(0) {
		t.Errorf("GET full: %d %v", code, out)
	}
	if code, _ := call("POST", "/api/pages/read", `{"path":"full.pdf"}`); code != 409 || len(stub.asked) != 1 {
		t.Errorf("POST full: %d %q", code, stub.asked)
	}

	// Without the right to have the library indexed: the state and why,
	// and no press or Stop.
	may, why = false, "Only an administrator can have this library indexed."
	if PressHere(httptest.NewRequest("GET", "/", nil), "kb", true) {
		t.Error("the press offered to one who may not")
	}
	if code, out := call("GET", "/api/pages/read?path=long.pdf", ""); code != 200 || out["may"] != false || out["mayWhy"] != why {
		t.Errorf("GET without the right: %d %v", code, out)
	}
	if code, out := call("POST", "/api/pages/read", `{"path":"long.pdf"}`); code != 403 || !strings.Contains(out["error"].(string), "administrator") || len(stub.asked) != 1 {
		t.Errorf("POST without the right: %d %v", code, out)
	}
	if code, _ := call("DELETE", "/api/pages/read?path=long.pdf", ""); code != 403 || len(stub.stopped) != 1 {
		t.Errorf("DELETE without the right: %d", code)
	}

	// A file that is not there, or outside the library: nothing is said
	// of it, and the reader is not asked about it.
	looked := len(stub.looked)
	for _, p := range []string{"gone.pdf", "../long.pdf"} {
		if code, out := call("GET", "/api/pages/read?path="+p, ""); code < 400 || out["state"] != nil {
			t.Errorf("GET %s: %d %v", p, code, out)
		}
	}
	if len(stub.looked) != looked {
		t.Errorf("the reader was asked about %q", stub.looked[looked:])
	}

	// The library's folder itself is not a file of it.
	if code, _ := call("GET", "/api/pages/read?path=.", ""); code != 400 {
		t.Errorf("GET the folder itself: %d", code)
	}

}

// A chat's number of notes, for the person who asked, as the chat names
// them ("local" with sign-in off); another's chat, none, or nobody signed
// in, the same answer, with nothing else.
func TestTheNotesOfAChat(t *testing.T) {
	old := PagesReader
	t.Cleanup(func() { PagesReader = old })
	PagesReader = &pagesStub{}
	noted := func(m *Module, chat string, u *auth.User) string {
		r := httptest.NewRequest("GET", "/api/pages/read?chat="+chat, nil)
		if u != nil {
			r = auth.WithUser(r, u)
		}
		w := httptest.NewRecorder()
		apierr.Handler(m.A.Log, m.pagesRead).ServeHTTP(w, r)
		return fmt.Sprint(w.Code, " ", strings.TrimSpace(w.Body.String()))
	}
	single, _ := previewModule(t, false)
	signIn, _ := previewModule(t, true)
	if got := noted(single, "c1", nil); got != `200 {"noted":2}` {
		t.Errorf("sign-in off: %s", got)
	}
	if got := noted(signIn, "c1", &auth.User{ID: "u1"}); got != `200 {"noted":2}` {
		t.Errorf("the person's chat: %s", got)
	}
	none := noted(signIn, "nope", &auth.User{ID: "u1"})
	for _, got := range []string{noted(signIn, "c1", &auth.User{ID: "u2"}), noted(signIn, "c1", nil), noted(single, "nope", nil), none} {
		if got != `200 {"noted":0}` || got != none {
			t.Errorf("not this person's: %s", got)
		}
	}
}
