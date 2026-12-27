// Package ragendpoint is server/src/ragEndpoint.ts: the optional
// registration of the Studio's /v1 surface as a platform AI provider, by
// running `pw endpoints run --openai ... -- <forwarder>` around a small
// forwarder to this server. Node ran the forwarder as `node -e FORWARDER`;
// the Go release has no Node, so the forwarder is this binary's own
// subcommand (`studio-server rag-forward`, Forward below), which reads the
// same STUDIO_TARGET_PORT, STUDIO_INJECT_KEY and PORT.
package ragendpoint

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// NotWhereSignIn is why the grounded model is not registered on the
// platform where people sign in to this Studio: there /v1 answers only
// people of this Studio, each with their own key, and the platform's gateway
// calls a registered model with no caller's key (internal/chat, v1Person).
const NotWhereSignIn = "Not registered on the platform: where people sign in to this Studio, its grounded model answers only people of this Studio, each with their own ACTIVATE key, and the platform calls a registered model without the caller's key, so it would answer no one. People call this Studio's /v1 with their own key instead."

// Subcommand is the forwarder's subcommand name.
const Subcommand = "rag-forward"

// Status is RagEndpointStatus.
type Status struct {
	State, Name, URL, StartedAt, Detail string
}

func (s Status) json() *jsonv.Object {
	n := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	return jsonv.NewObject("state", s.State, "name", n(s.Name), "url", n(s.URL), "startedAt", n(s.StartedAt), "detail", n(s.Detail))
}

// Endpoint is the module state: the child and its status.
type Endpoint struct {
	p        *platform.Platform
	settings *settings.Store
	port     int
	// authEnabled and keysOff are the configuration's sign-in and
	// DISABLE_PERSONAL_KEYS.
	authEnabled, keysOff bool
	// Self is the forwarder command: this binary and the subcommand.
	Self []string

	mu     sync.Mutex
	child  *exec.Cmd
	status Status
}

// New is the endpoint for a.
func New(a *app.App, p *platform.Platform) *Endpoint {
	self, _ := os.Executable()
	e := &Endpoint{p: p, settings: a.Settings, port: a.Cfg.Port, authEnabled: a.Cfg.AuthEnabled(), keysOff: a.Cfg.DisablePersonalKeys,
		Self: []string{self, Subcommand}, status: Status{State: "stopped"}}
	if e.authEnabled {
		e.status.Detail = NotWhereSignIn
	}
	return e
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// Name is endpointName.
func (e *Endpoint) Name() string {
	eff := e.settings.Effective()
	if eff.RagEndpointName != "" {
		return eff.RagEndpointName
	}
	app := strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(eff.AppName), "-"), "-")
	if app == "" {
		app = "studio"
	}
	n := app + "-rag"
	if len(n) > 40 {
		n = n[:40]
	}
	return n
}

// Status is ragEndpointStatus.
func (e *Endpoint) Status() Status { e.mu.Lock(); defer e.mu.Unlock(); return e.status }

// target is explicitPlatformTarget: PW_CONTEXT as Node's process.env holds
// it (the chosen context or the start one), else PW_PLATFORM_HOST.
func (e *Endpoint) target() (args []string, detail string, ok bool) {
	if ctx := strings.TrimSpace(e.p.PWContext()); ctx != "" {
		return []string{"--context", ctx}, "context " + ctx, true
	}
	if host := strings.TrimSpace(e.p.Getenv("PW_PLATFORM_HOST")); host != "" {
		return nil, "platform " + host, true
	}
	return nil, "", false
}

var urlRe = regexp.MustCompile(`https?://\S+`)
var urlTail = regexp.MustCompile(`[).,]$`)

