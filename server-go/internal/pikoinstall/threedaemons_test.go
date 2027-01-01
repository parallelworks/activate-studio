package pikoinstall

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// fakeClient is one of this host's daemons as pwcode reaches it: it answers
// /v1/status and /v1/sessions while up, and stops on /v1/shutdown.
type fakeClient struct {
	mu      sync.Mutex
	name    string
	up      bool
	version string
	pid     int
	asked   []string
}

func (c *fakeClient) Site() string { return "local" }

func (c *fakeClient) Call(_ context.Context, method, route string, _ any, _ time.Duration) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, method+" "+route)
	if !c.up {
		return nil, errors.New("nothing answers")
	}
	switch route {
	case "/v1/status":
		return map[string]any{"version": c.version, "pid": float64(c.pid), "sessions": float64(0)}, nil
	case "/v1/sessions":
		return []any{}, nil
	case "/v1/shutdown":
		c.up = false
	}
	return nil, nil
}

func (c *fakeClient) saw(what string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.asked {
		if a == what {
			return true
		}
	}
	return false
}

// fakeSource is pwcode's three daemons: started again from pw, as found.
type fakeSource struct {
	account, own, endpoint *fakeClient
	pw                     string
	started                []string
	mu                     sync.Mutex
}

func (s *fakeSource) Account() pwcode.Client  { return s.account }
func (s *fakeSource) Own() pwcode.Client      { return s.own }
func (s *fakeSource) Endpoint() pwcode.Client { return s.endpoint }

func (s *fakeSource) Status(ctx context.Context, c pwcode.Client) *jsonv.Object {
	v, err := c.Call(ctx, http.MethodGet, "/v1/status", nil, 0)
	if err != nil {
		return nil
	}
	o := jsonv.NewObject()
	for k, x := range v.(map[string]any) {
		o.Set(k, x)
	}
	return o
}

func (s *fakeSource) start(c *fakeClient) (*jsonv.Object, error) {
	s.mu.Lock()
	s.started = append(s.started, c.name)
	s.mu.Unlock()
	c.mu.Lock()
	c.up, c.pid, c.version = true, c.pid+1, versionOf(s.pw)
	c.mu.Unlock()
	return jsonv.NewObject(), nil
}

// Busy: these stand-ins say busy only by their turns.
func (s *fakeSource) Busy(context.Context, pwcode.Client) bool { return false }

func (s *fakeSource) EnsureDaemon(context.Context) (*jsonv.Object, error) { return s.start(s.account) }
func (s *fakeSource) EnsureOwn(context.Context) (*jsonv.Object, error)    { return s.start(s.own) }
func (s *fakeSource) EnsureEndpoint(context.Context) (*jsonv.Object, error) {
	return s.start(s.endpoint)
}

func threeDaemons(pw string) *fakeSource {
	return &fakeSource{
		account:  &fakeClient{name: "account", up: true, version: "v8.3.0", pid: 10},
		own:      &fakeClient{name: "own", up: true, version: "v8.3.0", pid: 20},
		endpoint: &fakeClient{name: "endpoint", up: true, version: "v8.3.0", pid: 30},
		pw:       pw,
	}
}

// The list is this host's three daemons, each by its own client: an
// update moves every one to the new pw, and a removal stops every one
// before a file goes. One that does not answer is passed over.
func TestUpdateAndRemoveLookAtAllThreeDaemons(t *testing.T) {
	m, _, _, _ := updating(t, "v8.3.0")
	quick(t)
	pw := filepath.Join(m.Dir(), "pw")
	src := threeDaemons(pw)
	src.endpoint.up = false
	m.Daemons = func() []Daemon { return daemonsFrom(src) }
	upgradeTo(t, m, "v8.5.0")
	if p := pressUpdate(t, m); p.Phase != UpdateDone {
		t.Fatalf("%+v", p)
	}
	if strings.Join(src.started, ",") != "account,own" {
		t.Fatalf("started again: %v", src.started)
	}
	for _, c := range []*fakeClient{src.account, src.own} {
		if c.version != "v8.5.0" || !c.saw("POST /v1/shutdown") {
			t.Errorf("%s: %s, stopped %v", c.name, c.version, c.saw("POST /v1/shutdown"))
		}
	}
	if src.endpoint.saw("POST /v1/shutdown") || src.endpoint.up {
		t.Error("the endpoints' piko, not running, was stopped or started")
	}

	m, mux, _ := installed(t)
	pw = filepath.Join(m.Dir(), "pw")
	src = threeDaemons(pw)
	there := map[string]bool{}
	m.Daemons = func() []Daemon {
		ds := daemonsFrom(src)
		for i := range ds {
			stop, name := ds[i].Stop, ds[i].Name
			ds[i].Stop = func(ctx context.Context) error { there[name] = fileExists(pw); return stop(ctx) }
		}
		return ds
	}
	if code, _, body := removeCall(mux); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	for _, c := range []*fakeClient{src.account, src.own, src.endpoint} {
		if !c.saw("POST /v1/shutdown") || c.up {
			t.Errorf("%s was not stopped", c.name)
		}
	}
	if len(there) != 3 || !there["piko"] || !there["the Studio's own piko"] || !there["the endpoints' piko"] {
		t.Errorf("pw there at each stop: %v", there)
	}
	if fileExists(pw) {
		t.Error("pw is still there")
	}
}
