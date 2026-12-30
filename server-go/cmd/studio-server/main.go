// Command studio-server is the Go server of ACTIVATE Studio. It listens on
// HOST:PORT as the Node server does, answers the routes ported to Go, serves
// web/dist, and passes every other request to the Node server: one at
// STUDIO_NODE_URL, or one it starts itself with STUDIO_NODE_SPAWN=1.
// See docs/GO-PORT.md.
package main

import (
	"context"
	"errors"
	"github.com/parallelworks/activate-studio/server-go/internal/bridge"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/netx"
	"github.com/parallelworks/activate-studio/server-go/internal/nodeproc"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
	"github.com/parallelworks/activate-studio/server-go/internal/server"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
	"github.com/parallelworks/activate-studio/server-go/internal/version"
)

func main() {
	if code, ok := dispatchSubcommand(); ok {
		os.Exit(code)
	}
	os.Exit(run())
}

func logLevel(v string) slog.Level {
	switch v {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

func run() int {
	cfg, err := config.Load(nil)
	if err != nil {
		slog.Error("config", "err", err.Error())
		return 2
	}
	// The stage's file is this server's alone: a Studio server started from
	// one of its terminals, or by piko, would otherwise clear it at its
	// start and write its own there.
	os.Unsetenv(app.StopStageEnv)
	// The Windows shell's stop: its pipe as stdin ends (stopstdin.go).
	stopOnStdin := takeStopOnStdin()
	opts := &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)}
	var handler slog.Handler = slog.NewJSONHandler(os.Stderr, opts)
	if cfg.LogFormat == "text" {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}
	log := slog.New(handler)

	// netStart.ts and stateStart.ts: how the server reaches out, then the
	// state's format, before anything reads settings or conversations
	// (and before Node starts, which checks it again and finds it done).
	log.Info(netx.Setup().Line())
	ver := version.Of(cfg.ProjectRoot).Version
	// Whether the folder was ever started on, before Reconcile marks it
	// (the updates channel of a first start, internal/updates/firstchannel.go).
	firstStart := state.Dir{Base: cfg.IndexBase}.FirstStart()
	if _, err := (state.Dir{Base: cfg.IndexBase, Log: func(m string) { log.Info(m) }}).Reconcile(ver, func(m string) { log.Info(m) }); err != nil {
		log.Warn("state: the state format could not be checked: " + err.Error())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, stopFromStdin := context.WithCancelCause(ctx)
	defer stopFromStdin(nil)
	if stopOnStdin {
		if stdinIsPipe(os.Stdin) {
			// Windows asks the shell's programs to end at sign-out before
			// this one, which it reaches last (stopstdin_windows.go).
			shutDownLast(log)
			watchStdin(os.Stdin, stopFromStdin, log)
		} else {
			log.Warn(stopOnStdinEnv + " is set but stdin is not a pipe; the server stops on a signal only")
		}
	}

	// The Studio's memory limit, from Settings, Indexing where an
	// administrator set it there, else the deployment's: Govern keeps the
	// server and what it starts under it, and follows a change at once.
	memlimit.Init(filepath.Join(cfg.IndexBase, "memory-limit"))
	if err := memlimit.Err(); err != nil {
		log.Warn("memory limit: " + err.Error() + "; the Studio runs without one")
	}
	memlimit.KeepTemp(cfg.IndexBase, log)
	// The values files of walks too long for a command line here that a
	// stop left behind (internal/search, commandline.go).
	search.SweepWalkValues(cfg.IndexBase)
	// On macOS, the index's programs a Studio of this data folder that was
	// killed left running, before this one takes the index lock.
	memlimit.EndLeftIndexWriters(log, cfg.IndexBase, false)
	// An earlier server's stop stage, so that it never stands for this
	// server's stop (internal/app, stopstage.go).
	app.ClearStopStage(cfg.StopStage)
	go memlimit.Govern(ctx, log)

	front, nodeEnv, err := identityFront(cfg, log)
	if err != nil {
		log.Error("auth", "err", err.Error())
		return 2
	}
	if front != nil {
		if front.Handoff != nil {
			defer front.Handoff.Close()
		}
		go front.Run(ctx)
	}

	// The App and every track's routes first, so each module has added
	// what a Node it fronts needs (bridge.RegisterNodeEnv) before Node
	// starts; Node is attached once it is up.
	a := app.New(cfg, log, nil, nil)
	a.FirstStart = firstStart
	// The embedding endpoint is a feature preview: off, the store answers
	// as if none were set up.
	embedendpoint.Enabled = func() bool { return a.Settings.Effective().EmbedEndpointPreview }
	embed.Tiling = embedendpoint.Enabled
	fsrv := server.NewWithApp(cfg, log, a, nil, front)

	var node *url.URL
	var proc *nodeproc.Proc
	switch {
	case cfg.NodeOff:
		log.Info("Node-free mode (STUDIO_NODE=off): routes not ported to Go answer 501")
	case cfg.NodeURL != "":
		if node, err = url.Parse(cfg.NodeURL); err != nil || node.Host == "" {
			log.Error("STUDIO_NODE_URL is not a URL", "value", cfg.NodeURL)
			return 2
		}
	case cfg.NodeSpawn:
		// Modules ported to Go add what the Node behind them needs to know
		// (the bridge secret, the Go server's URL, the work Go has taken over).
		nodeEnv = bridge.NodeEnv(nodeEnv, "http://127.0.0.1:"+strconv.Itoa(cfg.Port))
		if proc, err = nodeproc.Start(ctx, log, cfg.NodeBin, cfg.NodeMain, 90*time.Second, nodeEnv); err != nil {
			log.Error("node", "err", err.Error())
			return 1
		}
		node = proc.URL
	default:
		log.Warn("no Node server (STUDIO_NODE_URL or STUDIO_NODE_SPAWN=1): only Go routes and the web app answer")
	}

	fsrv.AttachNode(node)
	// A restart the launcher asked for (setup's new folder or port, an
	// update's relaunch): the server stops gracefully with that code.
	restart := make(chan int, 1)
	a.SetStopper(func(code int) {
		select {
		case restart <- code:
		default:
		}
	})
	unported := fsrv.Unported()
	log.Info("routes", "go", len(nodeRoutesCount(fsrv))-len(unported), "unported", len(unported), "nodeFree", cfg.NodeOff)
	for _, r := range unported {
		log.Debug("unported route", "route", r)
	}
	if cfg.NodeOff {
		// main.ts's first-run work, which Node does when it runs.
		a.SeedKnowledgeBase(ctx, func(m string) { log.Info(m) })
	}
	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler:           fsrv,
		ReadHeaderTimeout: 30 * time.Second,
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		log.Error("listen", "addr", srv.Addr, "err", err.Error())
		if proc != nil {
			proc.Stop(25 * time.Second)
		}
		return 1
	}
	log.Info("listening", "addr", ln.Addr().String(), "web", cfg.WebDist, "node", nodeString(node),
		"kbRoot", cfg.KBRoot, "indexBase", cfg.IndexBase, "gufi", cfg.GufiAvailable())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	// Start hooks and background jobs; the index lock only where this
	// process does index work, which is where no Node does it.
	jobs, endJobs := context.WithCancel(ctx)
	defer endJobs()
	a.Start(jobs)

	var nodeDone <-chan struct{}
	if proc != nil {
		nodeDone = proc.Done()
	}
	code := 0
	reason := "SIGTERM"
	select {
	case <-ctx.Done():
		log.Info("stopping")
		if errors.Is(context.Cause(ctx), errStdinClosed) {
			reason = "stdin"
		}
	case code = <-restart:
		reason = "restart"
		log.Info("restarting for the launcher", "code", code)
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("serve", "err", err.Error())
			code = 1
		}
	case <-nodeDone:
		// Node stopped on its own (a crash, or exit 76 for a relaunch after
		// an update): the Go server stops with its code, so whatever
		// supervises the Studio restarts both.
		code = proc.ExitCode()
		log.Warn("node exited", "code", code)
	}
	// main.ts's stop: indexing programs end, open streams get up to 20 s.
	a.Drain(reason, 20*time.Second)
	endJobs()
	// Node first: it lets open answers finish (up to 20 s), and they reach
	// the browser through this server, which is still serving.
	if proc != nil {
		a.SetStopStage(app.StageNode)
		proc.Stop(25 * time.Second)
	}
	// What is still open after the drain (a page's event stream, a file
	// being sent) is cut after 3 s; the page reconnects to the next start.
	a.SetStopStage(app.StageConnections)
	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		log.Warn("shutdown", "err", err.Error())
	}
	// Background jobs had their context ended at endJobs; one still
	// running after 2 s is named in the log and ends with the process.
	a.SetStopStage(app.StageJobs)
	a.Wait(2 * time.Second)
	a.SetStopStage()
	return code
}

