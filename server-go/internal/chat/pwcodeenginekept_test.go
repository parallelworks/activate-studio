//go:build !windows

package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
)

// switchNew is the new chat's switch as the Studio's own page sends it.
func switchNew(t *testing.T, base, engine string) (int, map[string]any) {
	t.Helper()
	code, out, _ := sendFrom(t, "PUT", base+"/api/chat/engine", `{"engine":"`+engine+`"}`, base)
	return code, out
}

// sendFrom is send with the Origin a page of origin gives.
func sendFrom(t *testing.T, method, u, body, origin string) (int, map[string]any, error) {
	t.Helper()
	req := mustReq(t, method, u, body)
	req.Header.Set("Origin", origin)
	return doReq(t, req)
}

func mustReq(t *testing.T, method, u, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, u, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

func doReq(t *testing.T, req *http.Request) (int, map[string]any, error) {
	t.Helper()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	b, _ := io.ReadAll(res.Body)
	json.Unmarshal(b, &out)
	return res.StatusCode, out, nil
}

// On a Studio of one the engine last chosen is the Studio's: another
// browser, or the app window, starts its new chats with it, whatever the
// browser itself last chose.
func TestTheEngineChosenInOneWindowIsWhereANewChatStartsInAnother(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	if out := get(t, base+"/api/chat/engine"); out["default"] != engineStudio {
		t.Fatalf("with nothing chosen a new chat starts with %v, want studio", out["default"])
	}
	if code, out := switchNew(t, base, enginePWCode); code != 200 || out["kept"] != true {
		t.Fatalf("the new chat's switch: %d %v", code, out)
	}
	// Another browser sends no choice of its own; one from before sends
	// the one it kept.
	for _, q := range []string{"", "?last=studio"} {
		if out := get(t, base+"/api/chat/engine"+q); out["default"] != enginePWCode || out["current"] != enginePWCode {
			t.Errorf("engine%s: a new chat starts with %v (%v), want pwcode", q, out["default"], out["current"])
		}
	}
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"model": "m", "newChatEngine": "studio"}))
	if got := conversationEngine(m.Conv.Get(c.ID)); got != enginePWCode {
		t.Errorf("a new chat from another browser was answered by %q, want pwcode", got)
	}
	// A chat's own switch is a choice too.
	if code, _, _ := send(t, "PUT", base+"/api/chat/conversations/"+c.ID+"/engine", `{"engine":"studio"}`); code != 200 {
		t.Fatalf("the chat's switch: %d", code)
	}
	if out := get(t, base+"/api/chat/engine?last=pwcode"); out["default"] != engineStudio {
		t.Errorf("after the chat's switch to studio a new chat starts with %v", out["default"])
	}
	b, err := os.ReadFile(filepath.Join(m.A.Cfg.IndexBase, "chat-engine.json"))
	if err != nil || !strings.Contains(string(b), `"studio"`) {
		t.Errorf("the choice is not kept in the index folder: %q %v", b, err)
	}
}

// A kept piko, where piko is gone, is taken as the browser's choice of
// piko is today, and is still kept once piko is back.
func TestAKeptPikoFallsBackAsTodayWhilePikoIsGoneAndStaysKept(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	pk := pikoinstall.Of(m.A)
	here := pk.FindPW
	gone := func() string { return "" }
	pk.FindPW = gone
	today := get(t, base+"/api/chat/engine?last=pwcode")
	pk.FindPW = here
	if code, out := switchNew(t, base, enginePWCode); code != 200 {
		t.Fatalf("the new chat's switch: %d %v", code, out)
	}
	pk.FindPW = gone
	kept := get(t, base+"/api/chat/engine")
	for _, k := range []string{"default", "current", "pwcode", "reason"} {
		if kept[k] != today[k] {
			t.Errorf("piko gone, %s: kept piko gives %v, the browser's piko %v", k, kept[k], today[k])
		}
	}
	pk.FindPW = here
	if out := get(t, base+"/api/chat/engine"); out["default"] != enginePWCode {
		t.Errorf("piko back: a new chat starts with %v, want the kept pwcode", out["default"])
	}
}

// The new chat's switch is taken from the Studio's own pages only, and
// only for an engine this Studio offers.
func TestTheNewChatSwitchIsTheStudiosPagesAndItsEnginesOnly(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	if code, _, _ := sendFrom(t, "PUT", base+"/api/chat/engine", `{"engine":"pwcode"}`, "https://elsewhere.example"); code != 403 {
		t.Errorf("from another site: %d, want 403", code)
	}
	req := mustReq(t, "PUT", base+"/api/chat/engine", `{"engine":"pwcode"}`)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if code, _, _ := doReq(t, req); code != 403 {
		t.Errorf("a cross-site request: %d, want 403", code)
	}
	for _, bad := range []string{"", "gpt", "no-such-harness"} {
		if code, _ := switchNew(t, base, bad); code != 400 {
			t.Errorf("engine %q: %d, want 400", bad, code)
		}
	}
	pikoinstall.Of(m.A).FindPW = func() string { return "" }
	if code, _ := switchNew(t, base, enginePWCode); code != 409 {
		t.Errorf("piko where it cannot answer: %d, want 409", code)
	}
	if _, err := os.Stat(filepath.Join(m.A.Cfg.IndexBase, "chat-engine.json")); err == nil {
		t.Error("a refused switch was kept")
	}
}

// A shared Studio keeps none: each person's browser says theirs.
func TestASharedStudioKeepsEachPersonsChoiceInTheirBrowser(t *testing.T) {
	m, srv, _, _ := newTestModule(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks"})
	do := asWho(t, srv)
	// Nothing is checked there, so nothing fails that did not before: not
	// piko, which does not answer on this Studio, nor an engine unknown.
	for _, engine := range []string{"studio", "pwcode", "gpt"} {
		if code, body := do("ada", "PUT", "/api/chat/engine", `{"engine":"`+engine+`"}`); code != 200 || !strings.Contains(body, `"kept":false`) {
			t.Errorf("a person's switch to %s on a shared Studio: %d %s", engine, code, body)
		}
	}
	if _, err := os.Stat(filepath.Join(m.A.Cfg.IndexBase, "chat-engine.json")); err == nil {
		t.Error("a shared Studio kept an engine for everyone")
	}
}