type tail struct {
	e   *Endpoint
	cmd *exec.Cmd
	mu  sync.Mutex
	buf string
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	t.buf += string(b)
	if len(t.buf) > 2000 {
		t.buf = t.buf[len(t.buf)-2000:]
	}
	text := t.buf
	t.mu.Unlock()
	e := t.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if m := urlRe.FindString(text); m != "" && e.status.State == "starting" {
		e.status.State = "running"
		e.status.URL = urlTail.ReplaceAllString(m, "")
	}
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	e.status.Detail = cut(strings.Join(lines, " | "), 400)
	return len(b), nil
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// Start is startRagEndpoint.
func (e *Endpoint) Start() Status {
	e.mu.Lock()
	if e.child != nil {
		st := e.status
		e.mu.Unlock()
		return st
	}
	e.mu.Unlock()
	if e.authEnabled {
		return e.fail(NotWhereSignIn)
	}
	targs, _, ok := e.target()
	if !ok {
		return e.fail("No explicit platform target: set PW_CONTEXT or PW_PLATFORM_HOST for this deployment, otherwise the proxy would register on whatever platform the host’s pw CLI happens to point at.")
	}
	if !e.settings.Effective().RagProxyEnabled {
		return e.fail("The /v1 surface is disabled in Settings; enable \"Serve the grounded model at /v1\" before registering it on the platform.")
	}
	key := e.p.GatewayKey()
	if key == "" {
		return e.fail("No deployment gateway credential; the registered provider would have nothing to authenticate with.")
	}
	name := e.Name()
	cli := e.p.CLI()
	args := append([]string{"endpoints", "run"}, targs...)
	args = append(args, "--openai", "--name", name, "--subdomain", name, "-o", "text", "--")
	args = append(args, e.Self...)
	cmd := exec.Command(cli, args...)
	// The forwarder adds the Studio's key to a call that brings none; where
	// each person uses their own credential (REQUIRE_PERSONAL_KEY) it adds
	// nothing, and /v1 refuses such a call (internal/chat, v1Refused).
	inject := key
	if e.personalRequired() {
		inject = ""
	}
	cmd.Env = e.p.EnvironAsDeployment(map[string]string{"STUDIO_TARGET_PORT": strconv.Itoa(e.port), "STUDIO_INJECT_KEY": inject})
	t := &tail{e: e, cmd: cmd}
	cmd.Stdout, cmd.Stderr = t, t
	e.mu.Lock()
	e.status = Status{State: "starting", Name: name, StartedAt: platform.NowISO()}
	e.mu.Unlock()
	memlimit.Prepare(cmd, memlimit.Service)
	if err := cmd.Start(); err != nil {
		// The 'error' event: no child, and the reason in words.
		e.mu.Lock()
		e.status.State, e.status.URL = "error", ""
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
			e.status.Detail = "The pw CLI is not available to this deployment (looked for \"" + cli + "\"), so the model cannot be registered on the platform from here. " +
				"Bind the CLI into the container, or set PW_CLI to its path."
		} else {
			e.status.Detail = "Could not start the endpoint agent: " + err.Error()
		}
		st := e.status
		e.mu.Unlock()
		return st
	}
	memlimit.Mark(cmd.Process.Pid, memlimit.Service)
	e.mu.Lock()
	e.child = cmd
	st := e.status
	e.mu.Unlock()
	go func() {
		err := cmd.Wait()
		code := "0"
		if err != nil {
			var ee *exec.ExitError
			code = "null"
			if errors.As(err, &ee) && ee.ExitCode() >= 0 {
				code = strconv.Itoa(ee.ExitCode())
			}
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.child == cmd {
			e.child = nil
		}
		// As Node: the exit decides the state even after a stop, so a
		// stopped endpoint killed by its signal reads as an error.
		if code == "0" {
			e.status.State = "stopped"
		} else {
			e.status.State = "error"
			e.status.Detail = cut("exited with code "+code+": "+e.status.Detail, 400)
		}
		e.status.URL = ""
	}()
	return st
}

// personalRequired: each person uses their own credential.
func (e *Endpoint) personalRequired() bool {
	return e.settings.Effective().RequirePersonalKey && e.authEnabled && !e.keysOff
}

func (e *Endpoint) fail(detail string) Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status.State, e.status.Detail = "error", detail
	return e.status
}

// Stop is stopRagEndpoint: SIGTERM, then SIGKILL after five seconds.
func (e *Endpoint) Stop() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c := e.child; c != nil {
		e.child = nil
		c.Process.Signal(syscall.SIGTERM)
		go func() {
			time.Sleep(5 * time.Second)
			c.Process.Kill() // as Node: unconditionally; gone already, it fails quietly
		}()
	}
	e.status.State, e.status.URL = "stopped", ""
	return e.status
}

// running reports whether a child is up (for the stop hook).
func (e *Endpoint) running() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.child != nil }

// MaybeAutoStart is maybeAutoStart.
func (e *Endpoint) MaybeAutoStart(log func(string)) {
	eff := e.settings.Effective()
	if !eff.RagEndpointAutoStart || !eff.RagProxyEnabled {
		return
	}
	if e.authEnabled {
		log("rag endpoint auto-start skipped: " + NotWhereSignIn)
		return
	}
	if _, detail, ok := e.target(); !ok {
		log("rag endpoint auto-start skipped: no explicit platform target (set PW_CONTEXT or PW_PLATFORM_HOST)")
	} else {
		log("rag endpoint auto-start enabled; registering on " + detail)
	}
	e.Start()
}

// AdminOnly is the refusal of a start or stop to a signed-in person who
// does not administer the Studio.
const AdminOnly = "On a Studio with sign-in, only its administrators start or stop the Studio's model endpoint."

