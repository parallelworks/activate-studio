package sessions

import (
	"context"
	"encoding/json"
	"html"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Own is the check a Studio with sign-in off makes of every request before
// any route: the Studio answers only at its own addresses.
//
// A request is the Studio's when the address it was sent to is one of the
// Studio's own (Host, and X-Forwarded-Host where a proxy names one), and,
// where it carries an Origin, that Origin is the address it was sent to, or
// the Studio's address. The Studio's own addresses are an IP address (in
// Host, where the browser connected to it; an Origin at an IP address is
// some machine's page), localhost and names under .localhost, this
// computer's names (os.Hostname(), and its first label), and the Studio's
// address, the first of: STUDIO_SELF_URL; PW_ENDPOINT_URL, which
// `pw endpoints run` gives the command it starts and a scheduler's job
// passes into the container; the first https address in endpoint.log beside
// the payload, which the workflow's endpoint writes on a computer of its
// own; INDEX_BASE/self-url, which the workflow writes for a container on a
// login node, since the container cannot see endpoint.log. endpoint.log
// comes before self-url so that a file a container left in the index folder
// never hides the address of a later launch on the computer itself; a
// container never sees endpoint.log. A name is never resolved to decide:
// the name in Host is what the browser asked for, and the answer a resolver
// gives it can change.
//
// A session the platform serves by a path on its own host
// (https://<platform>/me/session/<user>/<name>/) prints the platform's
// address, so that host is the Studio's address. Its pages are at the
// platform's origin, so their requests carry Origin https://<platform>, and
// whichever Host the platform sends (its own name, or this computer's port
// with X-Forwarded-Host naming its own name, or this computer's port alone),
// the check passes. Every page at the platform's origin passes it too: a
// session served by path shares one origin with the platform's other pages,
// which the browser itself does not tell apart. The workflow asks for a
// name of the session's own (--subdomain).
//
// A request with no Origin is a plain GET, or a caller that is not a
// browser (the CLI, MCP, a health check); it needs its address only. A
// browser's WebSocket always carries an Origin.
//
// A Studio the workflow started (STUDIO_CLUSTER_PROVIDER, .bundle beside
// the payload) or one in a container (Apptainer's APPTAINER_CONTAINER or
// SINGULARITY_CONTAINER, or /.singularity.d) is in warn mode, whether it
// knows its address or not: no deployment is shut out by a proxy's headers
// that differ from these. It answers what it would refuse, and logs each
// way it is reached (Observe), names only, so that a later version can
// refuse there too. Even in warn mode, a change or a
// socket the browser marks cross-site or same-site is refused, which the
// Studio's own pages never send, and a warned request is marked (Warned) so
// that the terminal and piko's limit hold it to their own rules
// (WarnedAtOwnHost, WarnedFromOwnPage).
//
// The live socket replays the paths it follows with the headers of the
// request that opened it, which passed this check (internal/live).
type Own struct {
	log      *slog.Logger
	port     int
	names    map[string]bool
	workflow bool
	sources  []source
	now      func() time.Time

	mu   sync.Mutex
	told map[string]bool
	seen map[string]bool
	full atomic.Bool // seen holds seenMax ways; no more are logged
}

// source is where the Studio's address may be written: the environment's
// STUDIO_SELF_URL, or a file.
type source struct {
	name string // what Observe logs it as
	path string // a file, read again when it changes; "" for the environment's

	mu      *sync.Mutex
	checked time.Time
	mod     time.Time
	size    int64
	addr    *address
}

// address is a scheme, a host name and a port.
type address struct{ scheme, host, port string }

func (a *address) String() string {
	if a == nil {
		return ""
	}
	h := a.host
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	if a.port != defaultPort(a.scheme) {
		h += ":" + a.port
	}
	return a.scheme + "://" + h
}

// OwnOptions are what NewOwn reads; empty fields are read from the
// environment and the computer.
type OwnOptions struct {
	Port      int
	IndexBase string
	RunFolder string  // the folder the payload is in, or ""
	Hostname  string  // os.Hostname() where empty
	SelfURL   *string // STUDIO_SELF_URL where nil
	Endpoint  *string // PW_ENDPOINT_URL where nil
	Workflow  *bool   // started by the workflow or in a container, where nil from the environment
	Now       func() time.Time
}

// NewOwn is the check for this Studio.
func NewOwn(log *slog.Logger, o OwnOptions) *Own {
	self := os.Getenv("STUDIO_SELF_URL")
	if o.SelfURL != nil {
		self = *o.SelfURL
	}
	host := o.Hostname
	if host == "" {
		host, _ = os.Hostname()
	}
	endpoint := os.Getenv("PW_ENDPOINT_URL")
	if o.Endpoint != nil {
		endpoint = *o.Endpoint
	}
	workflow := os.Getenv("STUDIO_CLUSTER_PROVIDER") != "" || (o.RunFolder != "" && isRegular(filepath.Join(o.RunFolder, ".bundle"))) || InContainer()
	if o.Workflow != nil {
		workflow = *o.Workflow
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	w := &Own{log: log, port: o.Port, names: hostNames(host), workflow: workflow, now: now, told: map[string]bool{}, seen: map[string]bool{}}
	w.sources = append(w.sources, source{name: "STUDIO_SELF_URL", addr: parseAddress(self, true)}, source{name: "PW_ENDPOINT_URL", addr: parseAddress(endpoint, false)})
	if o.RunFolder != "" {
		w.sources = append(w.sources, source{name: "endpoint.log", path: filepath.Join(o.RunFolder, "endpoint.log"), mu: &sync.Mutex{}})
	}
	if o.IndexBase != "" {
		w.sources = append(w.sources, source{name: "self-url", path: filepath.Join(o.IndexBase, "self-url"), mu: &sync.Mutex{}})
	}
	return w
}

// InContainer is whether this server runs in an Apptainer (or Singularity)
// container, which sets these in every container it starts, --cleanenv or
// not.
func InContainer() bool {
	if os.Getenv("APPTAINER_CONTAINER") != "" || os.Getenv("SINGULARITY_CONTAINER") != "" {
		return true
	}
	fi, err := os.Stat("/.singularity.d")
	return err == nil && fi.IsDir()
}

// RunFolder is the folder the payload is in, where this server runs from a
// payload (payload/app beside .bundle and endpoint.log), else "".
func RunFolder(projectRoot string) string {
	root := os.Getenv("STUDIO_PAYLOAD_ROOT")
	if root == "" {
		if filepath.Base(projectRoot) != "app" {
			return ""
		}
		root = filepath.Dir(projectRoot)
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	return filepath.Dir(root)
}

// hostNames are this computer's names from os.Hostname(): the name, and its
// first label where it has dots, without a form ending in .local (any
// machine on the network can answer for one).
func hostNames(h string) map[string]bool {
	out := map[string]bool{}
	h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
	if h == "" || net.ParseIP(h) != nil {
		return out
	}
	for _, n := range []string{h, strings.SplitN(h, ".", 2)[0]} {
		if n != "" && n != "local" && !strings.HasSuffix(n, ".local") {
			out[n] = true
		}
	}
	return out
}

func defaultPort(scheme string) string {
	if scheme == "https" || scheme == "wss" {
		return "443"
	}
	return "80"
}

// parseAddress is an http or https address with a host and no user part:
// its scheme, host and port, nothing else.
func parseAddress(s string, anyScheme bool) *address {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.User != nil || u.Hostname() == "" {
		return nil
	}
	if u.Scheme != "https" && !(anyScheme && u.Scheme == "http") {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = defaultPort(u.Scheme)
	}
	return &address{scheme: u.Scheme, host: strings.ToLower(strings.TrimSuffix(u.Hostname(), ".")), port: port}
}

var firstHTTPS = regexp.MustCompile(`https://[^\s"'<>]+`)

// recheck is how long a file's state is taken as read.
const recheck = time.Second

// current is the source's address now: a file is read again when its time
// or size changes, and gives nothing once it is gone or holds none.
func (s *source) current(now time.Time) *address {
	if s.path == "" {
		return s.addr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.checked.IsZero() && now.Sub(s.checked) < recheck && now.After(s.checked) {
		return s.addr
	}
	s.checked = now
	fi, err := os.Stat(s.path)
	if err != nil || !fi.Mode().IsRegular() {
		s.addr, s.mod, s.size = nil, time.Time{}, 0
		return nil
	}
	if fi.ModTime().Equal(s.mod) && fi.Size() == s.size {
		return s.addr
	}
	s.mod, s.size = fi.ModTime(), fi.Size()
	s.addr = nil
	f, err := os.Open(s.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b := make([]byte, 64<<10)
	n, _ := f.Read(b)
	if m := firstHTTPS.Find(b[:n]); m != nil {
		// A sentence's end is not part of the address.
		s.addr = parseAddress(strings.TrimRight(string(m), ".,;:)]"), false)
	}
	return s.addr
}

// Address is the Studio's address, or nil where none is known: the first
// of STUDIO_SELF_URL, PW_ENDPOINT_URL, endpoint.log and INDEX_BASE/self-url
// that gives one.
func (w *Own) Address() *address {
	a, _ := w.addressFrom()
	return a
}

// addressFrom is Address, and the name of the source that gave it.
func (w *Own) addressFrom() (*address, string) {
	now := w.now()
	for i := range w.sources {
		if a := w.sources[i].current(now); a != nil {
			return a, w.sources[i].name
		}
	}
	return nil, ""
}

// splitHost is a Host or X-Forwarded-Host value's name and port ("" where
// none is given).
func splitHost(h string) (string, string) {
	h = strings.TrimSpace(h)
	host, port, err := net.SplitHostPort(h)
	if err != nil {
		host, port = strings.Trim(h, "[]"), ""
	}
	return strings.ToLower(strings.TrimSuffix(host, ".")), port
}

// ownHost is whether a request sent to hostport reached one of the Studio's
// own addresses.
func (w *Own) ownHost(hostport string, self *address) bool {
	h, p := splitHost(hostport)
	if h == "" {
		return false
	}
	if net.ParseIP(h) != nil || h == "localhost" || strings.HasSuffix(h, ".localhost") || w.names[h] {
		return true
	}
	if self != nil && h == self.host {
		return p == "" || p == self.port
	}
	return false
}

// Verdict is what Check decided.
type Verdict struct {
	OK bool
	// Warned: refused but for warn mode (a Studio the workflow started, or
	// one in a container); answered all the same.
	Warned bool
	// What the request named that is not the Studio's: the address it was
	// sent to, or its Origin.
	Host, Origin string
}

// Exempt are the requests the check leaves alone: the bridge's own (their
// secret is the check) are decided by the caller; a health check and the
// version, which carry nothing and change nothing.
func Exempt(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return r.URL.Path == "/healthz" || r.URL.Path == "/api/version"
}

func safeMethod(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// Check decides r.
func (w *Own) Check(r *http.Request) Verdict {
	v := w.decide(r)
	if !v.OK && w.workflow && !markedOtherSite(r) {
		v.OK, v.Warned = true, true
	}
	return v
}

// markedOtherSite is a change or a socket the browser marks as sent from
// another site's page; the Studio's own pages send same-origin for theirs,
// in the platform's frame too.
func markedOtherSite(r *http.Request) bool {
	f := r.Header.Get("Sec-Fetch-Site")
	return !safeMethod(r) && (f == "cross-site" || f == "same-site")
}

type warnedKey struct{}

// MarkWarned is r marked as answered only in warn mode (Verdict.Warned).
func MarkWarned(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), warnedKey{}, true))
}

// Warned is whether r was answered only in warn mode.
func Warned(r *http.Request) bool {
	b, _ := r.Context().Value(warnedKey{}).(bool)
	return b
}

// WarnedAtOwnHost is false for a warned request (Warned) sent to a name
// rather than an IP address, localhost or a name under .localhost, with no
// X-Forwarded-Host (which the window shell and the session ingress send):
// the terminal refuses such a request, as it did before the check here. It
// is true for every other request, which the check here decided.
func WarnedAtOwnHost(r *http.Request) bool {
	if !Warned(r) || r.Header.Get("X-Forwarded-Host") != "" {
		return true
	}
	h, _ := splitHost(r.Host)
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || net.ParseIP(h) != nil
}

// WarnedFromOwnPage is false for a warned request (Warned) whose Origin is
// not an IP address, localhost or a name under .localhost: piko's limit is
// not changed for such a request, as it was not before the check here. It
// is true for every other request, which the check here decided.
func WarnedFromOwnPage(r *http.Request) bool {
	if !Warned(r) {
		return true
	}
	o := parseAddress(r.Header.Get("Origin"), true)
	return o != nil && (o.host == "localhost" || strings.HasSuffix(o.host, ".localhost") || net.ParseIP(o.host) != nil)
}

func (w *Own) decide(r *http.Request) Verdict {
	self := w.Address()
	if !w.ownHost(r.Host, self) {
		return Verdict{Host: r.Host}
	}
	sent := r.Host
	if xfh := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); xfh != "" {
		if !w.ownHost(xfh, self) {
			return Verdict{Host: xfh}
		}
		sent = xfh
	}
	o := r.Header.Get("Origin")
	if o == "" {
		if f := r.Header.Get("Sec-Fetch-Site"); !safeMethod(r) && (f == "cross-site" || f == "same-site") {
			return Verdict{Host: sent, Origin: f}
		}
		return Verdict{OK: true}
	}
	if o == "null" {
		return Verdict{OK: safeMethod(r), Host: sent, Origin: o}
	}
	oa := parseAddress(o, true)
	if oa == nil {
		return Verdict{Host: sent, Origin: o}
	}
	sh, sp := splitHost(sent)
	if sp == "" {
		sp = oa.port
	}
	if oa.host == sh && oa.port == sp {
		return Verdict{OK: true}
	}
	if self != nil && oa.host == self.host && oa.port == self.port && oa.scheme == self.scheme {
		return Verdict{OK: true}
	}
	return Verdict{Host: sent, Origin: o}
}

// Refuse answers a refused request: a page for a page load, JSON for the
// API and sockets. The server log gets a line once per address.
func (w *Own) Refuse(rw http.ResponseWriter, r *http.Request, v Verdict) {
	if !w.workflow {
		// In warn mode, Observe logs it, names only.
		w.note("refused: not one of the Studio's own addresses", v, "set STUDIO_SELF_URL")
	}
	rw.Header().Set("Cache-Control", "no-store")
	// The page needs nothing: no script, no style, nothing fetched.
	rw.Header().Set("Content-Security-Policy", "default-src 'none'")
	named := v.Host
	if v.Origin != "" && v.Origin != "cross-site" && v.Origin != "same-site" {
		named = v.Origin
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/internal/") || r.Header.Get("Upgrade") != "" {
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusForbidden)
		msg := "The Studio answers only at its own addresses. This request came from " + named + ", which is not one of them. If it is the Studio's address, set STUDIO_SELF_URL to it."
		b, _ := json.Marshal(map[string]string{"error": msg})
		rw.Write(append(b, '\n'))
		return
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	h := html.EscapeString(v.Host)
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.WriteHeader(http.StatusForbidden)
	rw.Write([]byte("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width\">" +
		"<title>This Studio answers only at its own addresses</title></head><body>" +
		"<h1>This Studio answers only at its own addresses</h1>" +
		"<p>It was opened at " + h + ", which is not one of them.</p>" +
		"<p>If " + h + " is this Studio's address, set STUDIO_SELF_URL=" + html.EscapeString(scheme) + "://" + h +
		" where the Studio is started, and start it again. On the computer it runs on, it opens at http://localhost:" + strconv.Itoa(w.port) + ".</p>" +
		"</body></html>\n"))
}

// seenMax is how many ways of reaching it a Studio in warn mode logs;
// past it, it logs none.
const seenMax = 20

// Observe logs, in warn mode, each way the Studio is reached, once: which
// of Host and X-Forwarded-Host is its own (an IP address, localhost, this
// computer's name, or the Studio's address) and the name of one that is
// not, what the Origin is (never its value), where the Studio's address
// comes from, and whether the request passes, would be refused and is
// answered, or is refused. Nothing else of the request: no path, no query,
// no cookie, no other header.
func (w *Own) Observe(r *http.Request, v Verdict) {
	if w == nil || !w.workflow || w.log == nil || w.full.Load() {
		return
	}
	self, from := w.addressFrom()
	if from == "" {
		from = "none"
	}
	host, hostName := w.kind(r.Host, self)
	fwd, fwdName, sent := "none", "", r.Host
	if xfh := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); xfh != "" {
		fwd, fwdName = w.kind(xfh, self)
		sent = xfh
	}
	origin := originKind(r.Header.Get("Origin"), sent, self)
	outcome := "passes"
	switch {
	case !v.OK:
		outcome = "refused: a change or a socket the browser marks as another site's"
	case v.Warned:
		outcome = "would be refused; answered, since a deployment only logs for now"
	}
	key := strings.Join([]string{host, hostName, fwd, fwdName, origin, from, outcome}, "\x00")
	w.mu.Lock()
	if w.seen[key] || len(w.seen) >= seenMax {
		if len(w.seen) >= seenMax {
			w.full.Store(true)
		}
		w.mu.Unlock()
		return
	}
	w.seen[key] = true
	w.mu.Unlock()
	args := []any{"host", host}
	if hostName != "" {
		args = append(args, "host_name", hostName)
	}
	args = append(args, "forwarded_host", fwd)
	if fwdName != "" {
		args = append(args, "forwarded_host_name", fwdName)
	}
	args = append(args, "origin", origin, "address_from", from, "outcome", outcome)
	w.log.Info("own addresses, warn mode: a way this Studio is reached", args...)
}

// kind is what a Host or X-Forwarded-Host value is to the Studio, and its
// name where it is not one of the Studio's own.
func (w *Own) kind(hostport string, self *address) (string, string) {
	h, p := splitHost(hostport)
	switch {
	case h == "":
		return "empty", ""
	case net.ParseIP(h) != nil:
		return "an IP address", ""
	case h == "localhost" || strings.HasSuffix(h, ".localhost"):
		return "localhost", ""
	case w.names[h]:
		return "this computer's name", ""
	case self != nil && h == self.host && (p == "" || p == self.port):
		return "the Studio's address", ""
	}
	name := h
	if p != "" {
		name = net.JoinHostPort(h, p)
	}
	if len(name) > 255 {
		name = name[:255]
	}
	return "not its own", name
}

// originKind is what an Origin is, never its value.
func originKind(o, sent string, self *address) string {
	if o == "" {
		return "none"
	}
	if o == "null" {
		return "null"
	}
	oa := parseAddress(o, true)
	if oa == nil {
		return "not an address"
	}
	sh, sp := splitHost(sent)
	if sp == "" {
		sp = oa.port
	}
	if oa.host == sh && oa.port == sp {
		return "the address it was sent to"
	}
	if self != nil && oa.host == self.host && oa.port == self.port && oa.scheme == self.scheme {
		return "the Studio's address"
	}
	return "another page's"
}

// told keeps at most this many addresses, so a stream of names cannot grow
// it without end; past it, every refusal is logged.
const toldMax = 256

func (w *Own) note(msg string, v Verdict, remedy string) {
	key := msg + "\x00" + v.Host + "\x00" + v.Origin
	w.mu.Lock()
	seen := w.told[key]
	if !seen && len(w.told) < toldMax {
		w.told[key] = true
	}
	w.mu.Unlock()
	if seen || w.log == nil {
		return
	}
	w.log.Warn(msg, "host", v.Host, "origin", v.Origin, "remedy", remedy)
}

func isRegular(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}
