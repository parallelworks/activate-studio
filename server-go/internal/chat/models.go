package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

/* ---- the model listing, kept per credential ---- */

const (
	listingFresh = 60 * time.Second
	listingKeep  = 30 * time.Minute
	// A listing that could not be read in full (partial) is kept for a
	// short while of its own, so an endpoint that is down is not asked
	// again by every page and every message: asked again behind the
	// answer after partialFresh, and waited for after partialKeep. A
	// listing read in full replaces it at once.
)

// partialFresh and partialKeep are vars for tests.
var (
	partialFresh = 10 * time.Second
	partialKeep  = time.Minute
)

type listing struct {
	models      []*jsonobj.Object
	impaired    []Impaired
	unreachable json.RawMessage
	// partial: the gateway's or the endpoint's list could not be read
	// (why); models holds what could be, the Studio's local model or
	// nothing. It is not a list of what is offered. failed is the error
	// it could not be read with, and offline whether it was the network.
	partial string
	failed  error
	offline bool
}

type listingHit struct {
	at time.Time
	v  *listing
}

type listingRun struct {
	done chan struct{}
	v    *listing
	err  error
}

type listingCache struct {
	mu         sync.Mutex
	hits       map[string]listingHit
	refreshing map[string]*listingRun
	// known is, per key, the models of the last listing read in full, and
	// those of sessions not answering since: what is listed, marked as not
	// answering now, where the list or a session's part of it cannot be
	// read, so a chat on one keeps its model.
	known map[string][]*jsonobj.Object
}

func newListingCache() *listingCache {
	return &listingCache{hits: map[string]listingHit{}, refreshing: map[string]*listingRun{}, known: map[string][]*jsonobj.Object{}}
}

func (c *listingCache) clear() {
	c.mu.Lock()
	c.hits = map[string]listingHit{}
	c.known = map[string][]*jsonobj.Object{}
	c.mu.Unlock()
}

// fresh and keep are how long a hit of l is used as it is, and at all.
func (l *listing) fresh() time.Duration {
	if l.partial != "" {
		return partialFresh
	}
	return listingFresh
}

func (l *listing) keep() time.Duration {
	if l.partial != "" {
		return partialKeep
	}
	return listingKeep
}

// keepFor is how long a hit of l under key is used at all: a listing
// that could not be read, with nothing known for key (a Studio started
// while its endpoint is down), only until it is asked again, so a
// person who starts their server and reloads the page gets the new list
// and not the failure (the caller holds c.mu).
func (c *listingCache) keepFor(key string, l *listing) time.Duration {
	if l.partial != "" && len(c.known[key]) == 0 {
		return partialFresh
	}
	return l.keep()
}

// notAnsweringNow is whether model is one r's listing keeps as not
// answering now: its list, or its session's part of it, could not be read.
func (m *Module) notAnsweringNow(r *http.Request, model string) bool {
	if model == "" {
		return false
	}
	viewer := ""
	if u := user(r); u != nil {
		viewer = strings.ToLower(u.Username)
	}
	key := m.listingKey(m.cred(r), viewer)
	c := m.listings
	c.mu.Lock()
	defer c.mu.Unlock()
	hit, ok := c.hits[key]
	if !ok {
		return false
	}
	for _, mo := range withKnown(hit.v, c.known[key]) {
		if objStr(mo, "id") == model {
			return jsTruthy(decode(mo.Get("notAnswering")))
		}
	}
	return false
}

// noAnswer is why no answer came to a request that failed with err (un
// where it is Unreachable): the gateway or endpoint not reached, a
// connection refused, reset or closed before an answer, a timeout, or
// the gateway's own 502, 503 or 504. "" for any other failure, which
// was an answer.
func noAnswer(err error, un *llm.Unreachable) string {
	var ne net.Error
	switch {
	case un != nil:
		return strings.TrimSuffix(un.Msg, ".")
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return "the connection closed before it answered"
	case errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET):
		return plainErr(err)
	case errors.As(err, &ne) && ne.Timeout():
		return "it did not answer in time"
	}
	if m := chatStatusRe.FindStringSubmatch(err.Error()); m != nil && (m[1] == "502" || m[1] == "503" || m[1] == "504") {
		return "the gateway answered " + m[1]
	}
	return ""
}

// plainErr is err's text in one line, at most 200 characters, without the
// URL a request's error names.
func plainErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// unreachableSessions is the sessions the gateway names as not answering,
// by "<owner>:<name>", the part of their models' ids
// (session:<owner>:<name>/<model>).
func unreachableSessions(raw json.RawMessage) map[string]bool {
	var list []struct{ Owner, Name string }
	_ = json.Unmarshal(raw, &list)
	out := map[string]bool{}
	for _, s := range list {
		if s.Owner != "" && s.Name != "" {
			out[s.Owner+":"+s.Name] = true
		}
	}
	return out
}