// Register serves the three routes, fills the StopRagEndpoint provider,
// auto-starts at start where this process owns the track's jobs, and
// stops the child with the server.
func Register(mux *http.ServeMux, a *app.App, p *platform.Platform) *Endpoint {
	e := New(a, p)
	h := func(f func() Status) http.HandlerFunc {
		return platform.Handler(a.Log, func(http.ResponseWriter, *http.Request) (any, error) { return f().json(), nil })
	}
	// Starting or stopping it registers the Studio's model on the platform
	// with the deployment's credential, for everyone: on a Studio with
	// sign-in, its administrators' to do.
	admin := func(f func() Status) http.HandlerFunc {
		return platform.Handler(a.Log, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			if ok, _ := mainlib.AdminRequest(a, r); !ok {
				return nil, apierr.New(403, "%s", AdminOnly)
			}
			return f().json(), nil
		})
	}
	mux.Handle("GET /api/rag/endpoint", h(e.Status))
	mux.Handle("POST /api/rag/endpoint/start", admin(e.Start))
	mux.Handle("POST /api/rag/endpoint/stop", admin(e.Stop))
	a.Providers.StopRagEndpoint = func(*http.Request) { e.Stop() }
	if p.OwnsJobs() {
		a.OnStart("rag endpoint: auto-start", func(context.Context) { e.MaybeAutoStart(func(m string) { a.Log.Info(m) }) })
	}
	a.OnStop("rag endpoint", func() int {
		if e.running() {
			e.Stop()
			return 1
		}
		return 0
	})
	return e
}

/* ---- the forwarder ---- */

// hop are the headers net/http manages itself on each side.
var hop = map[string]bool{"Connection": true, "Keep-Alive": true, "Transfer-Encoding": true, "Upgrade": true, "Proxy-Connection": true, "Te": true, "Trailer": true}

// Forwarder is the FORWARDER script: every request on PORT goes to the
// Studio at 127.0.0.1:STUDIO_TARGET_PORT with its headers as they came,
// addressed to that port (Host and X-Forwarded-Host are the forwarder's,
// not the caller's), plus the deployment key as a bearer and
// x-studio-injected-key: 1 when it carries no authorization; the answer
// streams back with its status and headers, and ends 400 ms after the
// Studio's does, as the script's; a failed request is an empty 502.
func Forwarder(targetPort, injectKey string) http.Handler {
	target := "http://127.0.0.1:" + targetPort
	tr := &http.Transport{Proxy: nil, DisableCompression: true, MaxIdleConnsPerHost: 64}
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		fullDuplex(w, q)
		out, err := http.NewRequestWithContext(q.Context(), q.Method, target+q.URL.RequestURI(), q.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		for k, vs := range q.Header {
			if !hop[k] && k != "X-Forwarded-Host" {
				out.Header[k] = vs
			}
		}
		out.ContentLength = q.ContentLength
		if q.Header.Get("Authorization") == "" && injectKey != "" {
			out.Header.Set("Authorization", "Bearer "+injectKey)
			out.Header.Set("X-Studio-Injected-Key", "1")
		}
		res, err := client.Do(out)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		for k, vs := range res.Header {
			if !hop[k] {
				w.Header()[k] = vs
			}
		}
		w.WriteHeader(res.StatusCode)
		f, _ := w.(http.Flusher)
		buf := make([]byte, 32<<10)
		for {
			n, rerr := res.Body.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return
				}
				if f != nil {
					f.Flush()
				}
			}
			if rerr != nil {
				break
			}
		}
		if rerr := q.Context().Err(); rerr == nil {
			time.Sleep(400 * time.Millisecond)
		}
	})
}

var fullDuplexOff sync.Once

// fullDuplex keeps a request's body open after the answer starts. Go's
// HTTP/1 server closes it once the handler writes the response header,
// unless the handler asks for full duplex. The Studio answers a chat
// completion with its stream's headers as soon as it has read the body, and
// the forwarder's Transport reads the body once more after its last byte:
// when that read came after the header was written, it failed, the
// Transport dropped its connection to the Studio, and the answer ended
// before its first word. A writer that cannot (HTTP/2) keeps the default,
// logged once; the request goes on either way.
func fullDuplex(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength == 0 {
		return
	}
	if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
		fullDuplexOff.Do(func() {
			io.WriteString(os.Stderr, "rag-forward: request bodies without full duplex: "+err.Error()+"\n")
		})
	}
}

// Forward runs the forwarder until it fails: PORT from the endpoint agent,
// the Studio's port and the key from STUDIO_TARGET_PORT and
// STUDIO_INJECT_KEY, as the script read them.
func Forward(stderr io.Writer) int {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", os.Getenv("PORT")))
	if err != nil {
		io.WriteString(stderr, "rag-forward: "+err.Error()+"\n")
		return 1
	}
	srv := &http.Server{Handler: Forwarder(os.Getenv("STUDIO_TARGET_PORT"), os.Getenv("STUDIO_INJECT_KEY")), ReadHeaderTimeout: 60 * time.Second}
	if err := srv.Serve(ln); err != nil {
		io.WriteString(stderr, "rag-forward: "+err.Error()+"\n")
		return 1
	}
	return 0
}
