package llm

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An endpoint saved with no key (a server on this computer, the page's
// no-key marker) that asks for one: the check says no key was sent, not
// that one was refused. A key it refuses still reads as refused.
func TestAnEndpointThatAsksForAKeyWhenNoneWasSent(t *testing.T) {
	ep := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"missing api key"}`))
	}))
	defer ep.Close()
	host := strings.TrimPrefix(ep.URL, "http://")
	c := newTestClient()
	h := c.Health(t.Context(), "none", ep.URL+"/v1", false, nil)
	if want := host + " asks for a key, and none was sent. Type its key and save again."; h.Status != "auth" || h.Message == nil || *h.Message != want {
		t.Fatalf("no key sent: %+v %q\nwant %q", h, deref(h.Message), want)
	}
	// The status words say so too (noKey), not that a key was rejected.
	if !h.NoKey || string(h.Object().Get("noKey")) != "true" {
		t.Fatalf("no key sent, not marked: %+v", h)
	}
	h = c.Health(t.Context(), "sk-wrong-1234", ep.URL+"/v1", false, nil)
	if h.Message == nil || !strings.HasPrefix(*h.Message, host+" rejected this credential (401).") {
		t.Fatalf("a key refused: %q", deref(h.Message))
	}
	if h.NoKey || h.Object().Has("noKey") {
		t.Fatalf("a key refused, marked as none sent: %+v", h)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
