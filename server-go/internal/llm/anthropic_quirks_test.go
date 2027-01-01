package llm

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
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

// A model that refuses an effort above high is asked at the next level
// down, and keeps the levels it takes; one that refuses effort at high goes
// without it.
func TestARefusedEffortStepsDown(t *testing.T) {
	var mu sync.Mutex
	var efforts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Model        string `json:"model"`
			OutputConfig *struct {
				Effort string `json:"effort"`
			} `json:"output_config"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		e := ""
		if b.OutputConfig != nil {
			e = b.OutputConfig.Effort
		}
		mu.Lock()
		efforts = append(efforts, e)
		mu.Unlock()
		switch {
		case b.Model == "claude-sonnet-4-5" && e != "":
			apiError(w, 400, "invalid_request_error", "output_config.effort: Extra inputs are not permitted")
		case b.Model == "claude-opus-4-5" && (e == "xhigh" || e == "max"):
			apiError(w, 400, "invalid_request_error", "output_config.effort: Input should be 'low', 'medium' or 'high'")
		default:
			streamed(w, b.Model, "", "pong", nil, 0)
		}
	}))
	defer srv.Close()
	c := newTestClient()
	ep := &modelkeys.Endpoint{Auth: "x-api-key", Protocol: "anthropic"}
	ask := func(model, effort string) []string {
		t.Helper()
		mu.Lock()
		efforts = nil
		mu.Unlock()
		req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","reasoning_effort":"`+effort+`","messages":[{"role":"user","content":"hi"}]}`))
		req.Header = Headers("key-one", ep)
		res, err := c.Do(req, ep)
		if err != nil {
			t.Fatal(err)
		}
		io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("%s at %s: status %d", model, effort, res.StatusCode)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), efforts...)
	}
	for _, step := range []struct {
		model, effort string
		sent          []string
	}{
		{"claude-opus-4-5", "max", []string{"max", "xhigh", "high"}},
		{"claude-opus-4-5", "low", []string{"low"}},
		{"claude-opus-4-5", "xhigh", []string{"high"}},
		{"claude-opus-4-5", "medium", []string{"medium"}},
		{"claude-opus-5-5", "max", []string{"max"}},
		{"claude-sonnet-4-5", "high", []string{"high", ""}},
		{"claude-sonnet-4-5", "low", []string{""}},
	} {
		if got := ask(step.model, step.effort); !slices.Equal(got, step.sent) {
			t.Errorf("%s at %s: sent %q, want %q", step.model, step.effort, got, step.sent)
		}
	}
}

