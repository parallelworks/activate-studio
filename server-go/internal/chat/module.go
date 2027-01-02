// Package chat is server/src/chat/routes.ts: the assistant's routes (the
// agent loop on POST /api/chat/stream, the model listing, the AI health
// line, the personal model key, next-step suggestions) over the
// conversations, model-key and gateway packages.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/bridge"
	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/extensions"
	"github.com/parallelworks/activate-studio/server-go/internal/libapi"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/mcpclient"
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
	"github.com/parallelworks/activate-studio/server-go/internal/workflows"
)

// KeyHeader carries the viewer's personal key, sealed, on each request
// passed to Node while Node still reads keys (credentials.ts mirrorFromGo).
const KeyHeader = "X-Studio-Model-Key"

func init() {
	bridge.RegisterPrivatePrefix("/internal/go-chat/")
	// What the Node the Go server spawns is told the Go server has taken:
	// the keys where the front verifies identity.
	bridge.RegisterNodeEnv("chat", func(string) map[string]string {
		out := map[string]string{}
		if m := Default; m != nil {
			if m.A.Cfg.AuthEnabled() && m.A.Cfg.FrontAuth {
				out["STUDIO_GO_MODEL_KEYS"] = "1"
			}
		}
		return out
	})
}

// Module is the track's state.
type Module struct {
	// startedAt is when this Studio started (app.StartedAt, which
	// internal/index writes as the folder permissions' InUse), the line
	// for closedSince where that is not known.
	startedAt time.Time
	// where is what each chat worked with and the place its person chose
	// for its writes (where.go).
	whereOnce sync.Once
	where     *chatTouches
	// windows is the context size an endpoint gives each model in its list
	// (llm.ReportedWindow), by windowKey (the endpoint's address and the
	// model id), as the last listing of that endpoint read it.
	windows sync.Map
	// endpointSizes is the sizes the Studio's own endpoint gives its
	// models, for piko's entry of it (pikoendpoint.go).
	endpointSizes endpointWindows
	A             *app.App
	Keys          *modelkeys.Store
	LLM           *llm.Client
	Conv          *conversations.Store
	Tools         Tools
	Convs         *conversations.Routes
	// Ext is the deployment's extensions (skills, agents, custom tools).
	Ext *extensions.Set
	// MCP is the client for the attached MCP servers.
	MCP  remoteTools
	mcp  *mcpclient.Client
	Plat Platform
	pf   *platform.Platform
	held *heldStore
	// made is which documents were made from which library file.
	made *renderStore
	// gone is the new chat each chat no longer there was kept in
	// (gonekept.go).
	gone goneKept
	// writeMu orders a write to a library file and a read of one as the
	// source of a document: tool calls of one round run side by side.
	writeMu sync.Mutex
	prompt  promptCache

	accessMu sync.Mutex
	// bridgeVisits is when each person's pw code session elsewhere last
	// reached the Studio's tools (mcpbridge.go).
	bridgeMu     sync.Mutex
	bridgeVisits map[string]bridgeVisit
	// bridgeReachK is whether each person's machines reach the Studio
	// (mcpreach.go).
	bridgeReachK *bridgeReachKept
	// bridgeBusy is whose setup runs now (mcpsetup.go); bridgeRunFn and
	// bridgeMachineFn stand in for pw ssh and the platform's machine list
	// in tests.
	bridgeBusy       map[string]bool
	bridgePrefStore  *bridgePrefStore
	bridgeRunFn      bridgeRunner
	bridgeMachineFn  bridgeMachineFn
	bridgeMachinesFn bridgeMachinesFn
	bridgeAttachFn   bridgeAttachFn
	bridgeReachFn    func(r *http.Request) (url, why string)
	bridgeClustersFn bridgeClustersFn
	// relays are the tools relays over pw ssh (toolsrelay.go),
	// toolsStudioID the id their entries name this Studio by, and
	// toolsRelaySpawnFn stands in for their pw ssh in tests.
	relays            *toolsRelays
	toolsStudioID     string
	toolsRelaySpawnFn toolsRelaySpawn
	access            Access

	listings *listingCache
	noCap    *noTokenCap
	rag      *ragState

	// pikoLists: ACTIVATE's models for piko's pickers (pikoactivatemodels.go).
	pikoLists pikoListings

	monitorMu sync.Mutex
	monitors  map[string]monitorCache // by viewerID
	// siteDefaults' answers per system, ten minutes each (tools.ts siteCache)
	siteMu    sync.Mutex
	siteCache map[string]siteCacheEntry
	// libs opens originals for read_original and read_kb_file (libapi.New).
	libOnce sync.Once
	libs    *libapi.Service

	// Corpus is the libraries and search pair the corpus tools read.
	Corpus *Corpus

	// The transfer tools' service (made by xferOf on first use) and the
	// viewer they act as (transfertools.go); approved and noted are the
	// assistant's transfers that ran and those whose note is written.
	xferMu     sync.Mutex
	xfer       *transfers.Service
	xferOf     func() *transfers.Service
	xferViewer func(r *http.Request) (transfers.Viewer, error)
	approved   map[string]bool
	noted      map[string]bool
	// notes holds a conversation's notes back while a reply streams there.
	notes *noteQueue
	// pw is pw code chat's state (pwcodechat.go).
	pw pwState
	// live is the Studio assistant's replies running now (liveturn.go).
	live liveTurns
	// harnesses are the outside harnesses a chat may be answered by, and
	// harnessTurns their replies running now (harnesschat.go).
	harnesses    []harnessEntry
	harnessTurns harnessTurns
}

