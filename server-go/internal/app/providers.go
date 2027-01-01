package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/writehelper"
)

// Providers are the values the core routes (/api/config, /api/settings,
// the setup and extension routes) read from modules other tracks own. Each
// is a function so a track fills one with a single assignment in its
// Register function, for example
//
//	a.Providers.Libraries = func(r *http.Request, kbLabel, viewer string) ([]json.RawMessage, error) { ... }
//
// Until its owner is ported, each one asks the Node server behind the Go
// server for the same value through a route of Node's (the defaults
// below), so the answer's shape is exactly Node's. In Node-free mode the
// default is the plainest true answer there is, named in each comment.
type Providers struct {
	// Libraries is listLibraries(kbLabel, viewer).map(publicLibrary): the
	// libraries a viewer can read, as /api/config sends them. Owner:
	// libraries track. Node: /api/config's libraries. Node-free: the main
	// folder alone (primaryOnly).
	Libraries func(r *http.Request, kbLabel, viewer string) ([]json.RawMessage, error)
	// PlatformAvailable is workflowsTab.ts's platformAvailable(viewer).
	// Owner: platform track. Node: /api/config's platform. Node-free: false.
	PlatformAvailable func(r *http.Request, viewer string) bool
	// LocalCode is whether the Code page lists this host's own pw code
	// sessions: the platform not available to the viewer, and the host
	// offered as an agent site.
	// Owner: codesessions. Unset: false.
	LocalCode func(r *http.Request) bool
	// Accounts is whether the viewer can set up accounts of their own here
	// (Settings, Accounts: an ACTIVATE sign-in, key or pw CLI context, and
	// model endpoints): false where the deployment keeps no personal
	// credentials. Pages that need ACTIVATE then show, asking to sign in,
	// instead of hiding. Owner: chat track. Unset: false.
	Accounts func(r *http.Request) bool
	// PikoChatAt is where the viewer's chat on piko session id runs, from
	// the Studio's record of chats, as the terminal opens piko on it.
	// Owner: chat track. Unset: never known.
	PikoChatAt func(r *http.Request, id string) PikoPlace
	// OwnSessions are the pw code sessions the Studio started for the
	// viewer of r, one source for each part that starts them: chats
	// (chat), delegations (delegation) and standing agents (fleet). With
	// sign-in on, the Code page shows and answers only these on this
	// host's daemon, where every session runs as the Studio's account.
	// Unset: none.
	OwnSessions []func(r *http.Request) []string
	// AgentModel is the model a new agent session (delegated, or a
	// standing agent's) moves to from current, the model it was made on,
	// for the person of r: "" to stay. chosen is the model asked for, if
	// any. why says what the move was, for a note. The chat's rule for
	// its own pw code session: a platform model the person's AI
	// connection does not offer, or whose call just failed, moves to
	// chosen when offered, else the first model offered.
	AgentModel func(r *http.Request, current, chosen string) (pick, why string)
	// GatewayConfigured is chat/gateway.ts's gatewayConfigured(): a
	// deployment credential exists. Owner: chat track. Node: /api/settings's
	// deploymentCredential. Node-free: PW_API_KEY or OPENAI_API_KEY is set.
	GatewayConfigured func(r *http.Request) bool
	// GatewayKey is chat/gateway.ts's gatewayKey(), for a brand image on a
	// platform URL that needs the deployment's credential. Owner: chat
	// track. Default: PW_API_KEY, else OPENAI_API_KEY (no shared key or CLI
	// credential until the chat track lands).
	GatewayKey func() string
	// PersonalCred is credentials.ts's resolveUserCred(sub), for work that
	// goes on without a request (a remote build followed in the
	// background): the user's key and its base URL, ok false for none. A
	// cookieHeader rehydrates the session first, as main.ts's onRequest hook
	// does. Owner: chat track. Default: nil, none known.
	PersonalCred func(sub, cookieHeader string) (key, baseURL string, ok bool)
	// SharedReadCheck reads the top of the shared library as owner (an
	// administrator), on its system through their own sign-in, and runs
	// GUFI from gufiDir there; with indexRoot, it reads the index's top
	// with it too. nil for a reading that works; else an error with the
	// sentence that says which part failed and what to do. gufiWhy is why
	// there is no gufiDir, when it is ""; with neither, GUFI and the index
	// are left out of the reading. Owner: libraries track
	// (internal/libapi), for the shared library following its folders'
	// permissions. Default: nil, none.
	SharedReadCheck func(ctx context.Context, owner, gufiDir, gufiWhy, indexRoot string) error
	// PeopleGufi is the folder of the GUFI programs people's own accounts
	// run on the shared library's index while it follows its folders'
	// permissions, asked at each reading: the Studio's own where every
	// account may run it, else the copy beside the index once it is made
	// and in step. "" where there is none, with why (for administrators),
	// and making while it is being made. Owner: index. Default: nil, the
	// Studio's own.
	PeopleGufi func() (dir, why string, making bool)
	// OnOwnKey calls fn with the person each time their own ACTIVATE key
	// is set in this Studio's memory: saved, or back from their browser
	// with a request after a restart. nil where keys are not kept here.
	OnOwnKey func(fn func(owner string))
	// SignInKey is the access token of the person's own pw CLI sign-in,
	// made through the Studio (internal/personal), "" for none. Work on the
	// person's clusters and their model calls prefer it to a pasted key; an
	// endpoint they chose still serves models. Owner: personal. Default:
	// nil, none.
	SignInKey func(sub string) string
	// SignInOwner is whose sign-in issued key, "" for a key no sign-in
	// issued (internal/personal).
	SignInOwner func(key string) string
	// SignInStopped is why the person's kept sign-in stopped working (the
	// pw CLI could not renew it, or the platform refused its token), ""
	// while it works or with none (internal/personal).
	SignInStopped func(sub string) string
	// SpaceFolder is owner's own space, My library: the site it is on
	// and its folder there; "" and "" for none.
	SpaceFolder func(owner string) (site, folder string)
	// CloudWhere is what is known of the cluster site for key's owner:
	// whether it is a cloud cluster, their home there, and a folder of
	// theirs on storage that outlives it (userlibs, cloud-home); nil where
	// nothing is known.
	CloudWhere func(ctx context.Context, site, key string) *cloudhome.Where
	// WriteShares is who the library at an index root is shared with for
	// writing, as ACL entries name them (user:bob, group:team).
	WriteShares func(indexRoot string) []string
	// LibraryWriter is the write helper for the library at an index root,
	// on the system site over a session of key's, sent there when it is not
	// yet (userlibs.writeTool).
	LibraryWriter func(ctx context.Context, indexRoot, site, key string) writehelper.Tool
	// SpaceChanged queues the index build of a person's space (a library
	// written as them, named by its index root) after a transfer changed
	// its files, as a write from the Library does. viewer is the signed-in
	// user ("" with sign-in off) and key the platform key the transfer
	// reached the space with. Owner: libraries track. Default: nil.
	SpaceChanged func(viewer string, authOn bool, key, indexRoot string)
	// SpaceAccount refuses a key that reaches another cluster account than
	// the one the space was made for, as a write from the Library is
	// refused. Owner: libraries track. Default: nil, no check.
	SpaceAccount func(ctx context.Context, viewer string, authOn bool, key, indexRoot string) error
	// InvalidateMCP is mcpClient.ts's invalidateRemote(), after a settings
	// write. Owner: chat track. Node rereads its MCP status when the
	// settings file changes (mcpClient.ts), so the default does nothing.
	InvalidateMCP func()
	// ConversationNote is conversations.ts's appendConversationNote: a note
	// added to a conversation (the run watcher's, runs.ts), false when the
	// conversation is not stored. Owner: chat track. Default: nothing is
	// stored, false.
	ConversationNote func(conversationID, content string) bool
	// StopRagEndpoint is ragEndpoint.ts's stopRagEndpoint(), when the RAG
	// proxy is turned off. Owner: platform track. Node: POST
	// /api/rag/endpoint/stop. Node-free: nothing runs, so nothing.
	StopRagEndpoint func(r *http.Request)
	// GufiLogInfo is gufiLog.ts's gufiLogInfo(): {path, bytes}. Owner:
	// libraries track (gufi). Default: read here, it is one stat.
	GufiLogInfo func() any

	// SetupIndexState is what /api/setup/status reads from indexing.ts and
	// gufi.ts: the whole-folder build running or queued (currentBuild(),
	// JSON null for none), an earlier index of the folder
	// (earlierIndexOf(KB_ROOT), asked only when not indexed), and, with
	// files, the number of files indexed (corpusStats().files). Owner:
	// index track. Node: /api/setup/status. Node-free: no build, no
	// earlier index, files unknown.
	SetupIndexState func(r *http.Request, indexed, files bool) (SetupIndex, error)
	// StartBuild is indexing.ts's startBuild(): the whole-folder build, or
	// the one running. Owner: index track. Node: POST /api/index/build.
	// Node-free: a 501.
	StartBuild func(r *http.Request) (json.RawMessage, error)
	// IndexDir is indexing.ts's incrementalIndexDir(rel). Owner: index
	// track. Node: POST /api/index/dir. Node-free: nothing (the sweep
	// finds it).
	IndexDir func(r *http.Request, rel string) error
	// ApplyLabels is tags.ts's applyTagsCore(paths, add, remove) on the
	// main folder. Owner: files track. Node: POST /api/kb/tags.
	// Node-free: nothing (labels are optional where they are used).
	ApplyLabels func(ctx context.Context, r *http.Request, paths, add, remove []string) error
	// IndexDirMS is incrementalIndexDir(rel) with how long it took, which
	// the file routes answer with (indexMs). Owner: index track. Node: the
	// bridge (bridge.go). Node-free: nothing, 0 ms.
	IndexDirMS func(ctx context.Context, rel string) (ms int64, err error)
	// IndexRootDB is indexing.ts's indexRootDb(): the files directly under
	// the main folder. Owner: index track. Node: the bridge. Node-free:
	// nothing, 0 ms.
	IndexRootDB func(ctx context.Context) (ms int64, err error)
	// Changed says what derived state is stale after the files track
	// changed files or labels without an index job: "dbList" (gufi.ts's
	// invalidateDbList), "context" (chat/context.ts's invalidateContext),
	// "tagMaps" (tags.ts's invalidateTagMaps). Owners: the libraries
	// (gufi), chat and files tracks. Node: the bridge. Node-free: nothing.
	Changed func(ctx context.Context, what ...string)
	// CredentialChanged says a person signed out of the platform, or set
	// or cleared their own key, so what was kept from reading as them goes
	// (the Library's listings of their own libraries). Owner: the libraries
	// track; nil for none.
	CredentialChanged func(owner string)
}