// sessionOf is "<owner>:<name>" of a session model's id, else "".
func sessionOf(id string) string {
	rest, ok := strings.CutPrefix(id, "session:")
	if !ok {
		return ""
	}
	if i := strings.Index(rest, "/"); i > 0 {
		return rest[:i]
	}
	return ""
}

// remember keeps what l lists in full as key's known models, with those
// known before of sessions l names as not answering; a partial listing
// changes nothing (the caller holds c.mu).
func (c *listingCache) remember(key string, l *listing) {
	if l == nil || l.partial != "" {
		return
	}
	down := unreachableSessions(l.unreachable)
	listed := map[string]bool{}
	known := []*jsonobj.Object{}
	for _, mo := range l.models {
		listed[objStr(mo, "id")] = true
		known = append(known, mo)
	}
	for _, mo := range c.known[key] {
		id := objStr(mo, "id")
		if !listed[id] && down[sessionOf(id)] {
			known = append(known, mo)
		}
	}
	c.known[key] = known
}

// withKnown is l's models with the known ones it leaves out because they
// cannot be read now: all of them where l is partial, else those of the
// sessions it names as not answering. Each is marked callable false and
// notAnswering, and a message to it is still sent.
func withKnown(l *listing, known []*jsonobj.Object) []*jsonobj.Object {
	down := unreachableSessions(l.unreachable)
	listed := map[string]bool{}
	for _, mo := range l.models {
		listed[objStr(mo, "id")] = true
	}
	out := append([]*jsonobj.Object{}, l.models...)
	for _, mo := range known {
		id := objStr(mo, "id")
		if listed[id] || (l.partial == "" && !down[sessionOf(id)]) {
			continue
		}
		c := mo.Clone()
		_ = c.SetValue("callable", false)
		_ = c.SetValue("notAnswering", true)
		out = append(out, c)
	}
	return out
}

// listingReply is a listing failure answered as an ordinary payload.
type listingReply struct{ payload *jsonobj.Object }

func (l *listingReply) Error() string { return "listing reply" }

func lastN(s string, n int) string {
	u := []rune(s)
	if len(u) <= n {
		return s
	}
	return string(u[len(u)-n:])
}

// callKey is the key a turn on model calls with for a person with cred,
// as streamChat chooses it: the sidecar's for a sidecar model, else their
// own, else "" (the gateway's). A model's last failure is remembered per
// key (llm.ModelFailure), so it is looked up with this.
func (m *Module) callKey(cred *modelkeys.Cred, model string) string {
	if m.LLM.IsSidecarModel(model) {
		return m.LLM.SidecarKey
	}
	if cred != nil {
		return cred.Key
	}
	return ""
}

func (m *Module) listingKey(cred *modelkeys.Cred, viewer string) string {
	if cred == nil {
		return viewer + "|" + lastN(m.deploymentModelsKey(), 8) + "|" + m.gatewayBase()
	}
	return viewer + "|" + lastN(cred.Key, 8) + "|" + cred.Base()
}

var (
	rejected401Re  = regexp.MustCompile(`(?i)\b(401|403)\b|unauthorized|forbidden`)
	lockedRe       = regexp.MustCompile(`(?i)401|403|locked|unauthorized`)
	localBaseRe    = regexp.MustCompile(`(^|//)(localhost|127\.\d{1,3}\.\d{1,3}\.\d{1,3})(:|/|$)`)
	studioRagIDRe  = regexp.MustCompile(`/studio-(agent|rag)$`)
	sessionModelRe = regexp.MustCompile(`^session:[^:]+:([^/]+)/(.+)$`)
	engineName     = map[string]string{"vllm": "vLLM", "ollama": "Ollama", "llamacpp": "llama.cpp"}
)

func objStr(o *jsonobj.Object, k string) string { return jsString(decode(o.Get(k))) }

