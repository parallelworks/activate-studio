// Package platform is the Studio's reach to ACTIVATE, shared by every Go
// route that acts on the platform: the pw CLI (where it is, running it with
// the environment and --context handling Node uses), the CLI's contexts and
// the choice of one (access.ts), renewing a sign-in through `pw auth token`
// (the pw-token dependency), the deployment's platform credential, the
// platform API, GitHub, and the platform's reachability. It ports
// server/src/access.ts, the pw CLI part of config.ts, platformRecords.ts,
// workspace.ts and net.ts.
//
// One Platform serves a process. Its state is the Node module state of
// those files: the chosen context (INDEX_BASE/access.json), the CLI
// location (INDEX_BASE/pw-cli.json), renewed tokens and renewal errors, and
// the reachability cache. Files are Node's, in Node's formats.
package platform

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/pwhome"
)

// Options configure a Platform.
type Options struct {
	IndexBase string
	KBRoot    string
	// LookupEnv is os.LookupEnv; tests replace it. The environment is read
	// as Node reads process.env: some values once at start, others on use.
	LookupEnv func(string) (string, bool)
	Log       *slog.Logger
	// AuthEnabled is the Go front's authEnabled(); nil when the front does
	// not verify identity (then the Node bridge says whether Node does).
	AuthEnabled func() bool
	// Home is os.UserHomeDir(); tests replace it.
	Home string
}

// Platform is one process's platform state.
type Platform struct {
	// accessHooks are told when the Studio's own access changes.
	accessMu    sync.Mutex
	accessHooks []func()

	indexBase, kbRoot string
	lookup            func(string) (string, bool)
	log               *slog.Logger
	home              string
	authEnabled       func() bool
	foldersOn         func() bool

	// SignInKey is the access token of a person's own sign-in made through
	// the Studio, "" for none (internal/personal sets it).
	SignInKey func(owner string) string
	// SignInStopped is why a person's kept sign-in stopped working, ""
	// while it works or with none (internal/personal).
	SignInStopped func(owner string) string
	// OwnKeys is the person's ACTIVATE key and their own model endpoint as
	// the Studio's key store holds them (owner is SingleOwner with sign-in
	// off), each nil when absent; set by the chat track, where the keys are
	// kept, so the viewer and every route read the same two.
	OwnKeys func(r *http.Request, owner string) (key, endpoint *Cred)
	// ClearOwnKey removes the one owner's stored ACTIVATE key where the Go
	// server keeps the keys: only that key when an endpoint is kept beside
	// it, else what is stored. Nil leaves it to Node (AccessChanged).
	ClearOwnKey func(owner string)

	// startupContext is PW_CONTEXT as the server started with it, which
	// following the CLI restores.
	startupContext string

	mu sync.Mutex
	// pw CLI location: findPwCli's PW_CLI and PW_CLI_SOURCE.
	cliPath   string
	cliSource string
	// cliFound: pw was found once since the Studio started (FindCLI).
	cliFound bool
	cliInfo  *cliInfoCache
	// The chosen context (access.json), read at start and written by Choose.
	chosen string
	// Stop using the pw CLI (access.json's stopped).
	stopped bool
	// choiceUnread is why access.json could not be read, "" where it was
	// (or is not there): the computer's credentials are then not used,
	// and nothing is written over it.
	choiceUnread string
	// Gateway: the base URL as Node's GATEWAY_BASE, a live binding moved
	// by syncGateway.
	gatewayFromEnv bool
	gatewayBase    string
	apiKey         string // PW_API_KEY ?? OPENAI_API_KEY

	store  *storeCache
	tokens *tokenState
	reach  *reachState
	login  *loginSlot
	// groupsOf is people's ACTIVATE groups as last asked (groups.go).
	groupsOf groupCache

	node     *NodeBridge
	nodeOf   func() *NodeBridge
	ownsJobs bool
}