// ForgetCredential calls CredentialChanged when it is set.
func (p *Providers) ForgetCredential(owner string) {
	if p.CredentialChanged != nil && owner != "" {
		p.CredentialChanged(owner)
	}
}

// SetupIndex is the index state /api/setup/status shows.
type SetupIndex struct {
	Job          json.RawMessage // the build, or null
	EarlierIndex json.RawMessage // {builtAt} or null
	Files        *int
}

// Unported is the error a provider without an owner returns in Node-free
// mode where there is no plain answer; routes turn it into a 501.
type Unported struct{ What string }

func (e *Unported) Error() string { return e.What + " is not ported to Go yet" }

func defaultProviders(a *App) Providers {
	p := Providers{
		GatewayKey: func() string {
			if k := os.Getenv("PW_API_KEY"); k != "" {
				return k
			}
			return os.Getenv("OPENAI_API_KEY")
		},
		InvalidateMCP:    func() {},
		ConversationNote: func(string, string) bool { return false },
		GufiLogInfo: func() any {
			// gufiLog.ts: LOG_DIR/gufi-commands.log, LOG_DIR being
			// STUDIO_DATA_DIR/logs, else INDEX_BASE/logs (indexLog.ts).
			file := filepath.Join(LogDir(a.Cfg.IndexBase), "gufi-commands.log")
			var bytes int64
			if st, err := os.Stat(file); err == nil {
				bytes = st.Size()
			}
			return map[string]any{"path": file, "bytes": bytes}
		},
	}
	free := freeProviders(a, p)
	node := nodeProviders(a, p)
	// Node may be attached after the routes are registered (main.go starts
	// it once every module has added its environment), so the choice is
	// made at each call.
	on := func() *Node { return a.nodeAPI() }
	p.Libraries = func(r *http.Request, l, v string) ([]json.RawMessage, error) {
		if on() != nil {
			return node.Libraries(r, l, v)
		}
		return free.Libraries(r, l, v)
	}
	p.PlatformAvailable = func(r *http.Request, v string) bool {
		if on() != nil {
			return node.PlatformAvailable(r, v)
		}
		return free.PlatformAvailable(r, v)
	}
	p.GatewayConfigured = func(r *http.Request) bool {
		if on() != nil {
			return node.GatewayConfigured(r)
		}
		return free.GatewayConfigured(r)
	}
	p.StopRagEndpoint = func(r *http.Request) {
		if on() != nil {
			node.StopRagEndpoint(r)
		}
	}
	p.SetupIndexState = func(r *http.Request, indexed, files bool) (SetupIndex, error) {
		if on() != nil {
			return node.SetupIndexState(r, indexed, files)
		}
		return free.SetupIndexState(r, indexed, files)
	}
	p.StartBuild = func(r *http.Request) (json.RawMessage, error) {
		if on() != nil {
			return node.StartBuild(r)
		}
		return free.StartBuild(r)
	}
	p.IndexDir = func(r *http.Request, rel string) error {
		if on() != nil {
			return node.IndexDir(r, rel)
		}
		return free.IndexDir(r, rel)
	}
	p.ApplyLabels = func(ctx context.Context, r *http.Request, paths, add, remove []string) error {
		if on() != nil {
			return node.ApplyLabels(ctx, r, paths, add, remove)
		}
		return free.ApplyLabels(ctx, r, paths, add, remove)
	}
	p.IndexDirMS = func(ctx context.Context, rel string) (int64, error) {
		if on() != nil {
			return node.IndexDirMS(ctx, rel)
		}
		return free.IndexDirMS(ctx, rel)
	}
	p.IndexRootDB = func(ctx context.Context) (int64, error) {
		if on() != nil {
			return node.IndexRootDB(ctx)
		}
		return free.IndexRootDB(ctx)
	}
	p.Changed = func(ctx context.Context, what ...string) {
		if on() != nil {
			node.Changed(ctx, what...)
		}
	}
	return p
}