// Default is the registered module.
var Default *Module

// New builds the module over a's configuration.
func New(a *app.App) *Module {
	m := &Module{A: a, startedAt: a.StartedAt()}
	if m.startedAt.IsZero() {
		m.startedAt = time.Now().Truncate(time.Millisecond)
	}
	m.Tools = goTools{m: m}
	m.access = *envAccess()
	m.Ext = extensions.New(a.Cfg.IndexBase, a.Cfg.ProjectRoot, a.Cfg.KBRoot)
	m.Ext.LeaveCorpus = a.FolderGateOn
	m.mcp = mcpclient.New(func() []json.RawMessage { return m.eff().McpServers })
	m.MCP = remoteTools{m.mcp}
	m.pf = platform.Of(a)
	m.Plat = m.pf
	// Whether pw code may run on Claude Code accounts here, for everything
	// that starts or changes a pw code session (pwcode.CreateSession) and
	// the routes that offer the accounts.
	pwcode.ClaudeCode = pwcode.NewClaudeCodePolicy(a.Cfg.IndexBase,
		func() string { return a.Settings.Effective().ClaudeCodeAccounts }, a.Settings.PersonalInstall)
	// Whether pw code is offered to a person is kept a minute; it is asked
	// again once their ACTIVATE sign-in or key changes, or the Studio's own.
	if m.pf != nil {
		m.pf.OnAccessChanged(func() { m.forgetPWCodeAvailability("") })
	}
	prev := a.Providers.CredentialChanged
	a.Providers.CredentialChanged = func(owner string) {
		m.forgetPWCodeAvailability(owner)
		if owner == modelkeys.SingleOwner {
			// Without sign-in the one person's answer is kept under "".
			m.forgetPWCodeAvailability("")
			m.followPikoEndpoint()
			// The Studio's own piko, started with the key saved under
			// Accounts or without it, stops once none of its turns runs,
			// to start again as the key now is (pwcode/accountskey.go).
			if s := pwSites(); s != nil && s.Daemon != nil {
				m.pw.bg.Go(func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					s.Daemon.SettleOwnKey(ctx)
				})
			}
		}
		if prev != nil {
			prev(owner)
		}
	}
	m.held = newHeldStore(a.Cfg.IndexBase)
	m.made = newRenderStore(a.Cfg.IndexBase)
	m.Keys = modelkeys.New(a.Cfg.IndexBase, a.Cfg.AuthEnabled)
	pikoinstall.Of(a).StudioEndpoint = m.studioEndpointForPiko
	pikoinstall.Of(a).EndpointWindows = m.endpointWindowsForPiko
	pikoinstall.Of(a).StartEndpoint = func(ctx context.Context) error {
		s := pwSites()
		if s == nil || !s.Daemon.EndpointsOn() {
			return errors.New("this Studio runs no piko for endpoints")
		}
		_, err := s.Daemon.EnsureEndpoint(ctx)
		return err
	}
	pikoinstall.Of(a).EndpointNotStarted = func() string {
		if s := pwSites(); s != nil {
			return s.Daemon.EndpointNotStarted()
		}
		return ""
	}
	pikoinstall.Of(a).EndpointIdle = func(ctx context.Context) bool {
		s := pwSites()
		return s == nil || s.Daemon.EndpointSessionsIdle(ctx)
	}
	// A removal of piko's entry that a stop came before is done now.
	if pk := pikoinstall.Of(a); pk.On() && !a.Cfg.AuthEnabled() {
		pk.RemoveNoted()
		// A key saved while its change could not reach piko (a stop came
		// before it) reaches piko now.
		pk.FollowAtStart(m.studioEndpointForPiko)
	}
	m.Keys.SignIn = func(sub string) string {
		if f := a.Providers.SignInKey; f != nil {
			return f(sub)
		}
		return ""
	}
	m.LLM = llm.New(m.gatewayBase, m.deploymentModelsKey)
	m.Conv = conversations.New(a.Cfg.IndexBase, a.Cfg.KBRoot, conversations.Hooks{
		Log: func(msg string) { a.Log.Warn(msg) },
	})
	m.listings = newListingCache()
	m.noCap = loadNoTokenCap(a.Cfg.IndexBase)
	m.Corpus = newCorpus(a)
	m.rag = newRagState(m)
	m.xferOf = func() *transfers.Service { return transfers.Of(a) }
	m.xferViewer = func(r *http.Request) (transfers.Viewer, error) { return transfers.ViewerOf(a, r) }
	m.approved, m.noted = map[string]bool{}, map[string]bool{}
	m.notes = newNoteQueue()
	m.hearPagesEnded()
	m.harnesses = m.outsideHarnesses()
	return m
}

