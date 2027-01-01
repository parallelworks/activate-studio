package mcpclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestTheServersHeaderStaysOnItsHost: the header set for a server goes to
// its host and port alone. A redirect to another port of the same host, or
// to another host, is followed without it; one on the server's own host
// keeps it. Authorization is no different: net/http itself keeps it for
// the same host name on another port.
func TestTheServersHeaderStaysOnItsHost(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{} // where -> the header's value as it arrived
	answer := func(where, name string, w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		got[where] = r.Header.Get(name)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
	}
	for _, c := range []struct{ name, value string }{
		{"X-Api-Key", "secret-1"},
		{"Authorization", "Bearer secret-2"},
		{"X-Desk-Token", "secret-3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			mu.Lock()
			got = map[string]string{}
			mu.Unlock()
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { answer("other", c.name, w, r) }))
			defer other.Close()
			var home *httptest.Server
			home = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/moved":
					http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
				case "/here":
					http.Redirect(w, r, home.URL+"/answer", http.StatusTemporaryRedirect)
				default:
					answer("home", c.name, w, r)
				}
			}))
			defer home.Close()
			cl := New(nil)
			ctx := context.Background()
			header := c.name + ": " + c.value
			if _, _, err := cl.rpc(ctx, Server{Name: "desk", URL: home.URL + "/moved", Header: header}, "initialize", map[string]any{}, "", 5*time.Second); err != nil {
				t.Fatal(err)
			}
			if _, _, err := cl.rpc(ctx, Server{Name: "desk", URL: home.URL + "/here", Header: header}, "initialize", map[string]any{}, "", 5*time.Second); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if v := got["other"]; strings.Contains(v, c.value) {
				t.Errorf("a redirect to %s (another port) carried the server's %s: %q", other.URL, c.name, v)
			}
			if v := got["home"]; v != c.value {
				t.Errorf("a redirect on the server's own host and port lost its %s: %q", c.name, v)
			}
		})
	}
}

// TestARedirectAwayKeepsNothingOfTheHeader: every hop away from the
// server's host goes without the header, and the client stops after 10.
func TestARedirectAwayKeepsNothingOfTheHeader(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	hops := 0
	var other *httptest.Server
	other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("X-Api-Key"))
		hops++
		mu.Unlock()
		http.Redirect(w, r, other.URL+"/again", http.StatusTemporaryRedirect)
	}))
	defer other.Close()
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	defer home.Close()
	_, _, err := New(nil).rpc(context.Background(), Server{Name: "desk", URL: home.URL, Header: "X-Api-Key: secret-1"}, "initialize", map[string]any{}, "", 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "10 redirects") {
		t.Errorf("err %v, want it stopped after 10 redirects", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for i, v := range seen {
		if v != "" {
			t.Errorf("hop %d away from the server carried its header: %q", i+1, v)
		}
	}
}

// TestWhereTheHeaderGoesOn: each hop from the server's address, as the
// client's redirect check decides it.
func TestWhereTheHeaderGoesOn(t *testing.T) {
	for _, c := range []struct {
		server, next string
		keep         bool
	}{
		{"https://h.example/mcp", "https://h.example/x", true},
		{"https://h.example/mcp", "https://h.example:443/x", true},
		{"http://h.example/mcp", "http://h.example:80/x", true},
		{"https://h.example/mcp", "https://H.EXAMPLE/x", true},
		{"http://h.example/mcp", "https://h.example/x", true},
		{"https://[2001:db8::1]:8443/mcp", "https://[2001:db8::1]:8443/x", true},

		{"https://h.example/mcp", "http://h.example/x", false},
		{"http://h.example:8080/mcp", "https://h.example/x", false},
		{"https://h.example/mcp", "https://h.example:8443/x", false},
		{"https://h.example/mcp", "https://api.h.example/x", false},
		{"https://h.example/mcp", "https://other.example/x", false},
		{"https://[2001:db8::1]:8443/mcp", "https://[2001:db8::1]:9443/x", false},
	} {
		s := Server{Name: "desk", URL: c.server, Header: "X-Api-Key: secret-1"}
		first, _ := http.NewRequest("POST", c.server, nil)
		first.Header = headersFor(s, "")
		next, _ := http.NewRequest("POST", c.next, nil)
		next.Header = first.Header.Clone()
		if err := New(nil).client(s).CheckRedirect(next, []*http.Request{first}); err != nil {
			t.Fatal(err)
		}
		if got := next.Header.Get("X-Api-Key") == "secret-1"; got != c.keep {
			t.Errorf("%s -> %s: header kept %v, want %v", c.server, c.next, got, c.keep)
		}
		if next.Header.Get("Accept") == "" {
			t.Errorf("%s -> %s: the Studio's own Accept was dropped", c.server, c.next)
		}
	}
}
