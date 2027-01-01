package platform

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// TestForgetViewerResolvesWhoAsksNow: a viewer resolved before the person
// was known (the folder gate, before a piko session's token says whose it
// is) is not kept once ForgetViewer drops it: the next ViewerOf resolves
// the person the request now carries, keys and all.
func TestForgetViewerResolvesWhoAsksNow(t *testing.T) {
	p := newTest(t, nil)
	p.OwnKeys = func(_ *http.Request, owner string) (*Cred, *Cred) {
		if owner == "ada" {
			return &Cred{Key: "key-ada"}, nil
		}
		return nil, nil
	}
	r := httptest.NewRequest("POST", "/api/mcp", nil)
	before, err := p.ViewerOf(r)
	if err != nil || before.UserID() != "" {
		t.Fatalf("before: %+v %v", before, err)
	}
	r = auth.WithUser(r, &auth.User{ID: "ada", Username: "ada"})
	if v, _ := p.ViewerOf(r); v.UserID() != "" {
		t.Fatalf("without ForgetViewer the first is kept, as before: %q", v.UserID())
	}
	r = ForgetViewer(r)
	if v, _ := p.ViewerOf(r); v == nil || v.UserID() != "ada" || v.PlatformKey() != "key-ada" {
		t.Fatalf("after ForgetViewer: %+v", v)
	}
}
