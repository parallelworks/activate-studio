package sessions

import (
	"net/http/httptest"
	"testing"
)

func TestFromOwnAddressGoesByOriginAlone(t *testing.T) {
	for _, c := range []struct {
		name, host, origin, forwarded, self string
		want                                bool
	}{
		{"a name in both Host and Origin", "studio.example.org:5981", "http://studio.example.org:5981", "", "", false},
		{"the same, X-Forwarded-Host the name", "studio.example.org:5981", "http://studio.example.org:5981", "studio.example.org:5981", "", false},
		{"the same, X-Forwarded-Host localhost", "studio.example.org:5981", "http://studio.example.org:5981", "localhost:5981", "", false},
		{"the same, X-Forwarded-Host an address", "studio.example.org:5981", "http://studio.example.org:5981", "127.0.0.1:5981", "", false},
		{"127.0.0.1", "127.0.0.1:5981", "http://127.0.0.1:5981", "", "", true},
		{"[::1]", "[::1]:5981", "http://[::1]:5981", "", "", true},
		{"localhost", "localhost:5981", "http://localhost:5981", "", "", true},
		{"a name under .localhost", "studio.localhost:5981", "http://studio.localhost:5981", "", "", true},
		{"the app window, its proxy in front", "127.0.0.1:41000", "http://127.0.0.1:52100", "127.0.0.1:52100", "", true},
		{"STUDIO_SELF_URL's host", "10.0.0.5:5981", "https://studio.example.org", "", "https://studio.example.org/", true},
		{"another host than STUDIO_SELF_URL's", "10.0.0.5:5981", "https://other.example.org", "", "https://studio.example.org", false},
		{"no Origin", "127.0.0.1:5981", "", "", "", false},
		{"a null Origin", "127.0.0.1:5981", "null", "", "", false},
		{"no web page's Origin", "127.0.0.1:5981", "file://127.0.0.1", "", "", false},
	} {
		r := httptest.NewRequest("PATCH", "http://"+c.host+"/api/chat/pwcode/policy", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-Host", c.forwarded)
		}
		if got := FromOwnAddress(r, c.self); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