// freeProviders are the defaults with no Node: the plainest true answers.
func freeProviders(a *App, p Providers) Providers {
	p.Libraries = func(r *http.Request, kbLabel, viewer string) ([]json.RawMessage, error) {
		return []json.RawMessage{a.primaryOnly(kbLabel)}, nil
	}
	p.PlatformAvailable = func(*http.Request, string) bool { return false }
	p.GatewayConfigured = func(*http.Request) bool { return p.GatewayKey() != "" }
	p.StopRagEndpoint = func(*http.Request) {}
	p.SetupIndexState = func(*http.Request, bool, bool) (SetupIndex, error) {
		return SetupIndex{Job: json.RawMessage("null"), EarlierIndex: json.RawMessage("null")}, nil
	}
	p.StartBuild = func(*http.Request) (json.RawMessage, error) { return nil, &Unported{"the index build"} }
	p.IndexDir = func(*http.Request, string) error { return nil }
	p.ApplyLabels = func(context.Context, *http.Request, []string, []string, []string) error { return nil }
	p.IndexDirMS = func(context.Context, string) (int64, error) { return 0, nil }
	p.IndexRootDB = func(context.Context) (int64, error) { return 0, nil }
	p.Changed = func(context.Context, ...string) {}
	return p
}

// nodeProviders are the defaults with Node behind: Node's own answers.
func nodeProviders(a *App, p Providers) Providers {
	n := a.nodeAPI
	p.Libraries = func(r *http.Request, _, _ string) ([]json.RawMessage, error) {
		var c struct {
			Libraries []json.RawMessage `json:"libraries"`
		}
		err := n().Do(r, "GET", "/api/config", nil, &c)
		return c.Libraries, err
	}
	p.PlatformAvailable = func(r *http.Request, _ string) bool {
		var c struct {
			Platform bool `json:"platform"`
		}
		return n().Do(r, "GET", "/api/config", nil, &c) == nil && c.Platform
	}
	p.GatewayConfigured = func(r *http.Request) bool {
		var c struct {
			DeploymentCredential bool `json:"deploymentCredential"`
		}
		return n().Do(r, "GET", "/api/settings", nil, &c) == nil && c.DeploymentCredential
	}
	p.StopRagEndpoint = func(r *http.Request) {
		if err := n().Do(r, "POST", "/api/rag/endpoint/stop", map[string]any{}, nil); err != nil {
			a.Log.Warn("rag endpoint stop", "err", err.Error())
		}
	}
	p.SetupIndexState = func(r *http.Request, indexed, files bool) (SetupIndex, error) {
		q := "/api/setup/status"
		if files {
			q += "?files=1"
		}
		var s struct {
			Primary struct {
				Files        *int            `json:"files"`
				EarlierIndex json.RawMessage `json:"earlierIndex"`
			} `json:"primary"`
			Job json.RawMessage `json:"job"`
		}
		if err := n().Do(r, "GET", q, nil, &s); err != nil {
			return SetupIndex{}, err
		}
		out := SetupIndex{Job: orNull(s.Job), EarlierIndex: orNull(s.Primary.EarlierIndex), Files: s.Primary.Files}
		return out, nil
	}
	p.StartBuild = func(r *http.Request) (json.RawMessage, error) {
		var job json.RawMessage
		err := n().Do(r, "POST", "/api/index/build", map[string]any{}, &job)
		return job, err
	}
	p.IndexDir = func(r *http.Request, rel string) error {
		return n().Do(r, "POST", "/api/index/dir", map[string]any{"path": rel}, nil)
	}
	p.ApplyLabels = func(ctx context.Context, r *http.Request, paths, add, remove []string) error {
		if remove == nil {
			remove = []string{}
		}
		return n().Do(r, "POST", "/api/kb/tags", map[string]any{"paths": paths, "add": add, "remove": remove}, nil)
	}
	b := newBridge(func() *url.URL { return n().Base })
	p.IndexDirMS = func(ctx context.Context, rel string) (int64, error) { return b.index(ctx, "dir", rel) }
	p.IndexRootDB = func(ctx context.Context) (int64, error) { return b.index(ctx, "root", "") }
	p.Changed = func(ctx context.Context, what ...string) { b.changed(ctx, what) }
	return p
}