func (m *Module) eff() settings.Effective {
	e := m.A.Settings.Effective()
	// A custom tool runs a command as the Studio's own account: on a
	// Studio with sign-in, only as its administrators last saved them.
	if !m.A.Settings.CustomToolsApproved(e) {
		e.CustomTools = []json.RawMessage{}
	}
	return e
}

// known is whether this server knows the viewer: with sign-in off there is
// one, and with the front verifying identity it is the front's.
func (m *Module) known() bool { return !m.A.Cfg.AuthEnabled() || m.A.Cfg.FrontAuth }

// user is req.user.
func user(r *http.Request) *auth.User { return auth.UserOf(r) }

func userID(r *http.Request) string {
	if u := user(r); u != nil {
		return u.ID
	}
	return ""
}

// viewerOf is approvals.ts's viewerOf.
func (m *Module) viewerOf(r *http.Request) *Viewer {
	if !m.A.Cfg.AuthEnabled() {
		name := os.Getenv("APP_USERNAME")
		if name == "" {
			name = "user"
		}
		return &Viewer{ID: "local", Name: name}
	}
	u := user(r)
	if u == nil || u.ID == "" {
		return nil
	}
	name := u.Username
	if name == "" {
		name = u.ID
	}
	return &Viewer{ID: u.ID, Name: name}
}

// cred is resolveUserCred(req.user?.id), after the key cookie's rehydration
// (main.ts's onRequest hook).
func (m *Module) cred(r *http.Request) *modelkeys.Cred {
	id := userID(r)
	if id != "" {
		m.Keys.Hydrate(id, r.Header.Get("Cookie"))
	}
	return m.Keys.ResolveOrSignIn(id)
}

// platformCred is the credential for the person's work on the platform
// (pw code, the platform's tools, workflows): their own sign-in, else
// their ACTIVATE key; never their endpoint's key.
func (m *Module) platformCred(r *http.Request) *modelkeys.Cred {
	id := userID(r)
	if id != "" {
		m.Keys.Hydrate(id, r.Header.Get("Cookie"))
	}
	return m.Keys.ResolvePlatform(id)
}

/* ---- the gateway and the deployment credential ---- */

func (m *Module) setAccess(a *Access) {
	if a == nil {
		return
	}
	m.accessMu.Lock()
	m.access = *a
	m.accessMu.Unlock()
}

