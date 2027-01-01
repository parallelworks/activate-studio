package platform

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// An address is the platform's only with its scheme, host name and port,
// the scheme's own port where none is given; never by a prefix, never with
// a user part, and never against an origin that is empty or not one.
func TestSameOrigin(t *testing.T) {
	const P = "https://plat.example.com"
	for _, c := range []struct {
		addr, origin string
		same         bool
	}{
		{P + "/x.png", P, true},
		{"https://plat.example.com:443/x.png", P, true},
		{P + "/x.png", "https://plat.example.com:443", true},
		{"https://PLAT.example.com./x.png", P, true},
		{P + "/x.png", "https://Plat.Example.com.", true},
		{"http://127.0.0.1:7760/api/blobs/1", "http://127.0.0.1:7760", true},
		{"http://plat.example.com/x.png", "http://plat.example.com:80", true},
		// A name that starts with the platform's, and one with a user part.
		{"https://plat.example.com.other.net/x.png", P, false},
		{"https://plat.example.com@other.net/x.png", P, false},
		{"https://user:secret@plat.example.com/x.png", P, false},
		{P + "/x.png", "https://user@plat.example.com", false},
		// Another port, another scheme.
		{"https://plat.example.com:8443/x.png", P, false},
		{"https://plat.example.com:84431/x.png", "https://plat.example.com:8443", false},
		{"http://plat.example.com/x.png", P, false},
		{"http://plat.example.com:443/x.png", P, false},
		// An origin that is empty or not one matches nothing.
		{P + "/x.png", "", false},
		{"/x.png", "", false},
		{P + "/x.png", "   ", false},
		{P + "/x.png", "://bad", false},
		{P + "/x.png", "plat.example.com", false},
		{P + "/x.png", "ftp://plat.example.com", false},
		// An address that is not an absolute http(s) one.
		{"/x.png", P, false},
		{"", P, false},
		{"https:plat.example.com/x.png", P, false},
		{"ftp://plat.example.com/x.png", "ftp://plat.example.com", false},
	} {
		if got := SameOrigin(c.addr, c.origin); got != c.same {
			t.Errorf("SameOrigin(%q, %q) = %v, want %v", c.addr, c.origin, got, c.same)
		}
	}
}

// keyedNet routes requests by host:port to handlers, and records the
// Authorization each one came with.
type keyedNet struct {
	mu   sync.Mutex
	h    map[string]http.HandlerFunc
	auth map[string][]string
}

func (n *keyedNet) RoundTrip(req *http.Request) (*http.Response, error) {
	n.mu.Lock()
	n.auth[req.URL.Host+req.URL.Path] = append(n.auth[req.URL.Host+req.URL.Path], req.Header.Get("Authorization"))
	f := n.h[req.URL.Host]
	n.mu.Unlock()
	rec := httptest.NewRecorder()
	if f == nil {
		http.Error(rec, "no such host", 502)
	} else {
		f(rec, req)
	}
	res := rec.Result()
	res.Request = req
	return res, nil
}

func (n *keyedNet) seen(hostPath string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.auth[hostPath]
}

func installKeyedNet(t *testing.T) *keyedNet {
	n := &keyedNet{h: map[string]http.HandlerFunc{}, auth: map[string][]string{}}
	img := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("png"))
	}
	to := func(loc string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, loc, http.StatusFound) }
	}
	n.h["plat.example.com"] = func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-port":
			to("https://plat.example.com:8443/x.png")(w, r)
		case "/to-sub":
			to("https://img.plat.example.com/x.png")(w, r)
		case "/to-other":
			to("https://other.net/x.png")(w, r)
		case "/to-same":
			to("/x.png")(w, r)
		default:
			img(w, r)
		}
	}
	for _, h := range []string{"plat.example.com:8443", "img.plat.example.com", "other.net", "plat.example.com.other.net"} {
		n.h[h] = img
	}
	saved := HTTPClient
	HTTPClient = &http.Client{Transport: n}
	t.Cleanup(func() { HTTPClient = saved })
	return n
}

// The key goes to the platform's own address, and on a redirect from there
// to another of its addresses; never to another address, nor on a
// redirect to the same host name at another port, a subdomain or another
// host.
func TestGetKeyedSendsTheKeyOnlyToTheOrigin(t *testing.T) {
	n := installKeyedNet(t)
	const P = "https://plat.example.com"
	get := func(addr, origin string) {
		t.Helper()
		if r, err := GetKeyed(t.Context(), addr, origin, "the-key", 0); err != nil || !r.OK {
			t.Fatalf("%s: %v %+v", addr, err, r)
		}
	}
	get(P+"/x.png", P)
	if a := n.seen("plat.example.com/x.png"); len(a) != 1 || a[0] != "Bearer the-key" {
		t.Errorf("the platform's own address: %q", a)
	}
	get(P+"/to-same", P)
	if a := n.seen("plat.example.com/x.png"); len(a) != 2 || a[1] != "Bearer the-key" {
		t.Errorf("a redirect to the platform's own address: %q", a)
	}
	for _, c := range []struct{ addr, at string }{
		{"https://plat.example.com.other.net/x.png", "plat.example.com.other.net/x.png"},
		{"https://plat.example.com:8443/x.png", "plat.example.com:8443/x.png"},
		{P + "/to-port", "plat.example.com:8443/x.png"},
		{P + "/to-sub", "img.plat.example.com/x.png"},
		{P + "/to-other", "other.net/x.png"},
	} {
		before := len(n.seen(c.at))
		get(c.addr, P)
		a := n.seen(c.at)
		if len(a) != before+1 || a[len(a)-1] != "" {
			t.Errorf("%s reached %s with %q", c.addr, c.at, a)
		}
	}
	// An empty origin sends the key nowhere.
	before := len(n.seen("plat.example.com/x.png"))
	get(P+"/x.png", "")
	if a := n.seen("plat.example.com/x.png"); len(a) != before+1 || a[len(a)-1] != "" {
		t.Errorf("with no origin: %q", a)
	}
}

// What Go's own client does with the header on a redirect, which is why
// KeyOnlyTo is there: it keeps it for the same host name at another port
// and for a subdomain. Said in the log; the test holds KeyOnlyTo, not Go.
func TestRedirectKeyAsGoKeepsIt(t *testing.T) {
	n := installKeyedNet(t)
	for _, c := range []struct{ path, at string }{{"/to-port", "plat.example.com:8443/x.png"}, {"/to-sub", "img.plat.example.com/x.png"}, {"/to-other", "other.net/x.png"}} {
		req, _ := http.NewRequest("GET", "https://plat.example.com"+c.path, nil)
		req.Header.Set("Authorization", "Bearer the-key")
		res, err := (&http.Client{Transport: n}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		a := n.seen(c.at)
		t.Logf("Go's client, a redirect to %s: Authorization %q", c.at, a[len(a)-1])
		req, _ = http.NewRequest("GET", "https://plat.example.com"+c.path, nil)
		req.Header.Set("Authorization", "Bearer the-key")
		res, err = (&http.Client{Transport: n, CheckRedirect: KeyOnlyTo("https://plat.example.com")}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if a := n.seen(c.at); a[len(a)-1] != "" {
			t.Errorf("KeyOnlyTo, a redirect to %s: Authorization %q", c.at, a[len(a)-1])
		}
	}
}
