// Package server is the Studio's HTTP front: it answers the routes the
// tracks register and serves the built web app.
package server

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/bridge"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/live"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/people"
)

// apiOnly are the paths outside /api/ that are never the web app's: an
// unknown one is a JSON 404, even where web/dist holds a file of the same
// name. Every other path outside /api/ is the web app's.
var apiOnly = []string{"/v1/", "/internal/", "/manifest.webmanifest"}

// routeMux is the mux the tracks register on: an *http.ServeMux that
// records each pattern exactly as it is registered. The inventory test
// compares that set with inventory.go, so a literal route shadowed by a
// wildcard, a handler never inventoried, or a renamed route fails it.
type routeMux struct {
	*http.ServeMux
	patterns []string
}

func newRouteMux() *routeMux { return &routeMux{ServeMux: http.NewServeMux()} }

func (m *routeMux) Handle(pattern string, h http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.Handle(pattern, h)
}

func (m *routeMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.HandleFunc(pattern, h)
}

// Server routes each request to a handler or the web app.
type Server struct {
	cfg    config.Config
	log    *slog.Logger
	routes *routeMux
	static *compressCache
	// front verifies identity (the session proxy's JWT, OIDC sign-in).
	front *auth.Front
	// App is the process every module shares (internal/app).
	App *app.App
	// live sends open pages what they show as it changes.
	live *live.Service
}

// New makes the handler with a new App; front is the identity front.
func New(cfg config.Config, log *slog.Logger, front *auth.Front) *Server {
	return NewWithApp(cfg, log, app.New(cfg, log, nil), front)
}

// NewWithApp makes the handler for an App made by the caller (main.go).
func NewWithApp(cfg config.Config, log *slog.Logger, a *app.App, front *auth.Front) *Server {
	s := &Server{cfg: cfg, log: log, routes: newRouteMux(), static: newCompressCache(), front: front, App: a}
	go s.static.warm(cfg.WebDist)
	s.register()
	return s
}

// register registers every track's routes.
func (s *Server) register() {
	s.routes.HandleFunc("GET /healthz", s.healthz)
	if s.front != nil {
		// /api/auth/* (with OIDC) and /api/whoami, which reports what the
		// front verified.
		s.front.Routes(s.routes)
	}
	registerTracks(s.routes, s.App)
	s.live = live.New(s.read)
	s.live.Routes(s.routes)
	// A write to a library reads again at once what the pages show of
	// its files (the open file, its folder).
	mainlib.Touched = s.live.Poke
}

// read answers one read of the live socket (internal/live) as the same
// request on its own is, and returns the request as the sign-in gate passed
// it, nil when refused.
func (s *Server) read(w http.ResponseWriter, r *http.Request) *http.Request {
	if s.front != nil {
		if r = s.front.Gate(w, r); r == nil {
			return nil
		}
		people.Of(s.App).Seen(auth.UserOf(r))
	}
	s.dispatch(w, r)
	return r
}

// Missing is every route of the inventory (inventory.go) no handler
// serves, as "METHOD pattern".
func (s *Server) Missing() []string {
	var out []string
	for _, r := range apiRoutes {
		if !s.Serves(r.method, r.pattern) {
			out = append(out, r.method+" "+r.pattern)
		}
	}
	return out
}

// Served is every route of the inventory a handler serves.
func (s *Server) Served() []string {
	var out []string
	for _, r := range apiRoutes {
		if s.Serves(r.method, r.pattern) {
			out = append(out, r.method+" "+r.pattern)
		}
	}
	return out
}

// Serves reports whether a handler is registered for exactly method and
// pattern, as the inventory writes it.
func (s *Server) Serves(method, pattern string) bool {
	return slices.Contains(s.routes.patterns, method+" "+pattern)
}

// healthz answers as routes.ts does: {ok, gufi}.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gufi": s.cfg.GufiAvailable()})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &recorder{ResponseWriter: w, status: http.StatusOK}
	// A handler ends a response whose client went away (the session
	// relay's) by panicking with http.ErrAbortHandler, which net/http
	// swallows; the request is logged all the same, then the panic goes on.
	// Only a route's handler panics, so that is what via says until
	// dispatch returns.
	via := "go"
	defer func() {
		p := recover()
		attrs := []any{"method", r.Method, "path", r.URL.Path, "status", rec.status,
			"bytes", rec.bytes, "ms", time.Since(start).Milliseconds(), "via", via}
		if p != nil {
			attrs = append(attrs, "aborted", true)
		}
		s.log.Info("request", attrs...)
		if p != nil {
			panic(p)
		}
	}()
	// Private paths (the server's own helper processes') answer 404 to
	// anything without the bridge secret, before sign-in, so a browser
	// cannot reach them.
	if bridge.IsPrivate(r.URL.Path) && !bridge.Authorized(r) {
		via = "bridge-refused"
		http.NotFound(rec, r)
		return
	}
	if s.front != nil {
		gated := s.front.Gate(rec, r)
		if gated == nil {
			via = "auth"
			return
		}
		r = gated
		// Who has signed in here: the grounded model at /v1 answers them.
		people.Of(s.App).Seen(auth.UserOf(r))
	}
	via = s.dispatch(rec, r)
	// New cookies (a sign-in, a key added or removed): the person's open
	// sockets still read with the old ones, so their pages open others.
	if len(rec.Header().Values("Set-Cookie")) > 0 {
		if u := auth.UserOf(r); u != nil {
			s.live.Drop(u.ID)
		}
	}
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) string {
	if _, pattern := s.routes.Handler(r); pattern != "" {
		s.routes.ServeHTTP(w, r)
		return "go"
	}
	p := r.URL.Path
	api := strings.HasPrefix(p, "/api/") || p == "/api"
	for _, pre := range apiOnly {
		if strings.HasPrefix(p, pre) || p == strings.TrimSuffix(pre, "/") {
			api = true
		}
	}
	if api || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return "none"
	}
	if serveStatic(w, r, s.cfg.WebDist, s.static, s.App.PageFilter) {
		return "static"
	}
	http.NotFound(w, r)
	return "none"
}

// writeJSON is apierr.JSON: Fastify's bytes, with no trailing newline.
func writeJSON(w http.ResponseWriter, status int, v any) { apierr.JSON(w, status, v) }

// recorder notes the status and size of a response for the access log and
// passes Flush through, which event streams need.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	wrote  bool
}

func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.status, r.wrote = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
