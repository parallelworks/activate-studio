//go:build !windows

package pikoinstall

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
)

// The platform not reached (nothing answers at its address, or its name is
// not found): the dialog's offer says so in a sentence with the host it
// tried, and the way out, keeps the network's own words for Details, and
// says that a second look may find it (Again). Install pressed meanwhile
// says the same. Once the platform answers, the next look offers the
// install.
func TestAnUnreachablePlatformIsSaidPlainlyAndLookedAtAgain(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("the pw"))
	m, mux := installing(t, s)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	look := func() Offer {
		t.Helper()
		w := call(mux, "GET", "/api/piko/offer?install=1", "")
		var o Offer
		if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return o
	}
	for _, c := range []struct{ host, detail string }{
		{closed, "connection refused"},
		{"no-such-platform.invalid", "no-such-platform.invalid"},
	} {
		down, err := PlatformSource(c.host)
		if err != nil {
			t.Fatal(err)
		}
		m.sourceFor = func() (*Source, error) { return down, nil }
		want := c.host + " could not be reached. Check the connection."
		o := look()
		if o.Reason != want || !o.Again || o.Install != nil {
			t.Errorf("%s: reason %q, again %v, install %+v", c.host, o.Reason, o.Again, o.Install)
		}
		if !strings.Contains(o.Detail, c.detail) || strings.Contains(o.Reason, "dial") {
			t.Errorf("%s: detail %q", c.host, o.Detail)
		}
		w := call(mux, "POST", "/api/piko/install", `{"install":true}`)
		var said struct{ Error string }
		json.Unmarshal(w.Body.Bytes(), &said)
		if w.Code != http.StatusUnprocessableEntity || said.Error != want {
			t.Errorf("%s: install: %d %s", c.host, w.Code, w.Body)
		}
	}
	m.sourceFor = func() (*Source, error) { return s.src, nil }
	if o := look(); o.Reason != "" || o.Again || o.Detail != "" || o.Install == nil {
		t.Errorf("the platform back: %+v", o)
	}
}