// identityFront is the Go front's identity handling (docs/GO-PORT.md,
// Stage 1) and the environment Node needs to accept its hand-off: nil and
// no change to Node's environment with STUDIO_FRONT_AUTH off, where
// identity headers pass through to Node as before.
func identityFront(cfg config.Config, log *slog.Logger) (*auth.Front, map[string]string, error) {
	if !cfg.FrontAuth {
		if cfg.OIDC.Enabled() {
			log.Warn("OIDC_ISSUER is set but the Go server does not handle sign-in for a Node server it did not start; set STUDIO_FRONT_AUTH=1 and start Node with the AUTH_* the Go server logs")
		}
		return nil, nil, nil
	}
	// Node gets none of the OIDC settings: the Go front signs people in.
	env := map[string]string{"AUTH_JWKS_URL": "", "AUTH_HEADER": "", "AUTH_ISSUER": "", "AUTH_AUDIENCE": "", "AUTH_REQUIRED": "", "OIDC_REQUIRED": ""}
	for _, k := range []string{"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_POST_LOGOUT_REDIRECT_URI", "OIDC_SCOPES", "OIDC_USERNAME_CLAIM", "OIDC_END_SESSION", "OIDC_SESSION_MAX_AGE_SEC"} {
		env[k] = ""
	}
	var store *auth.SessionStore
	if cfg.OIDC.Enabled() {
		var err error
		if store, err = auth.NewSessionStore(cfg.IndexBase); err != nil {
			return nil, nil, err
		}
		if store.Unread != "" {
			log.Warn(store.Unread)
		}
	}
	var h *auth.Handoff
	if cfg.AuthEnabled() {
		var err error
		if h, err = auth.StartHandoff(cfg.IdentityAddr); err != nil {
			return nil, nil, err
		}
		for k, v := range h.NodeEnv(cfg.Auth.Required) {
			env[k] = v
		}
	}
	front := auth.NewFront(cfg, log, store, h)
	what := []string{}
	if cfg.Auth.JWKSURL != "" {
		what = append(what, "session proxy JWT verification")
	}
	if cfg.OIDC.Enabled() {
		what = append(what, "OIDC sign-in ("+cfg.OIDC.Issuer+")")
	}
	if len(what) == 0 {
		what = append(what, "open (no AUTH_JWKS_URL or OIDC_ISSUER)")
	}
	attrs := []any{"mode", strings.Join(what, " and "), "required", cfg.Auth.Required}
	if h != nil {
		attrs = append(attrs, "nodeJwks", h.JWKSURL)
	}
	log.Info("auth", attrs...)
	return front, env, nil
}

func nodeString(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.String()
}

func nodeRoutesCount(s *server.Server) []string { return append(s.Ported(), s.Unported()...) }