// New makes the platform state for a process: it reads the choice and the
// CLI's location as Node's modules do when they load.
func New(o Options) *Platform {
	if o.LookupEnv == nil {
		o.LookupEnv = os.LookupEnv
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Home == "" {
		o.Home, _ = os.UserHomeDir()
	}
	p := &Platform{
		indexBase: o.IndexBase, kbRoot: o.KBRoot, lookup: o.LookupEnv, log: o.Log, home: o.Home,
		authEnabled: o.AuthEnabled,
		store:       &storeCache{}, tokens: newTokenState(), reach: &reachState{}, login: &loginSlot{},
	}
	p.startupContext = p.Getenv("PW_CONTEXT")
	if v, ok := p.lookupFirst("PW_API_KEY", "OPENAI_API_KEY"); ok {
		p.apiKey = v
	}
	p.initGateway()
	p.FindCLI()
	p.chosen, p.stopped, p.choiceUnread = p.loadChoice()
	p.markChoiceRead()
	p.syncGateway()
	return p
}

// Getenv is process.env[k] || ”.
func (p *Platform) Getenv(k string) string {
	v, _ := p.lookup(k)
	return v
}

// lookupFirst is `env.a ?? env.b`: the first that is set, even to "".
func (p *Platform) lookupFirst(keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := p.lookup(k); ok {
			return v, true
		}
	}
	return "", false
}

// IndexBase is INDEX_BASE.
func (p *Platform) IndexBase() string { return p.indexBase }

// KBRoot is KB_ROOT.
func (p *Platform) KBRoot() string { return p.kbRoot }

// Log is the platform's logger.
func (p *Platform) Log() *slog.Logger { return p.log }

// SetNode connects the Node bridge (nil without a Node server).
func (p *Platform) SetNode(n *NodeBridge) { p.mu.Lock(); p.node = n; p.mu.Unlock() }

// Node is the Node bridge, or nil.
func (p *Platform) Node() *NodeBridge {
	p.mu.Lock()
	n, of := p.node, p.nodeOf
	p.mu.Unlock()
	if n == nil && of != nil {
		return of()
	}
	return n
}

// AuthEnabled says people sign in to this Studio (several people use it).
func (p *Platform) AuthEnabled() bool { return p.authEnabled != nil && p.authEnabled() }

// noSignInHome is an empty folder for a CLI run with no sign-in.
func (p *Platform) noSignInHome() string {
	d := filepath.Join(os.TempDir(), "studio-pw-no-sign-in-"+strconv.Itoa(os.Getuid()))
	_ = os.MkdirAll(d, 0o700)
	return d
}

// PWContext is what Node's process.env.PW_CONTEXT holds: the chosen
// context, else the one the server started with, else unset (applyEnv).
func (p *Platform) PWContext() string {
	if c := p.ChosenContext(); c != "" {
		return c
	}
	return p.startupContext
}

// Environ is the environment a child process gets: this process's, with
// PW_CONTEXT as Node's applyEnv leaves it, and over that set (a value of
// "" removes the variable, as nodeproc.Environ).
func (p *Platform) Environ(set map[string]string) []string {
	return p.EnvironFor(set, false)
}

// EnvironAsDeployment is Environ for the Studio's housekeeping that acts
// as the deployment (ExecOptions.AsDeployment).
func (p *Platform) EnvironAsDeployment(set map[string]string) []string {
	return p.EnvironFor(set, true)
}

// EnvironFor is Environ. A CLI run for a person carries their PW_API_KEY;
// without one, on a Studio several people use or after Stop using the
// pw CLI, it runs with no sign-in at all (an empty home and credentials
// folder, no PW_API_KEY), so it cannot act with the deployment's.
func (p *Platform) EnvironFor(set map[string]string, asDeployment bool) []string {
	over := map[string]string{"PW_CONTEXT": p.PWContext()}
	if over["PW_CONTEXT"] == "" {
		// Never the CLI's current context, which can be another platform's.
		over["PW_CONTEXT"] = p.StudioContext()
	}
	if h := p.StudioHost(); set["PW_API_KEY"] != "" && h != "" && p.httpsPlatform() {
		// A credential that names no platform goes to the Studio's.
		over["PW_PLATFORM_HOST"] = h
	}
	for k, v := range set {
		over[k] = v
	}
	_, ownHome := set["HOME"]
	if !ownHome && set["PW_API_KEY"] == "" && (p.AuthEnabled() && !asDeployment || p.Stopped()) {
		none := p.noSignInHome()
		over["HOME"], over["PW_CREDENTIALS_DIR"], over["PW_API_KEY"], over["OPENAI_API_KEY"], over["PW_CONTEXT"] = none, none, "", "", ""
	}
	// A person's credential runs the CLI in their own home (internal/pwhome).
	if _, ok := set["HOME"]; !ok {
		if h := pwhome.Of(set["PW_API_KEY"]); h != "" {
			over["HOME"] = h
		}
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+len(over))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := over[k]; ok {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range over {
		if v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}