func (m *Module) gatewayBase() string {
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	return m.access.GatewayBase
}

func (m *Module) contextName() *string {
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	return m.access.ContextName
}

// GatewayKey is the deployment's own credential (PW_API_KEY, else the pw
// CLI's), "" after Stop using the pw CLI. On a Studio several people use
// it is the administrator's and serves only housekeeping that acts as no
// person; work for a person uses deploymentModelsKey or platformKey. A key
// someone shared with the deployment is no longer used.
func (m *Module) GatewayKey() string {
	if m.pf != nil && m.pf.Stopped() {
		return ""
	}
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	return m.access.DeploymentKey
}

// deploymentModelsKey is the key a model call for a person without a
// credential of their own uses: on a Studio of one the owner's
// (GatewayKey); on a Studio several people use only an OpenAI-compatible
// endpoint the administrator set, never the administrator's ACTIVATE
// credential, so "" where the gateway is an ACTIVATE platform's.
func (m *Module) deploymentModelsKey() string {
	if !m.A.Cfg.AuthEnabled() {
		return m.GatewayKey()
	}
	if m.pf == nil || m.pf.PlatformGateway() {
		return ""
	}
	return m.GatewayKey()
}

// refreshAccess is ensureFreshAccess(ms) and a reread of the platform
// values Node holds.
func (m *Module) refreshAccess(r *http.Request, ms int) bool {
	a, err := m.Tools.Access(r, ms)
	m.setAccess(a)
	if err != nil || a == nil {
		return false
	}
	return a.Platform
}

func pwAPIKey() string {
	if k := os.Getenv("PW_API_KEY"); k != "" {
		return k
	}
	return os.Getenv("OPENAI_API_KEY")
}

/* ---- registration ---- */

