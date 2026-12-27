package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// keysSeen is a stand-in that lists models at /models for any key, and
// keeps each Authorization it was sent.
type keysSeen struct {
	mu   sync.Mutex
	auth []string
	list string
}

func (k *keysSeen) serve(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.mu.Lock()
		k.auth = append(k.auth, r.Header.Get("Authorization"))
		k.mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/models") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, k.list)
	}))
	t.Cleanup(s.Close)
	return s
}

func (k *keysSeen) sent() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.auth...)
}

const (
	activateList = `{"data":[{"id":"me:openai/gpt-5","object":"model","provider":"openai","provider_name":"OpenAI"}]}`
	ownList      = `{"data":[{"id":"coder","object":"model","owned_by":"vllm"}]}`
)

func pikoIDs(t *testing.T, out map[string]any) []string {
	t.Helper()
	b, _ := json.Marshal(out["models"])
	var ms []map[string]any
	json.Unmarshal(b, &ms)
	var ids []string
	for _, m := range ms {
		id, _ := m["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// A Studio of one signed in to ACTIVATE, with an endpoint of its own for
// the Studio assistant: piko's pickers list ACTIVATE's models, read at
// ACTIVATE's gateway with the Studio's ACTIVATE sign-in, while the
// assistant's own list is still its endpoint's. Neither key goes to the
// other's address. With no sign-in, nothing is asked of the platform.
func TestPikoListsActivatesModelsBesideTheStudiosOwnEndpoint(t *testing.T) {
	activate, own := &keysSeen{list: activateList}, &keysSeen{list: ownList}
	at, ep := activate.serve(t), own.serve(t)
	m, srv, _, _ := newTestModule(t, map[string]string{"PW_GATEWAY_URL": at.URL + "/api/openai/v1", "PW_API_KEY": "pwt_mine.activate-1234"})
	m.setAccess(&Access{GatewayBase: at.URL + "/api/openai/v1", DeploymentKey: "pwt_mine.activate-1234"})
	signedIn := true
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return signedIn }
	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-own-5678","baseUrl":"`+ep.URL+`/v1"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}

	// The assistant's own list is unchanged: its endpoint's.
	if ids := pikoIDs(t, get(t, srv.URL+"/api/chat/models?refresh=1")); len(ids) != 1 || ids[0] != "coder" {
		t.Fatalf("the assistant's list: %v", ids)
	}
	out := get(t, srv.URL+"/api/chat/models?for=piko")
	if ids := pikoIDs(t, out); len(ids) != 1 || ids[0] != "me:openai/gpt-5" || out["activate"] != true || out["error"] != nil {
		t.Fatalf("piko's list: %v", out)
	}
	for _, a := range activate.sent() {
		if a != "Bearer pwt_mine.activate-1234" {
			t.Errorf("ACTIVATE's gateway was sent %q", a)
		}
	}
	for _, a := range own.sent() {
		if a != "Bearer sk-own-5678" {
			t.Errorf("the endpoint was sent %q", a)
		}
	}
	if len(activate.sent()) == 0 {
		t.Fatal("ACTIVATE's gateway was not asked")
	}

	// Not signed in: an empty list, and no request to the platform.
	signedIn = false
	before := len(activate.sent())
	out = get(t, srv.URL+"/api/chat/models?for=piko&refresh=1")
	if ids := pikoIDs(t, out); len(ids) != 0 || out["activate"] != false || len(activate.sent()) != before {
		t.Fatalf("with no sign-in: %v, asked %d times more", out, len(activate.sent())-before)
	}
}

// A Studio several people sign in to: piko's list of ACTIVATE's models is
// read with the viewer's own ACTIVATE key, never the Studio's, and a
// viewer with none is listed nothing and the platform is asked nothing.
// The viewer's endpoint key goes only to their endpoint.
func TestPikosActivateListIsTheViewersOwnOnASharedStudio(t *testing.T) {
	activate, own := &keysSeen{list: activateList}, &keysSeen{list: ownList}
	at, ep := activate.serve(t), own.serve(t)
	m, _, _, _ := newTestModule(t, map[string]string{"AUTH_JWKS_URL": "https://platform.example/keys", "STUDIO_FRONT_AUTH": "1",
		"PW_GATEWAY_URL": at.URL + "/api/openai/v1", "PW_API_KEY": "pwt_studio.admin-0000"})
	m.setAccess(&Access{GatewayBase: at.URL + "/api/openai/v1", DeploymentKey: "pwt_studio.admin-0000"})
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	mux := http.NewServeMux()
	Register(mux, m.A)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u := r.Header.Get("X-Test-User"); u != "" {
			r = auth.WithUser(r, &auth.User{ID: u, Username: u, Source: "proxy"})
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	s := &keysStudio{t, Default, srv.URL}

	// cy has no key of their own: nothing is asked.
	code, out, _ := s.do("cy", "GET", "/api/chat/models?for=piko", "", "")
	if code != 200 || len(pikoIDs(t, out)) != 0 || out["activate"] != false || len(activate.sent()) != 0 {
		t.Fatalf("cy: %d %v; the platform was sent %v", code, out, activate.sent())
	}
	// bob has an ACTIVATE key and an endpoint of his own.
	code, _, set := s.do("bob", "PUT", "/api/me/model-key", `{"key":"`+bobKey+`"}`, "")
	if code != 200 {
		t.Fatalf("key: %d", code)
	}
	c := jar("", set)
	code, _, set = s.do("bob", "POST", "/api/me/model-key", `{"key":"`+bobEndpoint+`","baseUrl":"`+ep.URL+`/v1"}`, c)
	if code != 200 {
		t.Fatalf("endpoint: %d", code)
	}
	c = jar(c, set)
	code, out, _ = s.do("bob", "GET", "/api/chat/models?for=piko", "", c)
	if ids := pikoIDs(t, out); code != 200 || len(ids) != 1 || ids[0] != "me:openai/gpt-5" {
		t.Fatalf("bob: %d %v", code, out)
	}
	if code, out, _ = s.do("bob", "GET", "/api/chat/models?refresh=1", "", c); code != 200 || len(pikoIDs(t, out)) != 1 || pikoIDs(t, out)[0] != "coder" {
		t.Fatalf("bob's assistant list: %d %v", code, out)
	}
	for _, a := range activate.sent() {
		if a != "Bearer "+bobKey {
			t.Errorf("ACTIVATE's gateway was sent %q", a)
		}
	}
	for _, a := range own.sent() {
		if a != "Bearer "+bobEndpoint {
			t.Errorf("bob's endpoint was sent %q", a)
		}
	}
}
