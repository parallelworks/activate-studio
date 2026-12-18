package llm

import (
	"context"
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

// gatewayStandIn answers each request with the next queued answer, or a
// healthy stream, and keeps what it was asked.
type gatewayStandIn struct {
	mu      sync.Mutex
	answers []struct {
		status int
		text   string
	}
	paths  []string
	bodies []map[string]any
}

func (g *gatewayStandIn) queue(status int, text string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answers = append(g.answers, struct {
		status int
		text   string
	}{status, text})
}

func (g *gatewayStandIn) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answers, g.paths, g.bodies = nil, nil, nil
}

func (g *gatewayStandIn) calls() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.paths)
}

func (g *gatewayStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var body map[string]any
	json.Unmarshal(b, &body)
	g.mu.Lock()
	g.paths = append(g.paths, r.URL.Path)
	g.bodies = append(g.bodies, body)
	status, text := 200, "data: {\"choices\":[{\"delta\":{\"content\":\"pong\"}}]}\n\ndata: [DONE]\n"
	if len(g.answers) > 0 {
		status, text = g.answers[0].status, g.answers[0].text
		g.answers = g.answers[1:]
	}
	g.mu.Unlock()
	w.WriteHeader(status)
	io.WriteString(w, text)
}

func probeClient(t *testing.T) (*Client, *gatewayStandIn, string) {
	g := &gatewayStandIn{}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	base := srv.URL + "/api/openai/v1"
	return New(func() string { return base }, func() string { return "deployment-key" }), g, srv.URL
}

func TestProviderProbes(t *testing.T) {
	c, g, _ := probeClient(t)
	ctx := context.Background()
	fresh := func() { g.reset(); c.InvalidateProbes() }

	// The probe streams, and a locked key read through the streaming path is a locked verdict.
	fresh()
	g.queue(400, `{"error":{"message":"API key locked - visit the unlock URL to re-enable your key","type":"error"}}`)
	v := c.ProbeProvider(ctx, "me:genaimil", "me:genaimil/gemini", "k1")
	if g.bodies[0]["stream"] != true {
		t.Error("stream:true is the path the gateway does not mask")
	}
	if _, capped := g.bodies[0]["max_tokens"]; capped {
		t.Error("no token cap: some families reject every spelling of one")
	}
	if v.OK || v.Kind != "locked" {
		t.Errorf("locked key: %+v", v)
	}

	// An unlock url in the body is carried on the verdict.
	fresh()
	g.queue(401, `{"error":{"type":"unauthorized","message":"API key locked","unlock_url":"https://provider.test/unlock/abc"}}`)
	if v := c.ProbeProvider(ctx, "me:genaimil", "me:genaimil/gemini", "k2"); v.UnlockURL == nil || *v.UnlockURL != "https://provider.test/unlock/abc" {
		t.Errorf("unlock url: %+v", v)
	}

	// A masked generic failure counts only when it happens twice, then reads as unavailable.
	const masked = `{"error":{"message":"An error occurred while generating the response","type":"error"}}`
	fresh()
	g.queue(400, masked)
	g.queue(400, masked)
	if v := c.ProbeProvider(ctx, "me:genaimil", "me:genaimil/gemini", "k3"); g.calls() != 2 || v.OK || v.Kind != "unavailable" {
		t.Errorf("masked twice: %d calls, %+v", g.calls(), v)
	}
	fresh()
	g.queue(400, masked)
	if v := c.ProbeProvider(ctx, "me:genaimil", "me:genaimil/gemini", "k4"); !v.OK {
		t.Errorf("one masked failure followed by success is not a verdict: %+v", v)
	}

	// A healthy provider is ok, cached, and probed again only after invalidation.
	fresh()
	a := c.ProbeProvider(ctx, "me:genaimil", "me:genaimil/gemini", "k5")
	b := c.ProbeProvider(ctx, "me:genaimil", "me:genaimil/gemini", "k5")
	if !a.OK || !b.OK || g.calls() != 1 {
		t.Errorf("healthy: %v %v, %d calls", a.OK, b.OK, g.calls())
	}
	c.InvalidateProbes()
	c.ProbeProvider(ctx, "me:genaimil", "me:genaimil/gemini", "k5")
	if g.calls() != 2 {
		t.Errorf("after invalidation: %d calls", g.calls())
	}

	// A provider that rejects the token-cap parameter is up, not unavailable.
	fresh()
	g.queue(400, `{"error":{"message":"{\"detail\":\"Unsupported parameter: max_output_tokens\"}","type":"error"}}`)
	if v := c.ProbeProvider(ctx, "me:vega", "me:vega/model-a", "k7"); !v.OK || v.Kind != "" || g.calls() != 1 {
		t.Errorf("parameter complaint: %+v, %d calls", v, g.calls())
	}
}

func TestHealthExplainsARefusal(t *testing.T) {
	c, g, origin := probeClient(t)
	ctx := context.Background()
	g.queue(401, `{"error":{"message":"API key locked","unlock_url":"https://provider.test/unlock/xyz"}}`)
	locked := c.Health(ctx, "k6", origin+"/v1", false, nil)
	if locked.Status != "auth" || locked.UnlockURL == nil || *locked.UnlockURL != "https://provider.test/unlock/xyz" || locked.Message == nil || !strings.Contains(*locked.Message, "locked") {
		t.Errorf("locked: %+v", locked)
	}
	g.queue(401, "Unauthorized")
	plain := c.Health(ctx, "k7", "", false, nil)
	if plain.Status != "auth" || plain.Message == nil || !strings.Contains(*plain.Message, "24 hours") || !strings.Contains(*plain.Message, "does not expire") {
		t.Errorf("plain 401: %+v", plain)
	}
	g.queue(200, `{"data":[{"id":"a"},{"id":"b"}]}`)
	if ok := c.Health(ctx, "k8", "", false, nil); ok.Status != "ok" || ok.Models != 2 {
		t.Errorf("ok: %+v", ok)
	}
	if UnlockURL("none") != nil {
		t.Error("an unlock url in none")
	}
}

