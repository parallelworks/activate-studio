package workflows

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// A workflow's icon gets the viewer's key at the platform's own address
// (https://platform.test, as the fixture's gateway is), a relative one
// included, and on a redirect from there to another of its addresses; never
// at an address whose text only starts like it, with a user part, at
// another port, nor on a redirect to another port or a subdomain.
func TestIconKeyOnlyAtThePlatform(t *testing.T) {
	net := fakeNet(t)
	png := func(w http.ResponseWriter) { w.Header().Set("Content-Type", "image/png"); w.Write(testPNG) }
	net.set("platform.test", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/blobs/to-port":
			http.Redirect(w, r, "https://platform.test:8443/x.png", http.StatusFound)
		case "/api/blobs/to-sub":
			http.Redirect(w, r, "https://img.platform.test/x.png", http.StatusFound)
		case "/api/blobs/to-same":
			http.Redirect(w, r, "/api/blobs/abc", http.StatusFound)
		case "/api/blobs/abc":
			png(w)
		default:
			http.Error(w, "nope", 404)
		}
	})
	for _, h := range []string{"platform.test.other.net", "other.net", "platform.test:8443", "img.platform.test"} {
		net.set(h, func(w http.ResponseWriter, r *http.Request) { png(w) })
	}
	rows := map[string]string{
		"blob":      "/api/blobs/abc",
		"lookalike": "https://platform.test.other.net/x.png",
		"user-part": "https://platform.test@other.net/x.png",
		"port":      "https://platform.test:8443/x.png",
		"to-port":   "/api/blobs/to-port",
		"to-sub":    "/api/blobs/to-sub",
		"to-same":   "/api/blobs/to-same",
	}
	names := make([]string, 0, len(rows))
	var list []string
	for name, img := range rows {
		names = append(names, name)
		list = append(list, `{"name":"`+name+`","type":"remote","imageUrl":"`+img+`"}`)
	}
	f := newFixture(t, map[string]string{"PW_API_KEY": "viewer-key"}, names...)
	f.answer = func(args []string, key string) (string, error) {
		if args[1] == "ls" {
			return "[" + strings.Join(list, ",") + "]", nil
		}
		return "", errors.New("unexpected " + strings.Join(args, " "))
	}
	for _, c := range []struct {
		name string
		// keyed is each address the icon was asked at, and whether the
		// viewer's key went with it.
		keyed map[string]bool
	}{
		{"blob", map[string]bool{"https://platform.test/api/blobs/abc": true}},
		{"to-same", map[string]bool{"https://platform.test/api/blobs/to-same": true, "https://platform.test/api/blobs/abc": true}},
		{"lookalike", map[string]bool{"https://platform.test.other.net/x.png": false}},
		{"user-part", map[string]bool{"https://platform.test@other.net/x.png": false}},
		{"port", map[string]bool{"https://platform.test:8443/x.png": false}},
		{"to-port", map[string]bool{"https://platform.test/api/blobs/to-port": true, "https://platform.test:8443/x.png": false}},
		{"to-sub", map[string]bool{"https://platform.test/api/blobs/to-sub": true, "https://img.platform.test/x.png": false}},
	} {
		net.reset()
		if a := f.do("GET", "/api/workflows/item/icon?w="+c.name, nil); a.status != 200 {
			t.Errorf("%s: %d", c.name, a.status)
		}
		seen := map[string]bool{}
		for _, s := range net.reset() {
			if s.Method != http.MethodGet {
				continue
			}
			if want, ok := c.keyed[s.URL]; !ok {
				t.Errorf("%s: asked %s", c.name, s.URL)
			} else if (s.Auth == "Bearer viewer-key") != want {
				t.Errorf("%s: %s asked with %q", c.name, s.URL, s.Auth)
			}
			seen[s.URL] = true
		}
		for u := range c.keyed {
			if !seen[u] {
				t.Errorf("%s: %s not asked", c.name, u)
			}
		}
	}
}

// With no platform address (no gateway set), no icon gets the viewer's key,
// wherever it is.
func TestIconKeyNowhereWithoutAPlatform(t *testing.T) {
	net := fakeNet(t)
	net.set("images.example", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(testPNG)
	})
	f := newFixture(t, map[string]string{"PW_API_KEY": "viewer-key", "PW_GATEWAY_URL": ""}, "pic")
	f.answer = func(args []string, key string) (string, error) {
		if args[1] == "ls" {
			return `[{"name":"pic","type":"remote","imageUrl":"https://images.example/x.png"}]`, nil
		}
		return "", errors.New("unexpected " + strings.Join(args, " "))
	}
	net.reset()
	a := f.do("GET", "/api/workflows/item/icon?w=pic", nil)
	seen := net.reset()
	for _, s := range seen {
		if s.Auth != "" {
			t.Errorf("%s asked with %q", s.URL, s.Auth)
		}
	}
	if a.status != 200 || len(seen) == 0 {
		t.Errorf("%d %v", a.status, seen)
	}
}
