package chat

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// refusedCall is a call the tool refuses with an error ("Tool error: There
// is no library named nosuch here. ..."), and doneCall one that goes
// through.
var (
	refusedCall = [2]string{"move_kb_files", `{"paths":["notes.md"],"dest":"old","library":"nosuch"}`}
	doneCall    = [2]string{"list_kb_dir", `{"path":""}`}
)

// A call the tool refuses with an error is a failed one, as a call that
// says it failed is: its row in a running chat is red (the result event's
// error), the part stored for a chat opened again says error, and the
// call that went through beside it does not. Before, the refusal's row was
// green.
func TestAToolErrorIsAFailedCall(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	os.WriteFile(filepath.Join(kb, "notes.md"), []byte("# Notes\n"), 0o644)
	gw := &fakeGateway{}
	gs := httptest.NewServer(gw)
	t.Cleanup(gs.Close)
	env := map[string]string{"PW_GATEWAY_URL": gs.URL + "/v1", "HOME": dir, "INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"),
		"GUFI_BIN": filepath.Join(dir, "no-gufi"), "PW_CLI": filepath.Join(dir, "no-pw"), "STUDIO_NODE": "off", "PW_API_KEY": "k", "AI_ENABLED": "1"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	prevR := kbpkg.LibraryResolver
	t.Cleanup(func() { kbpkg.LibraryResolver = prevR })
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	m.setAccess(&Access{GatewayBase: gs.URL + "/v1", DeploymentKey: "k"})

	out, _ := m.executeInGo(httptest.NewRequest("POST", "/api/chat/stream", nil), refusedCall[0], refusedCall[1], ToolCtx{})
	if out == nil || !strings.HasPrefix(out.Result, "Tool error: ") || !out.Failed {
		t.Fatalf("the refusal: %+v", out)
	}

	title := "a chat"
	conv := m.Conv.Create(&title, "").ID
	gw.load([]reply{callsEach(refusedCall, doneCall), text("Done.")})
	body := message(conv, "Move the notes", nil)
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	sse := w.Body.String()
	if w.Code != 200 || !strings.Contains(sse, "Done.") {
		t.Fatalf("%d %s", w.Code, sse)
	}
	if !strings.Contains(sse, `"phase":"result","id":"ca","name":"move_kb_files","summary":"There is no library named nosuch here.`) || !regexp.MustCompile(`"id":"ca","name":"move_kb_files","summary":"[^"]*","error":true`).MatchString(sse) {
		t.Errorf("the refusal's row is not failed in the tool's words while the reply streams: %s", sse)
	}
	if !strings.Contains(sse, `"phase":"result","id":"cb","name":"list_kb_dir"`) || strings.Contains(sse, `"id":"cb","name":"list_kb_dir","summary":"error"`) {
		t.Errorf("the call that went through: %s", sse)
	}
	c := m.Conv.Get(conv)
	if c == nil {
		t.Fatalf("no conversation")
	}
	reply := replyIn(c.Messages, body["userMessageId"].(string))
	if reply == nil {
		t.Fatalf("no reply stored")
	}
	status := map[string]string{}
	said := map[string]string{}
	for _, p := range reply.Parts {
		if p.Kind == "tool_call" {
			status[p.ID] = p.Status
			if p.Result != nil {
				said[p.ID] = *p.Result
			}
		}
	}
	if status["ca"] != "error" || status["cb"] != "ok" {
		t.Errorf("stored: %v", status)
	}
	if !strings.HasPrefix(said["ca"], "There is no library named nosuch here.") || strings.Contains(said["ca"], "\n") {
		t.Errorf("the refusal's stored row does not say the tool's first line: %q", said["ca"])
	}
}

// piko's call of the same tool, through the Studio's MCP server, is an
// error to piko (isError), so its row is red there too; one that goes
// through is not.
func TestPikoGetsAToolErrorAsAnError(t *testing.T) {
	m := bridgeStudio(t)
	os.WriteFile(filepath.Join(m.A.Cfg.KBRoot, "notes.md"), []byte("# Notes\n"), 0o644)
	c := m.Conv.Create(nil, "bob")
	tok, err := m.issueChatToken(bobProxy, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	call := func(cl [2]string) map[string]any {
		t.Helper()
		_, out := mcpAs(t, m, bobProxy, map[string]string{"Authorization": "Bearer " + tok},
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+cl[0]+`","arguments":`+cl[1]+`}}`)
		res, _ := out["result"].(map[string]any)
		if res == nil {
			t.Fatalf("%s: %v", cl[0], out)
		}
		return res
	}
	if res := call(refusedCall); res["isError"] != true || !strings.Contains(asText(res), "Tool error: ") {
		t.Errorf("the refusal: %v", res)
	}
	if res := call(doneCall); res["isError"] != false {
		t.Errorf("the call that went through: %v", res)
	}
}

func asText(res map[string]any) string {
	b, _ := json.Marshal(res["content"])
	return string(b)
}

// A piko row whose result begins "Tool error:", as the Studio's tools
// answered before its MCP server marked them isError, is failed while the
// reply streams and when the history is read again.
func TestAPikoToolErrorResultIsFailed(t *testing.T) {
	for _, s := range []string{"Error: no such file", "Tool error: ext is read only here."} {
		if !failedResult(s) {
			t.Errorf("%q is not failed", s)
		}
	}
	for _, s := range []string{"Moved a.md to old/a.md", "error", "1 entries"} {
		if failedResult(s) {
			t.Errorf("%q is failed", s)
		}
	}
}
