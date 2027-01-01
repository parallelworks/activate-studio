package chat

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// ACTIVATE's models for piko's pickers (GET /api/chat/models?for=piko):
// the models the account's piko runs, listed at ACTIVATE's gateway with
// the viewer's own ACTIVATE credential, whatever the Studio assistant
// takes its models from. A person signed in to ACTIVATE who set an
// endpoint of their own for the Studio still sees ACTIVATE's models in
// piko's picker; the endpoint's list, and its key, are not part of it,
// and this key goes nowhere but ACTIVATE's gateway.
//
//   - A Studio of one: its ACTIVATE sign-in (chatSignedIn), the computer's
//     pw sign-in or PW_API_KEY.
//   - A Studio several people use: the viewer's own sign-in, else the key
//     they pasted; never the Studio's own credential.
//
// No sign-in, no request to the platform: the list is empty and says so
// (activate false).

// pikoListKeep is how long a listing is kept for the next ask.
const pikoListKeep = time.Minute

type pikoListing struct {
	at     time.Time
	models []*jsonobj.Object
}

type pikoListings struct {
	mu     sync.Mutex
	hits   map[string]pikoListing
	flight map[string]*pikoListRun
}

type pikoListRun struct {
	done   chan struct{}
	models []*jsonobj.Object
	err    error
}

// activateKeyFor is the viewer's own ACTIVATE credential for listing
// ACTIVATE's models, "" where they have none here.
func (m *Module) activateKeyFor(r *http.Request) string {
	if m.A.Cfg.AuthEnabled() {
		return m.viewerPlatformKey(r)
	}
	if !m.chatSignedIn(r) {
		return ""
	}
	// A Studio of one: the owner's, its ACTIVATE sign-in.
	return m.deploymentModelsKey()
}

// activateModelsBase is ACTIVATE's own gateway: the Studio's where that is
// the platform's, else the platform's OpenAI-compatible address. "" where
// the Studio knows no platform.
func (m *Module) activateModelsBase() string {
	if m.pf == nil {
		return ""
	}
	if m.pf.PlatformGateway() {
		return m.pf.GatewayBase()
	}
	if o := strings.TrimRight(m.pf.Origin(), "/"); o != "" {
		return o + "/api/openai/v1"
	}
	return ""
}

// pikoActivateModels answers GET /api/chat/models?for=piko.
func (m *Module) pikoActivateModels(w http.ResponseWriter, r *http.Request) error {
	none := func(err string) error {
		var e any
		if err != "" {
			e = err
		}
		return reqbody.OK(w, reqbody.O("models", []any{}, "unreachableSessions", []any{}, "providerIssues", []any{}, "activate", false, "error", e))
	}
	key, base := m.activateKeyFor(r), m.activateModelsBase()
	if key == "" || base == "" {
		return none("")
	}
	cacheKey := userID(r) + "|" + lastN(key, 8) + "|" + base
	c := &m.pikoLists
	c.mu.Lock()
	if c.hits == nil {
		c.hits, c.flight = map[string]pikoListing{}, map[string]*pikoListRun{}
	}
	if r.URL.Query().Get("refresh") == "1" {
		delete(c.hits, cacheKey)
	}
	if hit, ok := c.hits[cacheKey]; ok && time.Since(hit.at) < pikoListKeep {
		c.mu.Unlock()
		return reqbody.OK(w, reqbody.O("models", hit.models, "unreachableSessions", []any{}, "providerIssues", []any{}, "activate", true))
	}
	run := c.flight[cacheKey]
	if run == nil {
		run = &pikoListRun{done: make(chan struct{})}
		c.flight[cacheKey] = run
		go func() {
			run.models, run.err = m.listActivate(context.WithoutCancel(r.Context()), key, base)
			c.mu.Lock()
			if run.err == nil {
				c.hits[cacheKey] = pikoListing{at: time.Now(), models: run.models}
			}
			delete(c.flight, cacheKey)
			c.mu.Unlock()
			close(run.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-run.done:
	case <-r.Context().Done():
		return r.Context().Err()
	}
	if run.err != nil {
		return reqbody.OK(w, reqbody.O("models", []any{}, "unreachableSessions", []any{}, "providerIssues", []any{}, "activate", true, "error", m.activateListWhy(r, run.err)))
	}
	return reqbody.OK(w, reqbody.O("models", run.models, "unreachableSessions", []any{}, "providerIssues", []any{}, "activate", true))
}

// listActivate is ACTIVATE's list at base with key, each model named by
// its provider as the Studio's own list names them.
func (m *Module) listActivate(ctx context.Context, key, base string) ([]*jsonobj.Object, error) {
	wire, err := m.LLM.ListModels(ctx, key, base, nil)
	if err != nil {
		return nil, err
	}
	host := "ACTIVATE"
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		host = u.Host
	}
	models := filter(wire.Items, func(o *jsonobj.Object) bool {
		id := objStr(o, "id")
		return id != "" && !(strings.HasPrefix(id, "session:") && studioRagIDRe.MatchString(id))
	})
	for i, mo := range models {
		if jsTruthy(decode(mo.Get("provider"))) || jsTruthy(decode(mo.Get("provider_name"))) {
			continue
		}
		engine := orStr(objStr(mo, "owned_by"), orStr(objStr(mo, "publisher"), host))
		models[i] = labelled(mo, engine, engine)
	}
	return models, nil
}

// activateListWhy is the line for a list of ACTIVATE's that could not be
// read with err.
func (m *Module) activateListWhy(r *http.Request, err error) string {
	msg := err.Error()
	if rejected401Re.MatchString(msg) {
		owner := "personal"
		var kind, exp *string
		if !m.A.Cfg.AuthEnabled() {
			owner = "deployment"
			if pwAPIKey() == "" && m.contextName() != nil {
				owner = "cli"
			}
		} else if u := user(r); u != nil {
			st := m.Keys.Status(u.ID)
			if st.Kind != "" {
				kind = &st.Kind
			}
			exp = st.CredExpiresAt
		}
		return CredentialRejectionMessage(owner, kind, exp, m.contextName(), time.Now())
	}
	var un *llm.Unreachable
	if errors.As(err, &un) {
		return "ACTIVATE's models could not be read: " + un.Msg
	}
	return "ACTIVATE's models could not be read: " + msg
}