func orNull(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return b
}

// primaryOnly is the main folder as publicLibrary writes it, for Node-free
// mode before the libraries track lands: indexed once its index has a
// db.db at its root, with no vectors claimed, no meaning or depth setting
// and no format note.
func (a *App) primaryOnly(kbLabel string) json.RawMessage {
	_, err := os.Stat(filepath.Join(a.Cfg.GufiIndex, "db.db"))
	indexed := err == nil
	b, _ := json.Marshal(struct {
		ID         string `json:"id"`
		Label      string `json:"label"`
		Primary    bool   `json:"primary"`
		Writable   bool   `json:"writable"`
		Pinned     bool   `json:"pinned"`
		Source     bool   `json:"source"`
		Caps       any    `json:"caps"`
		Site       any    `json:"site"`
		Meaning    any    `json:"meaning"`
		Depth      any    `json:"depth"`
		FormatNote any    `json:"formatNote"`
	}{"kb", kbLabel, true, true, true, true, map[string]bool{"index": indexed, "fullText": indexed, "vectors": false}, nil, nil, nil, nil})
	return b
}

// LogDir is indexLog.ts's LOG_DIR: where the Studio's logs go, the data
// folder's, else beside the index.
func LogDir(indexBase string) string {
	if d := os.Getenv("STUDIO_DATA_DIR"); d != "" {
		return filepath.Join(d, "logs")
	}
	return filepath.Join(indexBase, "logs")
}

// SessionsOf is the set of pw code sessions the Studio started for the
// viewer of r (OwnSessions).
func (p *Providers) SessionsOf(r *http.Request) map[string]bool {
	out := map[string]bool{}
	for _, f := range p.OwnSessions {
		for _, id := range f(r) {
			if id != "" {
				out[id] = true
			}
		}
	}
	return out
}

// NoOwnKey is SharedReadCheck's failure where the person has no ACTIVATE key
// of their own in this Studio's memory now: after a restart, one kept in
// their browser comes back with their next request (Providers.OnOwnKey).
type NoOwnKey struct{ Err error }

func (e *NoOwnKey) Error() string { return e.Err.Error() }
func (e *NoOwnKey) Unwrap() error { return e.Err }

// PikoPlace is where a person's piko chat runs, for the Studio's terminal
// (internal/terminal/piko.go). Known is false where no chat of theirs has
// the session. On this computer, Name is "". Elsewhere Name is the
// machine's, and Resource is set for a cluster the Studio drives the chat
// on over pw ssh (pwcode's bridge), which the terminal reaches there as the
// person; a relayed chat, or one on a host over plain ssh, has none.
type PikoPlace struct {
	Known    bool
	Name     string
	Resource string
}
