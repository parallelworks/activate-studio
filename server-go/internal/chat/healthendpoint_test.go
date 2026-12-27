package chat

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
)

// The footer's health line says when the viewer's models come from an
// endpoint of their own, so the status panel does not read the endpoint's
// key, which never goes to the platform, as a platform key it refuses. A
// platform key the platform refuses is still said to be refused.
func TestHealthSaysWhenTheModelsComeFromAnEndpoint(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gwBase := m.gatewayBase()

	if err := m.Keys.Set(modelkeys.SingleOwner, "sk-own-endpoint", &gwBase, nil); err != nil {
		t.Fatal(err)
	}
	h := get(t, srv.URL+"/api/ai/health?fresh=1")
	if h["endpoint"] != true || h["platformAccess"] != false {
		t.Fatalf("an endpoint's key: %v", h)
	}

	// A key saved beside an endpoint is kept with it, and the models still
	// come from the endpoint: the endpoint goes first.
	if err := m.Keys.ClearOne(modelkeys.SingleOwner, true); err != nil {
		t.Fatal(err)
	}
	if err := m.Keys.Set(modelkeys.SingleOwner, "pwt_refused.key", nil, nil); err != nil {
		t.Fatal(err)
	}
	h = get(t, srv.URL+"/api/ai/health?fresh=1")
	if h["endpoint"] != false || h["platformAccess"] != false {
		t.Fatalf("a platform key the platform refuses: %v", h)
	}

	gw.mu.Lock()
	if gw.api == nil {
		gw.api = map[string]string{}
	}
	gw.api["/api/workflows"] = `[]`
	gw.mu.Unlock()
	h = get(t, srv.URL+"/api/ai/health?fresh=1")
	if h["endpoint"] != false || h["platformAccess"] != true {
		t.Fatalf("a platform key the platform takes: %v", h)
	}
}
