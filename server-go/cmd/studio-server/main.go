// Command studio-server is the server of ACTIVATE Studio. It listens on
// HOST:PORT, answers the API and serves web/dist. Run with a subcommand
// (see subcommands.go), it does that one job instead.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/netx"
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
	opts := &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)}
	var handler slog.Handler = slog.NewJSONHandler(os.Stderr, opts)
	if cfg.LogFormat == "text" {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}
	log := slog.New(handler)

	// How the server reaches out, then the state's format, before anything
	// reads settings or conversations.
	log.Info(netx.Setup().Line())
	mainlib.Start(cfg, log)
	ver := version.Of(cfg.ProjectRoot).Version
	if _, err := (state.Dir{Base: cfg.IndexBase}).Reconcile(ver, func(m string) { log.Info(m) }); err != nil {
		log.Warn("state: the state format could not be checked: " + err.Error())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The Studio's memory limit: the server's Go runtime collects before
	// its quarter of it (the indexing passes have the rest), though never
	// below 256 MiB, where collecting would take the server's time for
	// little; Govern keeps the server and what it starts under it.
	if err := memlimit.Err(); err != nil {
		log.Warn("memory limit: " + err.Error() + "; the Studio runs without one")
	}
	if l := memlimit.Limit(); l > 0 {
		debug.SetMemoryLimit(int64(max(l/4, 256<<20)))
		go memlimit.Govern(ctx, l, log)
	}

	front, err := identityFront(cfg, log)
	if err != nil {
		log.Error("auth", "err", err.Error())
		return 2
	}
	go front.Run(ctx)

	a := app.New(cfg, log, nil)
	embedendpoint.Enabled = func() bool { return a.Settings.Effective().EmbedEndpointPreview }
	embed.Tiling = embedendpoint.Enabled
	fsrv := server.NewWithApp(cfg, log, a, front)
	// A restart the launcher asked for (setup's new folder or port, an
	// update's relaunch): the server stops gracefully with that code.
	restart := make(chan int, 1)
	a.SetStopper(func(code int) {
		select {
		case restart <- code:
		default:
		}
	})
	missing := fsrv.Missing()
	log.Info("routes", "served", len(fsrv.Served()), "missing", len(missing))
	for _, r := range missing {
		log.Warn("route not served", "route", r)
	}
	a.SeedKnowledgeBase(ctx, func(m string) { log.Info(m) })
	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler:           fsrv,
		ReadHeaderTimeout: 30 * time.Second,
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		log.Error("listen", "addr", srv.Addr, "err", err.Error())
		return 1
	}
	log.Info("listening", "addr", ln.Addr().String(), "web", cfg.WebDist,
		"kbRoot", cfg.KBRoot, "indexBase", cfg.IndexBase, "gufi", cfg.GufiAvailable())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	jobs, endJobs := context.WithCancel(ctx)
	defer endJobs()
	a.Start(jobs)

	code := 0
	reason := "SIGTERM"
	select {
	case <-ctx.Done():
		log.Info("stopping")
	case code = <-restart:
		reason = "restart"
		log.Info("restarting for the launcher", "code", code)
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("serve", "err", err.Error())
			code = 1
		}
	}
	// Indexing programs end, open streams get up to 20 s.
	a.Drain(reason, 20*time.Second)
	endJobs()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		log.Warn("shutdown", "err", err.Error())
	}
	a.Wait(5 * time.Second)
	return code
}

// identityFront is the server's identity handling: the session proxy's
// JWT (AUTH_JWKS_URL) and OIDC sign-in, or open without either.
func identityFront(cfg config.Config, log *slog.Logger) (*auth.Front, error) {
	var store *auth.SessionStore
	if cfg.OIDC.Enabled() {
		var err error
		if store, err = auth.NewSessionStore(cfg.IndexBase); err != nil {
			return nil, err
		}
	}
	front := auth.NewFront(cfg, log, store)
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
	log.Info("auth", "mode", strings.Join(what, " and "), "required", cfg.Auth.Required)
	return front, nil
}
