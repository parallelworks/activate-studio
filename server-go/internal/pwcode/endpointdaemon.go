package pwcode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// The Studio's endpoint daemon: a third of this host's pw code daemons,
// beside the account's and the Studio's own (owndaemon.go), for chats on an
// endpoint of piko's own list (`inference-server/<name>/<model>`). The
// promise such a chat makes, that it goes to the endpoint and nowhere else,
// holds by how the daemon is started:
//
//   - its sign-in folder (PW_CREDENTIALS_DIR) is the Studio's, empty, and
//     not writable (0500), so no ACTIVATE sign-in reaches it, neither one
//     made in a terminal before it starts nor one made while it runs;
//   - none of the variables that pick a platform is set, and its
//     environment is a short list of what a terminal needs, none of the
//     Studio's own keys and tokens: piko's commands inherit it;
//   - it has a state folder (socket, sessions) of its own.
//
// Its check is the same with and without a platform for the Studio, and its
// status naming a platform never passes it as an ACTIVATE daemon: it is
// checked by its process, and the Studio sends it only what is listed in
// endpointRoutes, for sessions on an endpoint. The other two daemons are
// never sent a session on an endpoint. It runs only on a Studio of one
// (AuthEnabled false): on a Studio several people use it would run as the
// service account. It is on where piko's install is (platform.PikoOff).

// endpoints is the endpoint daemon, as a place of this host's.
const endpoints = studios + 1

// EndpointsOn reports whether chats on an endpoint have a daemon of their
// own here.
func (s *Service) EndpointsOn() bool {
	return platform.PikoOff(s.p.Getenv, s.p.AuthEnabled()) == "" && runtime.GOOS != "windows" && s.p.IndexBase() != ""
}

// Endpoint is the endpoint daemon: what a chat on an endpoint is sent to.
func (s *Service) Endpoint() Client { return s.endpoint }

// endpointBase is the Studio's folder for the endpoint daemon.
func (s *Service) endpointBase() string {
	base, err := filepath.Abs(s.p.IndexBase())
	if err != nil {
		return ""
	}
	return filepath.Join(base, "piko")
}

// EndpointPathError is an endpoint daemon that cannot start because no
// folder for its socket has a short enough path (a socket's path may have
// 103 bytes): the Studio's, the home folder, and the short link
// (shortState) all have too long a one, or the link's folder is not the
// Studio's own.
type EndpointPathError struct {
	N, Max int
	// Why the short link could not be made, where it was the reason.
	Why string
	// Link is the short link's path, where even it has no room, and Host
	// the computer's name that piko's socket carries (HostKey): where the
	// name takes more of the path than the link, it is what is said.
	Link, Host string
}

func (e *EndpointPathError) Error() string {
	if e.Why != "" {
		return "piko could not start: this Studio's folder has too long a path, and " + e.Why + "."
	}
	if e.Link != "" && len(e.Host) > len(e.Link) {
		return fmt.Sprintf("piko could not start: this computer's name (%s, %d characters) is part of the path of piko's socket, and leaves no room for it even in %s (%d characters, 103 at most).",
			e.Host, len(e.Host), e.Link, len(e.Link)+103-e.Max)
	}
	if e.Link != "" {
		// The last folder tried is the short link's: it is named too, as
		// the one that has no room either.
		return fmt.Sprintf("piko could not start: this Studio's folder has too long a path (%d characters, %d at most), and so has the short link it tried instead, %s (%d characters).", e.N, e.Max, e.Link, len(e.Link))
	}
	return fmt.Sprintf("piko could not start: this Studio's folder has too long a path (%d characters, %d at most).", e.N, e.Max)
}

// endpointState is the endpoint daemon's state folder, where its socket has
// room: the Studio's folder, else one in the home folder, else the short
// link to the Studio's folder (shortState); "" where there is none.
func (s *Service) endpointState() string {
	if !s.EndpointsOn() {
		return ""
	}
	b := s.endpointBase()
	if b == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(b))
	home, _ := os.UserHomeDir()
	for _, dir := range []string{filepath.Join(b, "endpoint"), filepath.Join(home, ".pw-studio", "e"+hex.EncodeToString(sum[:4]))} {
		if filepath.IsAbs(dir) && len(dir) <= maxOwnState() {
			return dir
		}
	}
	if l := s.shortState(); l != "" && len(l) <= maxOwnState() {
		return l
	}
	return ""
}

// EndpointStateFolder is the endpoint daemon's state folder, where its
// sessions are kept (pw/code-sessions in it), "" where it has none here.
// It only reads: no daemon is started and nothing is made (endpointState).
func (s *Service) EndpointStateFolder() string { return s.endpointState() }