func decode(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	_ = json.Unmarshal(raw, &v)
	return v
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// labelled is the provider mapping of a model without provider fields.
func labelled(mo *jsonobj.Object, provider, engine string) *jsonobj.Object {
	c := mo.Clone()
	_ = c.SetValue("provider", provider)
	_ = c.SetValue("provider_type", "local")
	_ = c.SetValue("provider_name", engine)
	_ = c.SetValue("name", orStr(objStr(mo, "name"), objStr(mo, "id")))
	// Whichever of the names an endpoint gives its size by
	// (llm.WindowFields), as context_window; none, left out of the JSON.
	if n := llm.ReportedWindow(mo); n > 0 {
		_ = c.SetValue("context_window", n)
	} else {
		c.Delete("context_window")
	}
	return c
}

func (m *Module) computeListing(ctx context.Context, cred *modelkeys.Cred, r *http.Request) (*listing, error) {
	sidecar := m.LLM.SidecarModels(ctx)
	var wire *llm.Listing
	partial, failed, offline := "", error(nil), false
	if m.deploymentModelsKey() != "" || cred != nil {
		var err error
		key, base := "", ""
		var ep *modelkeys.Endpoint
		if cred != nil {
			key, base, ep = cred.Key, cred.Base(), cred.Endpoint
		}
		wire, err = m.LLM.ListModels(ctx, key, base, ep)
		if err != nil {
			msg := err.Error()
			unlock := llm.UnlockURL(msg)
			if cred != nil && cred.Base() != "" && (unlock != nil || lockedRe.MatchString(msg)) {
				host := cred.Base()
				if u, e := url.Parse(host); e == nil {
					host = u.Host
				}
				text := "Your provider key is locked or rejected by " + host + "."
				if unlock == nil && cred.Key == modelkeys.NoKey && rejected401Re.MatchString(msg) {
					// Saved with no key, as a server on this computer is:
					// none was refused.
					text = llm.NoKeySent(host) + " Type its key in Settings, Accounts and save again."
				} else if unlock != nil {
					// Model access shows the provider's link, with a Re-check.
					text += " Unlock it here and reload: " + *unlock + " The Settings, Model access page shows the same link and a Re-check."
				} else {
					// The key is put right where it is kept, as piko's
					// install dialog says too.
					text += " Put the right key in Settings, Accounts."
				}
				return nil, &listingReply{reqbody.O("models", objs(sidecar), "unreachableSessions", []any{}, "error", text)}
			}
			if rejected401Re.MatchString(msg) {
				var kind, exp *string
				if cred != nil && user(r) != nil {
					st := m.Keys.Status(user(r).ID)
					if st.Kind != "" {
						kind = &st.Kind
					}
					exp = st.CredExpiresAt
				}
				owner := "deployment"
				if cred != nil {
					owner = "personal"
				} else if !m.A.Cfg.AuthEnabled() && pwAPIKey() == "" && m.contextName() != nil {
					owner = "cli"
				}
				return nil, &listingReply{reqbody.O("models", objs(sidecar), "unreachableSessions", []any{}, "credential", "rejected",
					"error", CredentialRejectionMessage(owner, kind, exp, m.contextName(), time.Now()))}
			}
			// The list could not be read: what was listed before is kept
			// (models), marked as not answering.
			var un *llm.Unreachable
			why := msg
			if errors.As(err, &un) {
				why = un.Msg
			}
			if len(sidecar) == 0 {
				return &listing{models: []*jsonobj.Object{}, partial: why, failed: err, offline: un != nil}, nil
			}
			m.A.Log.Warn("gateway model listing failed; serving the local model only", "err", msg)
			wire = nil
			partial, failed, offline = why, err, un != nil
		}
	}
	var models []*jsonobj.Object
	if wire != nil {
		models = wire.Items
	}
	// A list set by hand (Settings, Accounts, Advanced) is not the
	// endpoint's, and says nothing of sizes.
	byHand := cred != nil && cred.Endpoint != nil && len(cred.Endpoint.Models) > 0
	if !byHand {
		// Kept by the endpoint's address and the id: two endpoints (two
		// people's, on a Studio with sign-in) may serve one id at two sizes.
		read := map[string]int64{}
		base := cred.Base()
		for _, mo := range models {
			if id := objStr(mo, "id"); id != "" {
				if n := llm.ReportedWindow(mo); n > 0 {
					m.windows.Store(windowKey(base, id), n)
					read[id] = n
				} else {
					m.windows.Delete(windowKey(base, id))
				}
			}
		}
		if cred != nil && cred.Base() != "" && wire != nil {
			m.noteEndpointWindows(cred.Base(), read)
		}
	} else {
		// Not the endpoint's list: its sizes are not known now, and piko's
		// entry keeps the ones it was given.
		m.endpointSizes.mu.Lock()
		m.endpointSizes.read = false
		m.endpointSizes.mu.Unlock()
	}
	// An organization's shared providers (org: models) are listed with the
	// rest: each turn on one bills the allocation picked beside the model
	// (allocations.go), else PW_ALLOCATION.
	models = filter(models, func(o *jsonobj.Object) bool {
		id := objStr(o, "id")
		return !(strings.HasPrefix(id, "session:") && studioRagIDRe.MatchString(id))
	})
	base := m.gatewayBase()
	if cred != nil && cred.Base() != "" {
		base = cred.Base()
	}
	localBase := localBaseRe.MatchString(base)
	endpointHost := "local"
	if u, err := url.Parse(base); err == nil && u.Scheme != "" {
		endpointHost = u.Host
	}
	for i, mo := range models {
		if jsTruthy(decode(mo.Get("provider"))) || jsTruthy(decode(mo.Get("provider_name"))) {
			continue
		}
		owned := objStr(mo, "owned_by")
		engine := engineName[strings.ToLower(owned)]
		if engine == "" {
			engine = orStr(owned, objStr(mo, "publisher"))
			if engine == "" {
				if localBase {
					engine = "local"
				} else {
					engine = endpointHost
				}
			}
		}
		provider := engine
		if localBase {
			provider = "Served here (" + engine + ")"
		}
		models[i] = labelled(mo, provider, engine)
	}
	if len(sidecar) > 0 {
		served := map[string]bool{}
		for _, s := range sidecar {
			served[objStr(s, "id")] = true
		}
		models = filter(models, func(o *jsonobj.Object) bool {
			p := sessionModelRe.FindStringSubmatch(objStr(o, "id"))
			if p == nil {
				return true
			}
			if m.LLM.SidecarEndpoint != "" {
				return p[1] != m.LLM.SidecarEndpoint
			}
			return !served[p[2]]
		})
	}
	for _, s := range sidecar {
		owned := objStr(s, "owned_by")
		engine := engineName[strings.ToLower(owned)]
		if engine == "" {
			engine = orStr(owned, "local")
		}
		models = append(models, labelled(s, "Served here ("+engine+")", engine))
	}
	prefixes := map[string]string{}
	var order []string
	if cred == nil || cred.Base() == "" {
		for _, mo := range models {
			id := objStr(mo, "id")
			if s := strings.Index(id, "/"); s > 0 {
				p := id[:s]
				if _, seen := prefixes[p]; !seen && m.LLM.Probeable(p) {
					prefixes[p] = id
					order = append(order, p)
				}
			}
		}
	}
	verdicts := map[string]llm.Verdict{}
	if len(order) > 0 {
		var vmu sync.Mutex
		var wg sync.WaitGroup
		pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6500*time.Millisecond)
		key := ""
		if cred != nil {
			key = cred.Key
		}
		for _, p := range order {
			wg.Add(1)
			go func(p string) {
				defer wg.Done()
				v := m.LLM.ProbeProvider(pctx, p, prefixes[p], key)
				vmu.Lock()
				verdicts[p] = v
				vmu.Unlock()
			}(p)
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-pctx.Done():
		}
		cancel()
		vmu.Lock()
		vs := map[string]llm.Verdict{}
		for k, v := range verdicts {
			vs[k] = v
		}
		vmu.Unlock()
		verdicts = vs
	}
	marked, impaired := markImpaired(models, verdicts)
	l := &listing{models: marked, impaired: impaired, partial: partial, failed: failed, offline: offline}
	if wire != nil {
		l.unreachable = wire.UnreachableSession
	}
	return l, nil
}