func TestProviderReason(t *testing.T) {
	const want = "Requested model is not available and no compliant same-model variant was found."
	for _, body := range []string{
		`{"error":{"message":"received error while streaming: {\"message\": \"Requested model is not available and no compliant same-model variant was found.\", \"type\": \"invalid_request_error\"}","type":"error"}}`,
		// Exactly what the banner showed: the outer message cut at 200 characters.
		`{"error":{"message":"received error while streaming: {\"message\": \"Requested model is not available and no compliant same-model variant was found.\", \"type\": \"invalid_reque`,
	} {
		if got := ProviderReason(body); got != want {
			t.Errorf("ProviderReason(%.60s...) = %q", body, got)
		}
	}
	if got := ProviderReason("plain text"); got != "plain text" {
		t.Errorf("plain text: %q", got)
	}
}

// GitHub Models lists its catalog apart from its inference endpoint, as a plain array.
func TestGitHubModelsCatalog(t *testing.T) {
	if got := ModelsURL("https://models.github.ai/inference"); got != "https://models.github.ai/catalog/models" {
		t.Errorf("GitHub Models: %s", got)
	}
	if got := ModelsURL("http://127.0.0.1:11434/v1"); got != "http://127.0.0.1:11434/v1/models" {
		t.Errorf("a local server: %s", got)
	}
	var ids []string
	for _, o := range ListingItems([]byte(`[{"id":"openai/gpt-4.1","name":"GPT-4.1"},{"id":"meta/llama-3.3-70b-instruct"}]`)) {
		ids = append(ids, ObjString(o, "id"))
	}
	if !slices.Equal(ids, []string{"openai/gpt-4.1", "meta/llama-3.3-70b-instruct"}) {
		t.Errorf("ids %q", ids)
	}
}

func TestEndpointHeadersAndQuery(t *testing.T) {
	flat := func(h http.Header) string {
		var kv []string
		for k, v := range h {
			kv = append(kv, k+"="+strings.Join(v, ","))
		}
		slices.Sort(kv)
		return strings.Join(kv, " ")
	}
	for _, c := range []struct {
		ep   *modelkeys.Endpoint
		want string
	}{
		{nil, "Authorization=Bearer k"},
		{&modelkeys.Endpoint{Auth: "api-key", Headers: []modelkeys.Header{{Name: "X-T", Value: "t"}}}, "Api-Key=k X-T=t"},
		{&modelkeys.Endpoint{Auth: "x-api-key"}, "X-Api-Key=k"},
		{&modelkeys.Endpoint{Auth: "none"}, ""},
	} {
		if got := flat(Headers("k", c.ep)); got != c.want {
			t.Errorf("Headers(%+v) = %q, want %q", c.ep, got, c.want)
		}
	}
	for _, c := range [][3]string{
		{"https://p.example.org/v1/models", "api-version=1", "https://p.example.org/v1/models?api-version=1"},
		{"https://p.example.org/catalog?x=1", "y=2", "https://p.example.org/catalog?x=1&y=2"},
	} {
		if got := WithQuery(c[0], &modelkeys.Endpoint{Query: c[1]}); got != c[2] {
			t.Errorf("WithQuery(%s) = %s", c[0], got)
		}
	}
	if got := WithQuery("https://p.example.org/v1/models", nil); got != "https://p.example.org/v1/models" {
		t.Errorf("WithQuery without options: %s", got)
	}
}

// A 404 names the URL tried and what to do, and never says to add /v1 to a
// URL that has it.
func TestNotFoundMessage(t *testing.T) {
	const at = "https://portal.example.org"
	if got := NotFoundMessage(at+"/api/openai/v1/models", at+"/api/openai/v1"); got != at+"/api/openai/v1/models does not exist (404), so portal.example.org is not an ACTIVATE platform. For a site AI portal or another OpenAI-compatible service, use OpenAI-compatible endpoint with the service's base URL." {
		t.Errorf("not a platform: %s", got)
	}
	v1 := NotFoundMessage(at+"/v1/models", at+"/v1")
	if !strings.HasPrefix(v1, at+"/v1/models does not exist (404). If "+at+"/v1 is the right address, the endpoint does not list its models: type their names under Advanced") || strings.Contains(v1, "ends in") {
		t.Errorf("a /v1 base: %s", v1)
	}
	if got := NotFoundMessage(at+"/v1/chat/completions/models", at+"/v1/chat/completions"); got != at+"/v1/chat/completions/models does not exist (404). The base URL ends before /chat/completions: try "+at+"/v1." {
		t.Errorf("a completions URL: %s", got)
	}
	if got := NotFoundMessage(at+"/models", at); got != at+"/models does not exist (404). An OpenAI-compatible base URL usually ends in a version, such as "+at+"/v1." {
		t.Errorf("no version: %s", got)
	}
}
