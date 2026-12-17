package netx

import (
	"net/http"
	"testing"
)

func TestProxyLocal(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.example:8080")
	t.Setenv("HTTP_PROXY", "http://proxy.example:8080")
	t.Setenv("NO_PROXY", "")
	proxied := func(raw string) bool {
		t.Helper()
		req, err := http.NewRequest("GET", raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		u, err := TransportProxy(req)
		if err != nil {
			t.Fatal(err)
		}
		return u != nil
	}
	// http.ProxyFromEnvironment reads the environment once per process, so
	// only STUDIO_NO_PROXY_LOCAL changes between the two halves.
	t.Setenv("STUDIO_NO_PROXY_LOCAL", "")
	if !proxied("http://gpu-box:11434/") {
		t.Fatal("without STUDIO_NO_PROXY_LOCAL a dotless name goes through the proxy, as before")
	}
	t.Setenv("STUDIO_NO_PROXY_LOCAL", "1")
	for raw, want := range map[string]bool{
		"http://gpu-box:11434/": false, "https://intranet/": false,
		"https://api.example.com/": true, "http://10.1.2.3/": true,
	} {
		if got := proxied(raw); got != want {
			t.Errorf("%s through the proxy: %v, want %v", raw, got, want)
		}
	}
	// The proxy the error messages name (ProxyFor) follows the same rule.
	env := func(k string) string {
		return map[string]string{"HTTPS_PROXY": "http://proxy.example:8080", "STUDIO_NO_PROXY_LOCAL": "1"}[k]
	}
	if ProxyFor("gpu-box:11434", env) != nil || ProxyFor("api.example.com", env) == nil {
		t.Error("ProxyFor: a dotless name should go direct, and a dotted one through the proxy")
	}
	if http.DefaultTransport.(*http.Transport).Proxy == nil {
		t.Fatal("the default transport has no proxy rule")
	}
}