func filter(xs []*jsonobj.Object, keep func(*jsonobj.Object) bool) []*jsonobj.Object {
	out := []*jsonobj.Object{}
	for _, x := range xs {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

func objs(xs []*jsonobj.Object) []*jsonobj.Object {
	if xs == nil {
		return []*jsonobj.Object{}
	}
	return xs
}

func (m *Module) personalRequired(cred *modelkeys.Cred) bool {
	return m.eff().RequirePersonalKey && m.A.Cfg.AuthEnabled() && !m.Keys.Disabled() && cred == nil
}

func (m *Module) models(w http.ResponseWriter, r *http.Request) error {
	if !m.known() {
		m.toNode(w, r, "the viewer is identified by Node")
		return nil
	}
	if !m.eff().AiEnabled {
		return reqbody.OK(w, reqbody.O("models", []any{}, "unreachableSessions", []any{}, "error", AIOff))
	}
	m.refreshAccess(r, 8000)
	if r.URL.Query().Get("for") == "piko" {
		// ACTIVATE's models for piko's pickers, whatever this list follows.
		return m.pikoActivateModels(w, r)
	}
	cred := m.cred(r)
	if m.deploymentModelsKey() == "" && cred == nil && !m.LLM.SidecarConfigured() {
		return reqbody.OK(w, reqbody.O("models", []any{}, "unreachableSessions", []any{}, "error", m.noCredential(r), "kind", "credential"))
	}
	// Settings' pickers (?config=1) too: a listing is a call to the
	// gateway, and probes the providers with a call to each.
	if m.personalRequired(cred) {
		return reqbody.OK(w, reqbody.O("models", []any{}, "unreachableSessions", []any{}, "error", m.signInFirstFor(r), "kind", "credential"))
	}
	viewer := ""
	if u := user(r); u != nil {
		viewer = strings.ToLower(u.Username)
	}
	key := m.listingKey(cred, viewer)
	c := m.listings
	if r.URL.Query().Get("refresh") == "1" {
		m.LLM.InvalidateProbes()
		c.mu.Lock()
		delete(c.hits, key)
		c.mu.Unlock()
	}
	compute := func() *listingRun {
		run := &listingRun{done: make(chan struct{})}
		c.refreshing[key] = run
		go func() {
			v, err := m.computeListing(context.WithoutCancel(r.Context()), cred, r)
			c.mu.Lock()
			if err == nil {
				c.hits[key] = listingHit{time.Now(), v}
				c.remember(key, v)
			}
			delete(c.refreshing, key)
			c.mu.Unlock()
			run.v, run.err = v, err
			close(run.done)
		}()
		return run
	}
	c.mu.Lock()
	hit, ok := c.hits[key]
	var l *listing
	var run *listingRun
	if ok && time.Since(hit.at) < c.keepFor(key, hit.v) {
		l = hit.v
		if time.Since(hit.at) > hit.v.fresh() && c.refreshing[key] == nil {
			compute()
		}
	} else if run = c.refreshing[key]; run == nil {
		run = compute()
	}
	c.mu.Unlock()
	if l == nil {
		<-run.done
		if run.err != nil {
			var lr *listingReply
			if errors.As(run.err, &lr) {
				return reqbody.OK(w, lr.payload)
			}
			return run.err
		}
		l = run.v
	}
	c.mu.Lock()
	all := withKnown(l, c.known[key])
	c.mu.Unlock()
	if l.partial != "" && len(all) == 0 {
		// Nothing known to keep: the listing's failure, as before.
		if !l.offline {
			return l.failed
		}
		return reqbody.OK(w, reqbody.O("models", []any{}, "unreachableSessions", []any{}, "error", l.partial, "offline", true))
	}
	models := make([]*jsonobj.Object, len(all))
	for i, mo := range all {
		if f, has := m.LLM.ModelFailure(m.callKey(cred, objStr(mo, "id")), objStr(mo, "id")); has {
			c := mo.Clone()
			_ = c.SetValue("callable", false)
			_ = c.SetValue("last_error", reqbody.O("at", f.At, "auth", f.Auth, "status", f.Status))
			mo = c
		}
		models[i] = mo
	}
	// Settings' pickers (?config=1) choose models for calls the Studio makes
	// on its own, which bill no allocation the person picks: an
	// organization's model is offered there only with PW_ALLOCATION.
	if r.URL.Query().Get("config") == "1" && os.Getenv("PW_ALLOCATION") == "" {
		models = filter(models, func(o *jsonobj.Object) bool { return !strings.HasPrefix(objStr(o, "id"), "org:") })
	}
	sort.SliceStable(models, func(i, j int) bool {
		return !strings.HasPrefix(objStr(models[i], "id"), "org:") && strings.HasPrefix(objStr(models[j], "id"), "org:")
	})
	imp := []*jsonobj.Object{}
	for _, i := range l.impaired {
		imp = append(imp, i.object())
	}
	un := l.unreachable
	if jsonobj.IsNullish(un) {
		un = json.RawMessage("[]")
	}
	out := reqbody.O("models", models, "impaired", imp, "unreachableSessions", un)
	if l.partial != "" {
		// Not a list of what is offered: the page says nothing of a model
		// it leaves out.
		out.SetValue("partial", l.partial)
	}
	return reqbody.OK(w, out)
}

// retryChoices is the routes' retryChoices(req, failed).
func (m *Module) retryChoices(r *http.Request, failed string) []choice {
	viewer := ""
	if u := user(r); u != nil {
		viewer = strings.ToLower(u.Username)
	}
	cred := m.Keys.ResolveOrSignIn(userID(r))
	key := m.listingKey(cred, viewer)
	m.listings.mu.Lock()
	hit, ok := m.listings.hits[key]
	m.listings.mu.Unlock()
	var out []choice
	if !ok {
		return out
	}
	for _, mo := range hit.v.models {
		id := objStr(mo, "id")
		if id == "" || id == failed {
			continue
		}
		if f, has := m.LLM.ModelFailure(m.callKey(cred, id), id); has {
			if t, ok := parseDate(f.At); ok && time.Since(t) < 10*time.Minute {
				continue
			}
		}
		out = append(out, choice{id, orStr(objStr(mo, "name"), id)})
		if len(out) == 4 {
			break
		}
	}
	return out
}

/* ---- the footer's health line ---- */

func (m *Module) health(w http.ResponseWriter, r *http.Request) error {
	if !m.known() {
		m.toNode(w, r, "the viewer is identified by Node")
		return nil
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if !m.eff().AiEnabled {
		return reqbody.OK(w, reqbody.O("ok", false, "status", "off", "models", 0, "gatewayHost", "", "message", AIOff, "lastCallFailure", nil, "checkedAt", now))
	}
	cred := m.cred(r)
	if m.personalRequired(cred) {
		return reqbody.OK(w, reqbody.O("ok", false, "status", "key-required", "models", 0, "gatewayHost", "",
			"message", m.signInFirstFor(r), "lastCallFailure", nil, "checkedAt", now))
	}
	if r.URL.Query().Get("fresh") == "1" {
		m.LLM.InvalidateProbes()
	}
	m.refreshAccess(r, 5000)
	key, base := "", ""
	var ep *modelkeys.Endpoint
	if cred != nil {
		key, base, ep = cred.Key, cred.Base(), cred.Endpoint
	}
	h := m.LLM.Health(r.Context(), key, base, false, ep)
	o := h.Object()
	var access any
	if cred != nil && cred.Base() != "" {
		access = false
	} else if cred != nil && h.Status != "offline" {
		access = nil
		host := m.gatewayBase()
		if u, err := url.Parse(host); err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			req, _ := http.NewRequestWithContext(ctx, "GET", u.Scheme+"://"+u.Host+"/api/workflows", nil)
			req.Header.Set("Authorization", "Bearer "+cred.Key)
			if res, err := m.LLM.HTTP.Do(req); err == nil {
				access = res.StatusCode >= 200 && res.StatusCode < 300
				res.Body.Close()
			}
			cancel()
		}
	}
	reqbody.Put(o, "platformAccess", access)
	// The models come from an endpoint of the person's own: its key is not
	// a platform credential, so platformAccess false says nothing of their
	// ACTIVATE sign-in, which is not tried here (an endpoint goes on
	// working offline without waiting on the platform).
	reqbody.Put(o, "endpoint", cred != nil && cred.Base() != "")
	return reqbody.OK(w, o)
}

/* ---- the personal model key ---- */

func (m *Module) gatewayHostName() string {
	b := m.gatewayBase()
	if u, err := url.Parse(b); err == nil && u.Host != "" {
		return u.Host
	}
	return b
}

func putStatus(o *jsonobj.Object, st modelkeys.Status) {
	for _, kv := range st.Fields() {
		reqbody.Put(o, kv[0].(string), kv[1])
	}
}

// putKeyStatus adds "activate": the person's ACTIVATE key alone, beside
// the fields that describe the key chat uses (their endpoint, else that
// key).
func (m *Module) putKeyStatus(o *jsonobj.Object, sub string) {
	a := jsonobj.New()
	putStatus(a, m.Keys.KeyStatus(sub))
	reqbody.Put(o, "activate", a)
}

func (m *Module) keyStatusPayload(sub string) *jsonobj.Object {
	o := reqbody.O("authEnabled", true, "verified", true, "gatewayHost", m.gatewayHostName())
	putStatus(o, m.Keys.Status(sub))
	m.putKeyStatus(o, sub)
	reqbody.Put(o, "shared", m.Keys.Shared(sub))
	// A key is no longer shared with the deployment: no one acts with
	// another person's credential (Settings, Accounts).
	reqbody.Put(o, "sharingAllowed", false)
	return o
}

func (m *Module) keyOwner(r *http.Request) string {
	if id := userID(r); id != "" {
		return id
	}
	if m.A.Cfg.AuthEnabled() || m.Keys.Disabled() {
		return ""
	}
	return modelkeys.SingleOwner
}

func (m *Module) statusFor(r *http.Request, owner string) *jsonobj.Object {
	if user(r) != nil {
		return m.keyStatusPayload(owner)
	}
	o := reqbody.O("authEnabled", false, "verified", true, "single", true, "gatewayHost", m.gatewayHostName())
	putStatus(o, m.Keys.Status(owner))
	m.putKeyStatus(o, owner)
	reqbody.Put(o, "shared", reqbody.O("active", false))
	reqbody.Put(o, "sharingAllowed", false)
	return o
}

// setKeyCookies writes what the person keeps in their browser: ade_mk
// and, beside an ACTIVATE key, ade_me (cleared when there is nothing).
func (m *Module) setKeyCookies(w http.ResponseWriter, sub string) {
	for _, c := range append(KeyCookieJar(m.Keys.Seal(sub)), EndpointCookieJar(m.Keys.SealEndpoint(sub))...) {
		w.Header().Add("Set-Cookie", c)
	}
}

func clearKeyCookies(w http.ResponseWriter) {
	for _, c := range append(KeyCookieJar(nil), EndpointCookieJar(nil)...) {
		w.Header().Add("Set-Cookie", c)
	}
}

// optionsFor is the routes' optionsFor(body, baseUrl, stored).
func optionsFor(b reqbody.Body, baseURL *string, stored *modelkeys.Cred) (any, error) {
	if baseURL == nil {
		return nil, nil
	}
	same := stored != nil && stored.BaseURL != nil && *stored.BaseURL == *baseURL
	if !b.Has("endpoint") {
		if same && stored.Endpoint != nil {
			return stored.Endpoint, nil
		}
		return nil, nil
	}
	var st *modelkeys.Endpoint
	if same {
		st = stored.Endpoint
	}
	e, err := modelkeys.NormalizeEndpoint(b.Get("endpoint"), st)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, nil
	}
	return e, nil
}

func (m *Module) keyRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	notVerified := "Personal keys need a platform-verified identity; open the app through the platform."
	guard := func(fn func(http.ResponseWriter, *http.Request) error) func(http.ResponseWriter, *http.Request) error {
		return func(w http.ResponseWriter, r *http.Request) error {
			if !m.known() {
				m.toNode(w, r, "the viewer is identified by Node")
				return nil
			}
			return fn(w, r)
		}
	}
	h("GET /api/me/model-key", guard(func(w http.ResponseWriter, r *http.Request) error {
		shared := m.eff().ChatSharedHistory
		host := m.gatewayHostName()
		if m.Keys.Disabled() {
			return reqbody.OK(w, reqbody.O("authEnabled", false, "verified", false, "mode", "none", "gatewayHost", host, "sharedHistory", shared))
		}
		if !m.A.Cfg.AuthEnabled() {
			o := m.statusFor(r, modelkeys.SingleOwner)
			reqbody.Put(o, "sharedHistory", shared)
			return reqbody.OK(w, o)
		}
		u := user(r)
		if u == nil {
			return reqbody.OK(w, reqbody.O("authEnabled", true, "verified", false, "mode", "none", "gatewayHost", host, "sharedHistory", shared))
		}
		m.Keys.Hydrate(u.ID, r.Header.Get("Cookie"))
		o := m.keyStatusPayload(u.ID)
		reqbody.Put(o, "sharedHistory", shared)
		return reqbody.OK(w, o)
	}))
	set := func(put bool) func(http.ResponseWriter, *http.Request) error {
		return guard(func(w http.ResponseWriter, r *http.Request) error {
			owner := m.keyOwner(r)
			if owner == "" {
				return apierr.New(403, "%s", notVerified)
			}
			b, err := reqbody.Read(r)
			if err != nil {
				return err
			}
			m.Keys.Hydrate(owner, r.Header.Get("Cookie"))
			// Kept in the person's browser unless they said not to.
			persist := true
			if p, has := b.M()["persist"]; has && p == false {
				persist = false
			}
			// A key with no base URL is the person's ACTIVATE key, one with
			// a base URL their endpoint; saving one leaves the other.
			if put {
				key := jsTrim(b.Str("key"))
				if key == "" {
					return apierr.New(400, "key required")
				}
				if err := m.Keys.SetPersist(owner, key, nil, nil, persist); err != nil {
					return apierr.New(400, "%s", err.Error())
				}
			} else {
				baseURL := modelkeys.NormalizeBaseURL(b.Get("baseUrl"))
				var stored *modelkeys.Cred
				if baseURL != nil {
					stored = m.Keys.ResolveEndpoint(owner)
				}
				key := jsTrim(b.Str("key"))
				if key == "" && baseURL != nil && stored != nil && stored.BaseURL != nil && *stored.BaseURL == *baseURL {
					key = stored.Key
				}
				if key == "" {
					return apierr.New(400, "key required")
				}
				opts, err := optionsFor(b, baseURL, stored)
				if err == nil {
					err = m.Keys.SetPersist(owner, key, baseURL, opts, persist)
				}
				if err != nil {
					return apierr.New(400, "%s", err.Error())
				}
				m.LLM.InvalidateProbes()
				m.listings.clear()
			}
			m.A.Providers.ForgetCredential(owner)
			if user(r) != nil {
				m.setKeyCookies(w, owner)
			}
			return reqbody.OK(w, m.statusFor(r, owner))
		})
	}
	h("POST /api/me/model-key", set(false))
	h("PUT /api/me/model-key", set(true))
	clear := guard(func(w http.ResponseWriter, r *http.Request) error {
		owner := m.keyOwner(r)
		if owner == "" {
			return apierr.New(403, "not verified")
		}
		// which: "endpoint" or "activate" removes that one and leaves the
		// other; without it, both go, as before.
		which := r.URL.Query().Get("which")
		if r.Body != nil && r.ContentLength != 0 {
			b, err := reqbody.Read(r)
			if err != nil {
				return err
			}
			if s, ok := b.Get("which").(string); ok && s != "" {
				which = s
			}
		}
		// A key the vault could not be read to remove goes from memory and
		// its cookies all the same, and the person is told it is still
		// saved (modelkeys.KeyStillSaved).
		var still error
		switch which {
		case "":
			still = m.Keys.Clear(owner)
		case "endpoint", "activate":
			m.Keys.Hydrate(owner, r.Header.Get("Cookie"))
			still = m.Keys.ClearOne(owner, which == "endpoint")
		default:
			return apierr.New(400, "which is endpoint or activate")
		}
		// The person removed the Studio's endpoint: piko's entry of it goes
		// too.
		if which != "activate" && owner == modelkeys.SingleOwner {
			m.removePikoEndpoint()
		}
		m.LLM.InvalidateProbes()
		m.listings.clear()
		m.A.Providers.ForgetCredential(owner)
		if user(r) != nil {
			if which == "" {
				clearKeyCookies(w)
			} else {
				m.setKeyCookies(w, owner)
			}
		}
		if still != nil {
			return still
		}
		return reqbody.OK(w, m.statusFor(r, owner))
	})
	h("POST /api/me/model-key/clear", clear)
	h("DELETE /api/me/model-key", clear)
	h("POST /api/me/model-key/share", guard(func(w http.ResponseWriter, r *http.Request) error {
		u := user(r)
		if u == nil {
			return apierr.New(403, "not verified")
		}
		return apierr.New(403, "A key is no longer shared with everyone here: each person uses their own ACTIVATE sign-in or key, under Settings, Accounts.")
	}))
	h("POST /api/me/model-key/unshare", guard(func(w http.ResponseWriter, r *http.Request) error {
		u := user(r)
		if u == nil {
			return apierr.New(403, "not verified")
		}
		if err := m.Keys.ClearShared(); err != nil {
			return err
		}
		return reqbody.OK(w, m.keyStatusPayload(u.ID))
	}))
	h("POST /api/me/model-key/test", guard(func(w http.ResponseWriter, r *http.Request) error {
		m.LLM.InvalidateProbes()
		m.listings.clear()
		owner := m.keyOwner(r)
		if owner == "" {
			return apierr.New(403, "not verified")
		}
		b, err := reqbody.Read(r)
		if err != nil {
			return err
		}
		m.Keys.Hydrate(owner, r.Header.Get("Cookie"))
		typed := jsTrim(b.Str("key"))
		baseURL := modelkeys.NormalizeBaseURL(b.Get("baseUrl"))
		// With a base URL the stored key is the person's endpoint's;
		// without one, the key chat uses.
		stored := m.Keys.Resolve(owner)
		if baseURL != nil {
			stored = m.Keys.ResolveEndpoint(owner)
		}
		if baseURL == nil && stored != nil {
			baseURL = stored.BaseURL
		}
		candidate := typed
		if candidate == "" && stored != nil && ptrEq(stored.BaseURL, baseURL) {
			candidate = stored.Key
		}
		var model *string
		if s, ok := b.Get("model").(string); ok {
			model = &s
		}
		tools := b.Get("tools") != false
		if candidate == "" {
			if stored != nil {
				where := "the platform"
				if stored.BaseURL != nil {
					where = *stored.BaseURL
				}
				bu := "null"
				if baseURL != nil {
					bu = *baseURL
				}
				return apierr.New(400, "enter the key for %s; the stored key is for %s", bu, where)
			}
			if !reqbody.Truthy(b.Get("key")) && !m.A.Cfg.AuthEnabled() {
				m.refreshAccess(r, 15000)
				h := m.LLM.Health(r.Context(), "", "", true, nil)
				return reqbody.OK(w, m.withToolCheck(r, h, "", "", nil, model, tools))
			}
			return apierr.New(400, "no key to test")
		}
		bu := ""
		if baseURL != nil {
			bu = *baseURL
			if !baseURLRe.MatchString(bu) {
				return apierr.New(400, "the base URL must start with http:// or https://")
			}
		}
		opts, err := optionsFor(b, baseURL, stored)
		if err != nil {
			return apierr.New(400, "%s", err.Error())
		}
		ep, _ := opts.(*modelkeys.Endpoint)
		h := m.LLM.Health(r.Context(), candidate, bu, true, ep)
		return reqbody.OK(w, m.withToolCheck(r, h, candidate, bu, ep, model, tools))
	}))
}

var baseURLRe = regexp.MustCompile(`(?i)^https?://[^/\s]+`)

func ptrEq(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

/* ---- suggestions ---- */

func (m *Module) suggestions(w http.ResponseWriter, r *http.Request) error {
	if !m.known() {
		m.toNode(w, r, "the viewer is identified by Node")
		return nil
	}
	id := r.URL.Query().Get("conversation")
	var c *conversations.Conversation
	if id != "" {
		// What to say next is for the one who may: another person's chat is
		// answered as one that is not there.
		c, _ = m.ownChat(r, id)
	}
	if c == nil {
		return reqbody.OK(w, reqbody.O("after", nil, "suggestions", []any{}))
	}
	label := func(id string) string {
		if m.Corpus != nil && m.Corpus.Reg != nil {
			if l, err := m.Corpus.Reg.Get(r.Context(), id, m.primaryLabel(), libraries.ViewerOf(userID(r))); err == nil && l.Label != "" {
				return l.Label
			}
		}
		return id
	}
	return reqbody.OK(w, SuggestNext(c, label))
}
