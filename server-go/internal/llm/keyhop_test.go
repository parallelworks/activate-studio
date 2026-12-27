package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
)

// TestWhereAnEndpointsKeyGoesOn: each hop from an endpoint's address, as
// keepKeyOnHost decides it, for a key in x-api-key, an endpoint's own
// header, and a key the Studio sends as a bearer, which net/http's own
// rule decides but from TLS to a plain address.
func TestWhereAnEndpointsKeyGoesOn(t *testing.T) {
	tenant := modelkeys.Header{Name: "X-Tenant", Value: "tenant-secret"}
	keyed := &modelkeys.Endpoint{Auth: "x-api-key", Headers: []modelkeys.Header{tenant}}
	bearer := &modelkeys.Endpoint{Auth: "bearer"}
	for _, c := range []struct {
		from, to    string
		key, bearer bool // whether the x-api-key and tenant header, and the bearer, go on
	}{
		{"https://m.example/v1/chat", "https://m.example/v2/chat", true, true},
		{"https://m.example/v1/chat", "https://m.example:443/v1/chat", true, true},
		{"http://m.example/v1/chat", "http://m.example:80/v1/chat", true, true},
		{"https://m.example/v1/chat", "https://M.EXAMPLE/v1/chat", true, true},
		{"http://m.example/v1/chat", "https://m.example/v1/chat", true, true},
		{"https://[2001:db8::1]:8443/v1", "https://[2001:db8::1]:8443/v2", true, true},
		// A bearer to a subdomain or another port over TLS is net/http's to
		// decide, as before: it keeps it for those.
		{"https://m.example/v1/chat", "https://api.m.example/v1/chat", false, true},
		{"https://m.example/v1/chat", "https://m.example:8443/v1/chat", false, true},
		{"http://m.example:8080/v1/chat", "https://m.example/v1/chat", false, true},
		{"https://[2001:db8::1]:8443/v1", "https://[2001:db8::1]:9443/v1", false, true},
		// From TLS to a plain address, nothing goes on.
		{"https://m.example/v1/chat", "http://m.example/v1/chat", false, false},
		{"https://m.example/v1/chat", "http://m.example:443/v1/chat", false, false},
		{"https://m.example/v1/chat", "http://api.m.example/v1/chat", false, false},
	} {
		for _, ep := range []*modelkeys.Endpoint{keyed, bearer} {
			ctx := context.WithValue(context.Background(), endpointKey{}, ep)
			first, _ := http.NewRequestWithContext(ctx, "POST", c.from, nil)
			first.Header = Headers("secret-key", ep)
			first.Header.Set("Content-Type", "application/json")
			next, _ := http.NewRequestWithContext(ctx, "POST", c.to, nil)
			next.Header = first.Header.Clone()
			if err := keepKeyOnHost(next, []*http.Request{first}); err != nil {
				t.Fatal(err)
			}
			if ep == keyed {
				if got := next.Header.Get("x-api-key") != ""; got != c.key {
					t.Errorf("%s -> %s: x-api-key went on %v, want %v", c.from, c.to, got, c.key)
				}
				if got := next.Header.Get("X-Tenant") != ""; got != c.key {
					t.Errorf("%s -> %s: the endpoint's X-Tenant went on %v, want %v", c.from, c.to, got, c.key)
				}
			} else if got := next.Header.Get("Authorization") != ""; got != c.bearer {
				t.Errorf("%s -> %s: the bearer went on %v, want %v", c.from, c.to, got, c.bearer)
			}
			if next.Header.Get("Content-Type") != "application/json" {
				t.Errorf("%s -> %s: the Studio's own Content-Type was dropped", c.from, c.to)
			}
		}
	}
}

// TestABearerDoesNotGoFromTLSToAPlainAddress: an endpoint over TLS that
// redirects to a plain address of the same host name (another port here)
// is followed without the key the Studio sends as a bearer, which net/http
// itself would keep there.
func TestABearerDoesNotGoFromTLSToAPlainAddress(t *testing.T) {
	got := make(chan string, 1)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		got <- r.Header.Get("Authorization")
		streamed(w, "m", "", "pong", nil, 0)
	}))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer tls.Close()
	c := newTestClient()
	c.HTTP.Transport = tls.Client().Transport
	ep := &modelkeys.Endpoint{Auth: "bearer"}
	req, _ := http.NewRequest("POST", tls.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	req.Header = Headers("secret-key", ep)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req, ep)
	if err != nil {
		t.Fatal(err)
	}
	io.ReadAll(res.Body)
	res.Body.Close()
	if a := <-got; a != "" {
		t.Errorf("the bearer went from TLS to a plain address: %q", a)
	}
}
