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

// An endpoint's own headers, which are kept as secrets, do not follow a
// redirect to another host either, whatever their name or the protocol:
// not even an Authorization header of its own to a host net/http keeps
// Authorization for (the same name on another port, as a subdomain), nor
// one under a standard name. To the same host they do, and the Studio's
// own headers go everywhere, even one it sends over an endpoint's header of
// the same name (a translated turn's Accept).
func TestARedirectKeepsTheEndpointsHeadersOnItsHost(t *testing.T) {
	tenant := modelkeys.Header{Name: "X-Tenant", Value: "tenant-secret"}
	for _, ep := range []*modelkeys.Endpoint{
		{Auth: "x-api-key", Protocol: "anthropic", Headers: []modelkeys.Header{tenant}},
		{Auth: "api-key", Headers: []modelkeys.Header{tenant}},
		{Auth: "none", Headers: []modelkeys.Header{tenant, {Name: "Authorization", Value: "Bearer tenant-token"}}},
		{Auth: "x-api-key", Protocol: "anthropic", Headers: []modelkeys.Header{{Name: "User-Agent", Value: "tenant-route-token"}, {Name: "anthropic-version", Value: "2099-01-01"}, {Name: "Content-Type", Value: "text/tenant"}}},
		{Auth: "none", Headers: []modelkeys.Header{{Name: "Accept-Language", Value: "tenant-route-token"}, {Name: "Content-Type", Value: "text/tenant"}}},
		{Auth: "x-api-key", Protocol: "anthropic", Headers: []modelkeys.Header{{Name: "Accept", Value: "application/x-tenant-token"}, {Name: "X-Allocation", Value: "tenant-alloc"}}},
	} {
		// Headers the Studio sends over the endpoint's, on every hop.
		overwritten := map[string]bool{"Content-Type": true, "X-Allocation": true, "Accept": IsAnthropic(ep)}
		for _, hop := range []string{"same host", "another port", "another name"} {
			got := make(chan http.Header, 1)
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.ReadAll(r.Body)
				got <- r.Header.Clone()
				streamed(w, "m", "", "pong", nil, 0)
			}))
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/moved/") {
					io.ReadAll(r.Body)
					got <- r.Header.Clone()
					streamed(w, "m", "", "pong", nil, 0)
					return
				}
				to := map[string]string{
					"same host":    "/moved" + r.URL.Path,
					"another port": other.URL + r.URL.Path,
					"another name": strings.Replace(other.URL, "127.0.0.1", "localhost", 1) + r.URL.Path,
				}[hop]
				http.Redirect(w, r, to, http.StatusTemporaryRedirect)
			}))
			c := newTestClient()
			req, _ := http.NewRequestWithContext(t.Context(), "POST", first.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
			req.Header = Headers("secret-key", ep)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Allocation", "alloc-1")
			res, err := c.Do(req, ep)
			if err != nil {
				t.Fatalf("%s, %s: %v", ep.Auth, hop, err)
			}
			io.ReadAll(res.Body)
			res.Body.Close()
			h := <-got
			same := hop == "same host"
			for _, x := range ep.Headers {
				has := h.Get(x.Name) == x.Value
				if has && !same {
					t.Errorf("%s, %s: the endpoint's %s went to another host", ep.Auth, hop, x.Name)
				}
				if !has && same && !overwritten[http.CanonicalHeaderKey(x.Name)] {
					t.Errorf("%s, %s: the endpoint's %s was not sent", ep.Auth, hop, x.Name)
				}
			}
			if ep.Auth != "none" {
				if has := h.Get(ep.Auth) != ""; has != same {
					t.Errorf("%s, %s: the key sent %v", ep.Auth, hop, has)
				}
			}
			if h.Get("Content-Type") != "application/json" || h.Get("X-Allocation") != "alloc-1" || (IsAnthropic(ep) && (h.Get("Anthropic-Version") == "" || h.Get("Accept") != "text/event-stream")) {
				t.Errorf("%s, %s: a header of the Studio's own was dropped: %v", ep.Auth, hop, h)
			}
			first.Close()
			other.Close()
		}
	}
}