// shortState is a short path that leads to the endpoint daemon's state
// folder in the Studio's (INDEX_BASE/piko/endpoint), for a Studio whose
// folder and home both have too long a path for a socket, as at a site
// whose accounts have long names: a link, e<8 hex> of the Studio's folder
// (two Studios of one account with different folders have two), in a folder only
// this account can open, XDG_RUNTIME_DIR where it is one and the link's
// path there has room for the socket, else /tmp/pws-<uid>, which is
// short, for a host with a long name. pw binds its socket at the path it is given,
// through the link, and the state itself stays in the Studio's folder, so
// sessions outlive a logout, which takes XDG_RUNTIME_DIR away; the link is
// made again at the next start (ensureShortState). The checks of whose
// daemon it is read its process and its socket's peer, not this path.
// Where neither has room it is the /tmp one, which the start names.
func (s *Service) shortState() string {
	b := s.endpointBase()
	if b == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(b))
	name := "e" + hex.EncodeToString(sum[:4])
	if d := s.runtimeDir(); d != "" {
		if l := filepath.Join(d, name); len(l) <= maxOwnState() {
			return l
		}
	}
	return filepath.Join(shortRoot, "pws-"+strconv.Itoa(os.Getuid()), name)
}

// runtimeDir is XDG_RUNTIME_DIR where it is a folder of this account's
// that no other can open, else "".
func (s *Service) runtimeDir() string {
	if d := s.p.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(d) && privateDir(d, false) == "" {
		return filepath.Clean(d)
	}
	return ""
}

// shortRoot is where the short link's folder is made without
// XDG_RUNTIME_DIR; a test's own folder in tests.
var shortRoot = "/tmp"

// ensureShortState makes the short link, or finds it as it must be: in a
// folder of this account's that no other can open (one in /tmp made 0700
// and found so on each start, never followed where it is a link), leading
// to the state folder. Anything else there is replaced: no one else can
// write in that folder.
func (s *Service) ensureShortState(link string) string {
	dir, target := filepath.Dir(link), filepath.Join(s.endpointBase(), "endpoint")
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "its folder could not be made: " + err.Error()
	}
	exact := dir != filepath.Clean(s.p.Getenv("XDG_RUNTIME_DIR"))
	if exact {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return dir + " could not be made: " + err.Error()
		}
	}
	if why := privateDir(dir, exact); why != "" {
		return why
	}
	if to, err := os.Readlink(link); err == nil && to == target {
		return ""
	}
	if err := os.Remove(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return link + " could not be replaced: " + err.Error()
	}
	if err := os.Symlink(target, link); err != nil {
		return link + " could not be made: " + err.Error()
	}
	return ""
}

// privateDir is why d is not a folder of this account's that no other can
// open (exactly 0700 where exact), "" where it is. A link is not followed.
func privateDir(d string, exact bool) string {
	fi, err := os.Lstat(d)
	if err != nil {
		return d + " is not there"
	}
	owner, ok := fileOwner(fi)
	switch {
	case !fi.IsDir():
		return d + " is not a folder"
	case !ok || owner != os.Geteuid():
		return d + " is another account's"
	case exact && fi.Mode().Perm() != 0o700, fi.Mode().Perm()&0o077 != 0:
		return fmt.Sprintf("%s can be opened by other accounts (%04o)", d, fi.Mode().Perm())
	}
	return ""
}

// NoSignIn is the endpoint daemon's sign-in folder: empty, and not writable.
func (s *Service) NoSignIn() string {
	if b := s.endpointBase(); b != "" {
		return filepath.Join(b, "no-sign-in")
	}
	return ""
}

// emptySignIn makes the sign-in folder, or finds it as it must be: a folder,
// empty, 0500.
func (s *Service) emptySignIn() error {
	d := s.NoSignIn()
	if d == "" {
		return &EndpointDaemonError{Why: "the Studio has no folder for it"}
	}
	if err := os.MkdirAll(filepath.Dir(d), 0o700); err != nil {
		return &EndpointDaemonError{Why: "its folder could not be made: " + err.Error()}
	}
	if err := os.Mkdir(d, 0o500); err != nil && !errors.Is(err, fs.ErrExist) {
		return &EndpointDaemonError{Why: "its sign-in folder could not be made: " + err.Error()}
	}
	if why := signInLeft(d); why != "" {
		return &EndpointDaemonError{Why: why, SignIn: true}
	}
	return os.Chmod(d, 0o500)
}