// Register adds the track's routes and providers.
func Register(mux *http.ServeMux, a *app.App) {
	m := New(a)
	Default = m
	h := func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.Handle(pattern, apierr.Handler(a.Log, func(w http.ResponseWriter, r *http.Request) error {
			// A viewer at the Studio keeps their tools relays (toolsrelay.go).
			m.toolsRelayTouch(r)
			return fn(w, r)
		}))
	}
	m.Convs = &conversations.Routes{
		Store:         m.Conv,
		AuthEnabled:   a.Cfg.AuthEnabled,
		SharedHistory: func() bool { return m.eff().ChatSharedHistory },
		KeepUnsent:    m.keepUnsent,
		Held: func(r *http.Request, id string) []conversations.Holder {
			hs, _ := m.Tools.Held(r, id)
			return hs
		},
		Who: func(r *http.Request) (conversations.Who, bool) {
			if !m.known() {
				return conversations.Who{}, false
			}
			w := conversations.Who{}
			if u := user(r); u != nil {
				w.UserID, w.Username = u.ID, u.Username
			}
			if v := m.viewerOf(r); v != nil {
				w.ViewerID = v.ID
			}
			if a.Cfg.AuthEnabled() {
				w.Admin = mainlib.Admin(mainlib.Of(a, r))
			}
			return w, true
		},
		Renamed: m.chatRenamed,
		ToNode:  m.toNode,
	}
	codesessions.Listed, codesessions.Renamed = m.pageListed, m.pageRenamed
	codesessions.Gone, codesessions.Missing, codesessions.MissingNow = m.pageGone, m.pageMissing, m.missingNow
	m.Convs.Register(mux, h)
	m.chatSaveRoutes(h)
	m.liveRoutes(h)
	// The replies still running are stored at the stop (stopreplies.go).
	m.A.OnStopWait("chat replies", m.cutReplies, m.waitReplies)
	m.pwcodeRoutes(h)
	m.harnessRoutes(h)
	m.pwcodeContinueRoutes(h)
	m.pwcodeEndpointRoutes(h)
	m.policyRoutes(h)
	m.pwcodeProxyRoutes(h)
	m.scopeRoutes(h)
	m.pwcodeStartRoutes(h)
	m.pwcodeSignInRoutes(h)
	m.pwcodeDeviceRoutes(h)
	m.keyRoutes(h)
	h("GET /api/chat/models", m.models)
	h("GET /api/chat/allocations", m.allocations)
	h("GET /api/ai/health", m.health)
	h("GET /api/chat/suggestions", m.suggestions)
	h("POST /api/chat/stream", m.stream)
	h("GET /api/chat/tools", m.toolsRoute)
	h("GET /api/chat/tool-options", m.toolOptions)
	h("GET /api/settings/mcp-servers", m.mcpServers)
	h("POST /api/kb/label-suggestions", m.labelSuggestionsRoute)
	h("GET /api/rag/calls", m.ragCalls)
	h("GET /api/runs", m.runsRoute)
	h("GET /v1/models", m.v1Models)
	h("POST /v1/chat/completions", m.v1Completions)
	h("POST /api/mcp", m.mcpPost)
	h("GET /api/mcp", m.mcpGet)
	h("GET /api/mcp/bridge", m.bridgeRoute)
	h("POST /api/mcp/bridge/setup", m.bridgeSetup)
	h("POST /api/mcp/bridge/remove", m.bridgeRemove)
	h("POST /api/mcp/bridge/prefs", m.bridgeDecline)
	h("GET /api/mcp/bridge/machines", m.bridgeMachinesRoute)
	h("GET /api/mcp/bridge/setup.sh", m.bridgeScript)
	h("POST /api/mcp/bridge/reach", m.bridgeReachRoute)
	m.attachmentRoutes(h)

	a.Providers.GatewayConfigured = func(r *http.Request) bool { return m.GatewayKey() != "" }
	a.Providers.GatewayKey = m.GatewayKey
	a.Providers.Accounts = func(*http.Request) bool { return !m.Keys.Disabled() }
	// Work on the platform for a person runs with their ACTIVATE key,
	// never their endpoint's.
	a.Providers.OnOwnKey = m.Keys.OnKey
	a.Providers.PersonalCred = func(sub, cookieHeader string) (string, string, bool) {
		if sub != "" && cookieHeader != "" {
			m.Keys.Hydrate(sub, cookieHeader)
		}
		c := m.Keys.ResolveKey(sub)
		if c == nil {
			return "", "", false
		}
		return c.Key, "", true
	}
	platform.Of(a).ClearOwnKey = func(owner string) {
		var still error
		if m.Keys.ResolveKey(owner) != nil && m.Keys.ResolveEndpoint(owner) != nil {
			still = m.Keys.ClearOne(owner, false)
		} else {
			still = m.Keys.Clear(owner)
		}
		if still != nil {
			m.A.Log.Warn("a key removed at sign out is still saved", "owner", owner, "err", still.Error())
		}
		m.A.Providers.ForgetCredential(owner)
	}
	platform.Of(a).OwnKeys = func(r *http.Request, owner string) (key, endpoint *platform.Cred) {
		if owner != modelkeys.SingleOwner {
			m.Keys.Hydrate(owner, r.Header.Get("Cookie"))
		}
		of := func(c *modelkeys.Cred) *platform.Cred {
			if c == nil {
				return nil
			}
			out := &platform.Cred{Key: c.Key, BaseURL: c.Base()}
			if c.Endpoint != nil {
				out.Endpoint, _ = json.Marshal(c.Endpoint)
			}
			return out
		}
		return of(m.Keys.ResolveKey(owner)), of(m.Keys.ResolveEndpoint(owner))
	}
	// The MCP listing is Go's. Node's, which only its RAG proxy and /api/mcp
	// still read, drops itself when the saved server list changes
	// (mcpClient.ts) and otherwise expires within a minute, so Node is not
	// told.
	a.Providers.InvalidateMCP = m.mcp.Invalidate
	// The sessions the viewer's own chats run in are theirs on the Code page.
	a.Providers.AgentModel = m.agentModel
	a.Providers.OwnSessions = append(a.Providers.OwnSessions, func(r *http.Request) []string {
		out := []string{}
		for id := range m.ownChats(r) {
			out = append(out, id)
		}
		return out
	})
	a.Providers.PikoChatAt = m.pikoChatAt
	a.Providers.ConversationNote = m.Conv.AppendNote
	changed := a.Providers.Changed
	a.Providers.Changed = func(ctx context.Context, what ...string) {
		for _, w := range what {
			switch w {
			case "context":
				m.InvalidateContext()
			case "mcp":
				m.mcp.Invalidate()
			}
		}
		if changed != nil {
			changed(ctx, what...)
		}
	}
	a.AddBusyAs("a chat reply", func() bool { return a.StreamsInFlight() > 0 })

	// Node reads the viewer's key from Go while routes that use it remain
	// there; only where the front verifies identity does Go hold sessions.
	app.OnToNode(func(in, out *http.Request) {
		out.Header.Del(KeyHeader)
		if !a.Cfg.AuthEnabled() || !a.Cfg.FrontAuth {
			return
		}
		id := userID(in)
		if id == "" {
			return
		}
		m.Keys.Hydrate(id, in.Header.Get("Cookie"))
		if blob := m.Keys.SealedSession(id); blob != "" {
			out.Header.Set(KeyHeader, blob)
		} else {
			out.Header.Set(KeyHeader, "-")
		}
	})

	// The transfers the assistant started end with a note in their
	// conversation; listen before the server starts, so one approved
	// before a restart and ended by it is noted too.
	m.transfers()
	a.OnStart("chat: piko replies the chats lack", m.catchUpAtStart)
	a.OnStart("chat: personal key vault scrub", func(context.Context) {
		a.Log.Info("personal key vault scrub", "removed", m.Keys.ScrubPersonal())
	})
	// The platform values are Node's (access.ts); read them once Node is up
	// and then now and then, for the providers that have no request.
	a.OnStart("chat: platform values", func(ctx context.Context) {
		for {
			if a.NodeAPI != nil && !a.NodeFree() {
				r, _ := http.NewRequestWithContext(ctx, "GET", "/", nil)
				m.refreshAccess(r, 0)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
			}
		}
	})
}