// A gateway that refuses each thing in turn, effort at every level last of
// all but the cache, still answers once all of it is gone.
func TestARequestRefusedPieceByPieceIsAnsweredWithoutEffort(t *testing.T) {
	var mu sync.Mutex
	var efforts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b struct {
			Model        string          `json:"model"`
			MaxTokens    int             `json:"max_tokens"`
			Temperature  *float64        `json:"temperature"`
			Thinking     json.RawMessage `json:"thinking"`
			OutputConfig *struct {
				Effort string `json:"effort"`
			} `json:"output_config"`
		}
		_ = json.Unmarshal(raw, &b)
		e := ""
		if b.OutputConfig != nil {
			e = b.OutputConfig.Effort
		}
		mu.Lock()
		efforts = append(efforts, e)
		mu.Unlock()
		switch {
		case strings.Contains(string(raw), "EqQBCkYIBxgCKkBstale"):
			apiError(w, 400, "invalid_request_error", "messages.1.content.0: Invalid `signature` in `thinking` block.")
		case b.MaxTokens > 8192:
			apiError(w, 400, "invalid_request_error", "max_tokens: 32000 > 8192, which is the maximum allowed number of output tokens for "+b.Model)
		case b.Temperature != nil:
			apiError(w, 400, "invalid_request_error", "temperature: Extra inputs are not permitted")
		case b.Thinking != nil:
			apiError(w, 400, "invalid_request_error", "thinking: Extra inputs are not permitted")
		case b.OutputConfig != nil:
			apiError(w, 400, "invalid_request_error", "output_config.effort: Extra inputs are not permitted")
		case strings.Contains(string(raw), "cache_control"):
			apiError(w, 400, "invalid_request_error", "cache_control: Extra inputs are not permitted")
		default:
			streamed(w, b.Model, "", "pong", nil, 0)
		}
	}))
	defer srv.Close()
	ep := &modelkeys.Endpoint{Auth: "x-api-key", Protocol: "anthropic"}
	body := `{"model":"claude-gateway-1","max_tokens":32000,"temperature":0.2,"reasoning_effort":"max","messages":[` +
		`{"role":"system","content":"You answer from the knowledge base."},` +
		`{"role":"user","content":"Which stations does the survey cover?"},` +
		`{"role":"assistant","content":"Four.","thinking_blocks":[` + staleThinking + `]},` +
		`{"role":"user","content":"Which four?"}]}`
	req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
	req.Header = Headers("key-one", ep)
	res, err := newTestClient().Do(req, ep)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(res.Body)
	res.Body.Close()
	mu.Lock()
	defer mu.Unlock()
	if res.StatusCode != 200 {
		t.Fatalf("status %d after %d requests with efforts %q: %s", res.StatusCode, len(efforts), efforts, out)
	}
	if want := []string{"max", "max", "max", "max", "max", "xhigh", "high", "", ""}; !slices.Equal(efforts, want) {
		t.Fatalf("efforts sent %q, want %q", efforts, want)
	}
}

// The 1,024 floor is for thinking, which counts against the cap: a request
// sent without thinking, a forced tool or a model that refused thinking,
// keeps the cap it asked for.
func TestTheTokenFloorIsOnlyForThinking(t *testing.T) {
	const tool = `"tools":[{"type":"function","function":{"name":"label","parameters":{"type":"object","properties":{"kind":{"type":"string"}}}}}]`
	forced, err := toAnthropic([]byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"Label: light rain"}],"max_tokens":50,`+tool+`,"tool_choice":"required"}`), anthropicQuirks{})
	if err != nil {
		t.Fatal(err)
	}
	if forced.req.Thinking != nil || forced.req.MaxTokens != 50 {
		t.Errorf("a forced tool goes without thinking and keeps its cap: thinking %v, cap %d", forced.req.Thinking, forced.req.MaxTokens)
	}

	ask := []byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"One word for light rain?"}],"max_tokens":50}`)
	call, err := toAnthropic(ask, anthropicQuirks{})
	if err != nil {
		t.Fatal(err)
	}
	if call.req.Thinking == nil || call.req.MaxTokens != anthropicMinTokens {
		t.Errorf("with thinking a small cap is raised: thinking %v, cap %d", call.req.Thinking, call.req.MaxTokens)
	}
	q := anthropicQuirks{}
	if !call.relax("thinking: Extra inputs are not permitted", &q) {
		t.Fatal("a refused thinking is retried")
	}
	if call.req.Thinking != nil || call.req.MaxTokens != 50 || !q.noThinking {
		t.Errorf("the retry without thinking keeps the cap asked for: thinking %v, cap %d", call.req.Thinking, call.req.MaxTokens)
	}
	if again, _ := toAnthropic(ask, q); again.req.Thinking != nil || again.req.MaxTokens != 50 {
		t.Errorf("later requests to that model keep their cap: thinking %v, cap %d", again.req.Thinking, again.req.MaxTokens)
	}
	if capped, _ := toAnthropic([]byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}],"max_tokens":9000}`), anthropicQuirks{noThinking: true, maxTokens: 4096}); capped.req.MaxTokens != 4096 {
		t.Errorf("the model's ceiling still holds: %d", capped.req.MaxTokens)
	}
}
