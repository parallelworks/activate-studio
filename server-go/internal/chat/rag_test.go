package chat

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestRAGContextSplice checks the studio-rag request with retrieval found:
// the context block after the client's leading system messages, the call
// log's retrieval, and a failed retrieval passed through or refused.
func TestRAGContextSplice(t *testing.T) {
	m, ts, gw, _ := newTestModule(t, nil)
	srv := ts.URL
	m.rag.retrieve = func(r *http.Request, q string, topK float64, tags []string) (bool, *ragContext, error) {
		if q != "the agenda?" || topK != 4 || strings.Join(tags, "|") != "a|b" {
			t.Errorf("retrieve(%q, %v, %q)", q, topK, tags)
		}
		return true, &ragContext{Text: "[1] notes/a.md\nAgenda.", Terms: []string{"agenda"}, Blocks: 1, Chars: 7}, nil
	}
	gw.load([]reply{{whole: true, body: map[string]any{"ok": true}}})
	body := `{"model":"m1","messages":[{"role":"system","content":"s1"},{"role":"system","content":"s2"},{"role":"user","content":"the agenda?"}]}`
	req, _ := http.NewRequest("POST", srv+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer k")
	req.Header.Set("X-RAG-Top-K", "4")
	req.Header.Set("X-RAG-Tags", "a,b")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	var sent struct {
		Messages []struct{ Role, Content string }
	}
	json.Unmarshal(gw.requests[0], &sent)
	if len(sent.Messages) != 4 || sent.Messages[2].Role != "system" || !strings.HasPrefix(sent.Messages[2].Content, "Context blocks retrieved") ||
		!strings.HasSuffix(sent.Messages[2].Content, "\n\n[1] notes/a.md\nAgenda.") || sent.Messages[3].Content != "the agenda?" {
		t.Fatalf("sent %s", gw.requests[0])
	}
	if c := m.rag.calls[0]; c.Retrieval == nil || c.Retrieval.Blocks != 1 || c.Detail != nil || c.Status != "ok" {
		t.Fatalf("logged %+v", c)
	}

	m.rag.retrieve = func(*http.Request, string, float64, []string) (bool, *ragContext, error) {
		return false, nil, io.ErrUnexpectedEOF
	}
	post := func() *http.Response {
		req, _ := http.NewRequest("POST", srv+"/v1/chat/completions", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer k")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	gw.load([]reply{{whole: true, body: map[string]any{"ok": true}}})
	post().Body.Close()
	if d := m.rag.calls[0].Detail; d == nil || *d != "retrieval failed; passed through without context" {
		t.Fatalf("fail-open detail %v", d)
	}
	m.rag.failOpen = false
	res = post()
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 502 || string(b) != `{"error":{"message":"retrieval failed: unexpected EOF"}}` {
		t.Fatalf("fail-closed %d %s", res.StatusCode, b)
	}
}

// TestMCPOtherBearer checks /api/mcp with a bearer that is not a chat
// token: the task board is retired, so it lists the corpus tools only and
// a board tool is unknown.
func TestMCPOtherBearer(t *testing.T) {
	_, ts, _, _ := newTestModule(t, nil)
	rpc := func(bearer, body string) (int, string) {
		req, _ := http.NewRequest("POST", ts.URL+"/api/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if st, b := rpc("task-1", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); st != 200 || strings.Contains(b, "board_") || !strings.Contains(b, `"name":"search_kb"`) {
		t.Errorf("list %d %s", st, b)
	}
	if _, b := rpc("task-1", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"board_post","arguments":{"body":"hi"}}}`); !strings.Contains(b, "unknown tool") && !strings.Contains(b, `"error"`) {
		t.Errorf("board_post %s", b)
	}
}

// studio-voice is the agent answering aloud; it keeps a model named after it.
func TestVoiceModel(t *testing.T) {
	m := commandsModule(t)
	if v := m.resolveModel("studio-voice"); v.Mode != "agent" || !v.Voice {
		t.Errorf("studio-voice: %+v", v)
	}
	if v := m.resolveModel("studio-voice/me:provider/model-x"); v.Underlying != "me:provider/model-x" || !v.Voice {
		t.Errorf("studio-voice with a model: %+v", v)
	}
	if v := m.resolveModel("studio-agent"); v.Voice {
		t.Errorf("studio-agent: %+v", v)
	}
	for _, want := range []string{"one or two short sentences", "No markdown"} {
		if !strings.Contains(VoiceStyle, want) {
			t.Errorf("VoiceStyle lacks %q", want)
		}
	}
}
