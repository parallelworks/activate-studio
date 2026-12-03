package llm

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
)

// A refusal of one caller's own sampling is not remembered as the model's:
// a temperature refused with thinking on leaves thinking on, for that caller
// and for another one with another key.
func TestARefusedTemperatureLeavesThinkingForOthers(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		if temp, ok := b["temperature"].(float64); ok && temp != 1 && b["thinking"] != nil {
			apiError(w, 400, "invalid_request_error", "`temperature` may only be set to 1 when thinking is enabled.")
			return
		}
		streamed(w, "claude-opus-5-5", "", "pong", nil, 0)
	}))
	defer srv.Close()
	c := newTestClient()
	ep := &modelkeys.Endpoint{Auth: "x-api-key", Protocol: "anthropic"}
	send := func(key, body string) {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
		req.Header = Headers(key, ep)
		res, err := c.Do(req, ep)
		if err != nil {
			t.Fatal(err)
		}
		io.ReadAll(res.Body)
		res.Body.Close()
	}
	send("key-one", `{"model":"claude-opus-5-5","temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`)
	if last := bodies[len(bodies)-1]; last["thinking"] == nil || last["temperature"] != nil {
		t.Errorf("the retry dropped thinking or kept the temperature: %v", last)
	}
	send("key-two", `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`)
	if bodies[len(bodies)-1]["thinking"] == nil {
		t.Error("another caller's request went without thinking")
	}
}

// A key sent in x-api-key does not follow a redirect to another host, and a
// 307 resends the Messages request's own body.
func TestARedirectKeepsTheKeyOnItsHost(t *testing.T) {
	for _, code := range []int{302, 307} {
		got := make(chan [2]string, 1)
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			got <- [2]string{r.Header.Get("x-api-key"), string(b)}
			streamed(w, "m", "", "pong", nil, 0)
		}))
		otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, otherURL+r.URL.Path, code)
		}))
		c := newTestClient()
		ep := &modelkeys.Endpoint{Auth: "x-api-key", Protocol: "anthropic"}
		req, _ := http.NewRequest("POST", first.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
		req.Header = Headers("secret-key", ep)
		res, err := c.Do(req, ep)
		if err != nil {
			t.Fatalf("%d: %v", code, err)
		}
		io.ReadAll(res.Body)
		res.Body.Close()
		g := <-got
		if g[0] != "" {
			t.Errorf("%d: x-api-key went to another host", code)
		}
		if code == 307 && !strings.Contains(g[1], `"max_tokens"`) {
			t.Errorf("307: the body resent is not the Messages request: %s", g[1])
		}
		first.Close()
		other.Close()
	}
}
