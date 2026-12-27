package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// authLog records the Authorization each request to a server came with.
type authLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *authLog) add(r *http.Request) {
	l.mu.Lock()
	l.seen = append(l.seen, r.URL.Path+" "+r.Header.Get("Authorization"))
	l.mu.Unlock()
}

func (l *authLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.seen...)
}

// A brand image that needs a key is tried again with the deployment's key
// only at the platform's own address, and that key does not follow a
// redirect from there to another port. An image elsewhere that is refused
// is asked once, without the key, and its own answer is the reason given.
func TestBrandIconKeyOnlyAtThePlatform(t *testing.T) {
	var plat, other authLog
	img := pngOf(t, 256, 256)
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.add(r)
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	defer otherSrv.Close()
	platSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plat.add(r)
		switch {
		case r.URL.Path == "/to-port":
			// The same host name (127.0.0.1) at another port.
			http.Redirect(w, r, otherSrv.URL+"/x.png", http.StatusFound)
		case r.Header.Get("Authorization") != "Bearer deploy-key":
			http.Error(w, "no", http.StatusUnauthorized)
		default:
			w.Header().Set("Content-Type", "image/png")
			w.Write(img)
		}
	}))
	defer platSrv.Close()
	e := newEnv(t, map[string]string{"STUDIO_WEB_DIST": markDist(t), "PW_API_KEY": "deploy-key", "PW_GATEWAY_URL": platSrv.URL + "/api/openai/v1"})

	if got, why := e.core.loadRemoteIcon(platSrv.URL + "/blob.png"); got == nil {
		t.Fatalf("the platform's own image: %s", why)
	}
	if s := plat.all(); len(s) != 2 || s[0] != "/blob.png " || s[1] != "/blob.png Bearer deploy-key" {
		t.Errorf("the platform was asked %q", s)
	}

	for _, addr := range []string{otherSrv.URL + "/x.png", strings.Replace(otherSrv.URL, "http://", "http://"+strings.TrimPrefix(platSrv.URL, "http://")+"@", 1) + "/x.png"} {
		before := len(other.all())
		got, why := e.core.loadRemoteIcon(addr)
		if got != nil || why != "its server answered 401" {
			t.Errorf("%s: %v %q", addr, got, why)
		}
		if s := other.all()[before:]; len(s) != 1 || strings.Contains(s[0], "deploy-key") {
			t.Errorf("%s: asked %q", addr, s)
		}
	}

	before := len(other.all())
	if got, _ := e.core.loadRemoteIcon(platSrv.URL + "/to-port"); got != nil {
		t.Error("an image from a redirect elsewhere")
	}
	for _, s := range other.all()[before:] {
		if strings.Contains(s, "deploy-key") {
			t.Errorf("a redirect to another port carried the key: %q", s)
		}
	}
	if s := plat.all(); !strings.Contains(strings.Join(s, ","), "/to-port Bearer deploy-key") {
		t.Errorf("the platform's address was not tried with the key: %q", s)
	}
}