// signInLeft is why folder d is not an empty sign-in folder, "" where it is.
func signInLeft(d string) string {
	fi, err := os.Lstat(d)
	if err != nil {
		return "its sign-in folder is not there"
	}
	if !fi.IsDir() {
		return d + " is not a folder"
	}
	es, err := os.ReadDir(d)
	if err != nil {
		return "its sign-in folder could not be read: " + err.Error()
	}
	if len(es) > 0 {
		return "a sign-in was left in its folder (" + es[0].Name() + ")"
	}
	return ""
}

// EndpointDaemonError is the endpoint daemon not used, and why.
type EndpointDaemonError struct {
	Why string
	// SignIn: something was written into its sign-in folder; it starts
	// again with a new, empty one (StartEndpointAgain).
	SignIn bool
}

func (e *EndpointDaemonError) Error() string {
	return "piko for your endpoint is not used: " + e.Why + "."
}

// endpointEnv is the endpoint daemon's whole environment: what a terminal
// needs, the person's proxy and certificate settings, its own folders, and
// nothing else of the Studio's.
// EndpointEnvKeys is the environment piko is given where it reaches the
// person's endpoints: the endpoint daemon, and the Studio's piko commands
// (pikoinstall), so a person behind a proxy or with a private certificate
// authority is reached by both. None of the Studio's keys or tokens, nor
// an ACTIVATE platform's variables.
var EndpointEnvKeys = []string{"HOME", "USER", "LOGNAME", "SHELL", "PATH", "LANG", "LANGUAGE", "LC_ALL", "LC_CTYPE", "TZ", "TERM", "TMPDIR",
	"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "SSH_AUTH_SOCK",
	"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy", "ALL_PROXY", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR"}

func (s *Service) endpointEnv() []string {
	var env []string
	for _, k := range EndpointEnvKeys {
		if v := s.p.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return append(env, "XDG_STATE_HOME="+s.endpointState(), "PW_CREDENTIALS_DIR="+s.NoSignIn())
}

// endpointFields is the part of a Service this file keeps.
type endpointFields struct {
	endpoint *localClient

	endpointStart    sync.Mutex
	endpointFailed   error
	endpointFailedAt time.Time
	// endpointSaid is why the endpoint daemon's last start failed, "" since
	// one worked (EndpointNotStarted), read without waiting for a start.
	endpointSaid atomic.Pointer[string]

	// endpointSock is the endpoint daemon's socket in another package's
	// tests (TestEndpointSocket).
	endpointSock string

	// endpointOurs is the endpoint daemon this Studio was proved to start
	// (endpointours.go); peerOf, startOf, clockOf and bootOf stand in for
	// the kernel's answers in tests.
	endpointOurs startedDaemon
	peerOf       func(ctx context.Context) (pid, uid int, err error)
	startOf      func(pid int) (int64, error)
	clockOf      func() (int64, error)
	bootOf       func() (string, error)

	endpointMu sync.Mutex
	// endpointMade is the sessions made in the endpoint daemon by this
	// process, which have no file before their first turn.
	endpointMade map[string]bool

	// linked is the endpoint and address a chat's link keeps for a
	// session, which the chat module gives (SetLinkedEndpointURL): what a
	// send is compared with where the addresses kept beside the daemon
	// have none.
	linked atomic.Pointer[func(session string) (name, u string)]
}

// SetLinkedEndpointURL gives the chats' links' addresses for sessions.
func (s *Service) SetLinkedEndpointURL(f func(session string) (name, u string)) {
	if s.linked.Load() == nil {
		s.linked.Store(&f)
	}
}

// TestEndpointSocket has the endpoint daemon answer at sock, in another
// package's tests. It panics outside a test.
func (s *Service) TestEndpointSocket(sock string) {
	if !testing.Testing() {
		panic("pwcode: TestEndpointSocket outside a test")
	}
	s.endpointSock = sock
	read := s.processOf
	s.processOf = func(at daemonAt, pid int) (string, error) {
		if at.endpoint {
			return "uid 1\nme 1\nenv yes\nargs pw code daemon run\nfile " + s.NoSignIn() + "/.credentials\n", nil
		}
		if read == nil {
			return "", errors.New("no process in this test")
		}
		return read(at, pid)
	}
	_ = s.emptySignIn()
}

func (s *Service) dialEndpoint(ctx context.Context) (net.Conn, error) {
	if s.endpointSock != "" && s.EndpointsOn() {
		return (&net.Dialer{}).DialContext(ctx, "unix", s.endpointSock)
	}
	state := s.endpointState()
	if state == "" {
		return nil, fs.ErrNotExist
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(state, "pw", "code-"+HostKey()+".sock"))
}

// EndpointHas reports whether session id is the endpoint daemon's.
func (s *Service) EndpointHas(id string) bool {
	if id == "" {
		return false
	}
	s.endpointMu.Lock()
	made := s.endpointMade[id]
	s.endpointMu.Unlock()
	return made || stored(s.endpointState(), id)
}

func (s *Service) madeEndpoint(method, route string, v any) {
	path, _, _ := strings.Cut(route, "?")
	id := jsonv.Str(jsonv.Path(v, "id"))
	if method != http.MethodPost || id == "" || path != "/v1/sessions" && !strings.HasSuffix(path, "/fork") {
		return
	}
	s.endpointMu.Lock()
	defer s.endpointMu.Unlock()
	if s.endpointMade == nil {
		s.endpointMade = map[string]bool{}
	}
	s.endpointMade[id] = true
}

// EndpointNotStarted is why the endpoint daemon cannot answer, as its last
// start said, or, before any, where no folder has room for its socket: ""
// where neither, or the Studio runs none.
func (s *Service) EndpointNotStarted() string {
	if !s.EndpointsOn() {
		return ""
	}
	if said := s.endpointSaid.Load(); said != nil {
		return *said
	}
	if s.endpointBase() != "" && s.endpointState() == "" {
		return (&EndpointPathError{N: len(filepath.Join(s.endpointBase(), "endpoint")), Max: maxOwnState(), Link: s.shortState(), Host: HostKey()}).Error()
	}
	return ""
}

// EnsureEndpoint is the endpoint daemon's status, started if need be.
func (s *Service) EnsureEndpoint(ctx context.Context) (*jsonv.Object, error) {
	s.endpointStart.Lock()
	defer s.endpointStart.Unlock()
	if time.Since(s.endpointFailedAt) < ownRetry {
		return nil, s.endpointFailed
	}
	st, err := s.startEndpoint(ctx)
	s.endpointFailed, s.endpointFailedAt = nil, time.Time{}
	if err == nil {
		s.endpointSaid.Store(nil)
	}
	// pw not here started nothing, so it is looked for again at the next
	// ask: one put back meanwhile starts at once. One that stalled may
	// answer in a moment, so it is asked again then too.
	if err != nil && ctx.Err() == nil && !IsGone(err) && !Stalled(err) {
		s.endpointFailed, s.endpointFailedAt = err, time.Now()
		said := err.Error()
		s.endpointSaid.Store(&said)
		if s.ownLog != nil {
			s.ownLog.Warn("piko: the endpoint's did not start", "err", err.Error())
		}
	}
	return st, err
}

func (s *Service) startEndpoint(ctx context.Context) (*jsonv.Object, error) {
	state := s.endpointState()
	if state == "" {
		if s.EndpointsOn() && s.endpointBase() != "" {
			// On, with no folder whose socket path has room.
			return nil, &EndpointPathError{N: len(filepath.Join(s.endpointBase(), "endpoint")), Max: maxOwnState(), Link: s.shortState(), Host: HostKey()}
		}
		return nil, &EndpointDaemonError{Why: "this Studio runs none"}
	}
	if s.p.Stopped() {
		return nil, errStopped()
	}
	if state == s.shortState() {
		if why := s.ensureShortState(state); why != "" {
			return nil, &EndpointPathError{N: len(filepath.Join(s.endpointBase(), "endpoint")), Max: maxOwnState(), Why: why}
		}
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return nil, &EndpointDaemonError{Why: "its folder could not be made: " + err.Error()}
	}
	if err := s.emptySignIn(); err != nil {
		return nil, err
	}
	st, serr := s.statusOf(ctx, s.endpoint)
	if st == nil && Stalled(serr) {
		// One runs and does not answer: pw would wait on it as well, and
		// say so in its own words.
		return nil, serr
	}
	if st == nil {
		var err error
		if st, err = s.startAndProve(ctx); err != nil {
			return nil, err
		}
	}
	if why := UnusableReason(st); why != "" {
		return nil, &DaemonError{Message: why}
	}
	err := s.allowedEndpoint(ctx, st)
	var ee *EndpointDaemonError
	if errors.As(err, &ee) && ee.Why == whyUnread {
		// Found running, or not proved this Studio's: stopped and started
		// again once, its sessions kept.
		if st, err = s.startUnreadAgain(ctx, st, err); err != nil {
			return nil, err
		}
		if why := UnusableReason(st); why != "" {
			return nil, &DaemonError{Message: why}
		}
		err = s.allowedEndpoint(ctx, st)
	}
	if err != nil {
		return nil, err
	}
	return st, nil
}

// endpointStartOptions runs the start command alone, with no --context and
// no --platform-host, in endpointEnv().
func endpointStartOptions(s *Service) platform.ExecOptions {
	return platform.ExecOptions{Timeout: 30*time.Second + stopLimit, Environ: s.endpointEnv()}
}

func errText(err error) string { return platform.ErrText(err) }

// StartEndpointAgain stops the endpoint daemon and starts it with a new,
// empty sign-in folder: the old one is set aside, never read.
func (s *Service) StartEndpointAgain(ctx context.Context) (*jsonv.Object, error) {
	// The old process may have read what was left in the folder: nothing
	// starts until it is gone.
	old := 0
	if st := s.Status(ctx, s.endpoint); st != nil {
		n, _ := jsonv.Num(jsonv.Path(st, "pid"))
		old = int(n)
	}
	if _, err := s.endpoint.Call(ctx, http.MethodPost, "/v1/shutdown", nil, stopLimit); err != nil && !notRunning(err) {
		var de *DaemonError
		if !errors.As(err, &de) || !de.Unreached {
			return nil, err
		}
	}
	if old > 1 {
		for until := time.Now().Add(stopLimit); s.daemonAlive(old); {
			if time.Now().After(until) || ctx.Err() != nil {
				return nil, &EndpointDaemonError{Why: fmt.Sprintf("the one before it (pid %d) did not end, so it was not started again", old)}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if d := s.NoSignIn(); d != "" {
		if _, err := os.Lstat(d); err == nil {
			aside := fmt.Sprintf("%s.left-%d", d, time.Now().Unix())
			if err := os.Rename(d, aside); err != nil {
				return nil, &EndpointDaemonError{Why: "its sign-in folder could not be set aside: " + err.Error()}
			}
		}
	}
	s.endpointStart.Lock()
	s.endpointFailed, s.endpointFailedAt = nil, time.Time{}
	s.endpointStart.Unlock()
	s.platforms.at(daemonAt{endpoint: true}.id()).forget()
	return s.EnsureEndpoint(ctx)
}

// allowedEndpoint refuses an endpoint daemon that is not as the Studio
// starts it. Its status is not taken for its platform: its process is read.
func (s *Service) allowedEndpoint(ctx context.Context, st *jsonv.Object) error {
	// No switch turns this check off (TestPlatformCheck is for the other
	// two): without it there is no endpoint daemon.
	if !s.EndpointsOn() {
		return &EndpointDaemonError{Why: "this Studio runs none"}
	}
	seen := s.platforms.at(daemonAt{endpoint: true}.id())
	seen.mu.Lock()
	defer seen.mu.Unlock()
	n, _ := jsonv.Num(jsonv.Path(st, "pid"))
	pid := int(n)
	why := ""
	if pid <= 1 {
		why = "it does not say which process it is"
	} else if seen.pid != pid || time.Now().After(seen.until) || seen.host != "" {
		out, err := s.readProcess(ctx, daemonAt{endpoint: true}, pid)
		if err != nil {
			why = "its process could not be read: " + err.Error()
		} else {
			f := parseProcess(out)
			if !f.env && s.startedHere(ctx, pid) {
				why = endpointStarted(f)
			} else {
				why = endpointProcess(f, s.NoSignIn())
			}
		}
		// A process's start, environment and command line do not change
		// while it runs; its folder is looked at on every request.
		seen.pid, seen.host, seen.until = pid, why, time.Now().Add(fixedKeep)
	} else {
		why = seen.host
	}
	if why == "" {
		why = signInLeft(s.NoSignIn())
		if why != "" {
			return &EndpointDaemonError{Why: why, SignIn: true}
		}
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &EndpointDaemonError{Why: why}
}

// endpointProcess is why process f is not the endpoint daemon as the Studio
// starts it, with sign-in folder dir; "" where it is.
func endpointProcess(f process, dir string) string {
	pwContext, host, _ := daemonFlags(f.args)
	switch {
	case f.uid == "" || f.uid != f.me:
		return "it runs as another account"
	case !f.env:
		return whyUnread
	case f.pwContext != "" || f.pwHost != "" || f.apiKey != "":
		return "it was started with a platform's variables"
	case pwContext != "" || host != "":
		return "it was started for a platform"
	case f.file == "" || filepath.Dir(f.file) != dir:
		return "it reads its sign-in from " + f.file
	}
	return ""
}

// forget drops what is kept of a daemon.
func (p *platformSeen) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pid, p.host, p.until, p.wrong = 0, "", time.Time{}, nil
}