// toNode hands a request to Node, marked as meant.
func (m *Module) toNode(w http.ResponseWriter, r *http.Request, why string) {
	m.A.Log.Info("chat: to node", "path", r.URL.Path, "why", why)
	m.A.Node().ServeHTTP(w, app.HandOff(r, why))
}

// runsRoute is GET /api/runs: the workflow runs the assistant launched,
// newest first, from the platform track's run registry.
func (m *Module) runsRoute(w http.ResponseWriter, r *http.Request) error {
	wf := workflows.Current()
	if wf == nil {
		m.toNode(w, r, "no run registry here")
		return nil
	}
	return reqbody.OK(w, reqbody.O("runs", wf.Runs.List(60)))
}

// noModelCredential is what a model call without a credential says.
func noModelCredential(shared bool) string {
	if shared {
		return "No model credential of your own. Sign in with ACTIVATE, or add an OpenAI-compatible endpoint, under Settings, Accounts."
	}
	return "No model credential. Sign in with ACTIVATE, or add an OpenAI-compatible endpoint, under Settings, Accounts."
}

// signInFirst is what it says where everyone uses models of their own
// (REQUIRE_PERSONAL_KEY).
const signInFirst = modelkeys.SignInFirst

// signInFirstFor is signInFirst, or sign in again for a person whose kept
// ACTIVATE sign-in stopped working.
func (m *Module) signInFirstFor(r *http.Request) string {
	if u := user(r); u != nil && m.A.Providers.SignInStopped != nil && m.A.Providers.SignInStopped(u.ID) != "" {
		return modelkeys.SignInAgain
	}
	return signInFirst
}

// noCredential is the one of them that holds for this Studio.
func (m *Module) noCredential(r *http.Request) string {
	if m.personalRequired(nil) {
		return m.signInFirstFor(r)
	}
	// On a Studio of one whose pw is signed in only to other platforms:
	// where, and what this Studio uses, as Settings, Accounts says it. Not
	// after Stop using the pw CLI: the Studio then reads none of pw's.
	if !m.A.Cfg.AuthEnabled() && !m.pf.Stopped() {
		var elsewhere *platform.SignedInElsewhere
		if _, err := m.pf.NoKeyContext(); errors.As(err, &elsewhere) {
			return elsewhere.Error()
		}
	}
	return noModelCredential(m.A.Cfg.AuthEnabled())
}
