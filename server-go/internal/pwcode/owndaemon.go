package pwcode

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// The Studio's own pw code daemon. The account's daemon is the person's:
// its platform is whichever their terminal started it on, and it is never
// stopped for the Studio's sake. Where that is not the Studio's platform,
// the Studio runs a second one beside it, on its own, with a state folder
// of its own (XDG_STATE_HOME), which is all that tells two apart: pw keeps
// a daemon's socket, log, machine id and sessions there. The sign-ins and
// settings stay the account's, and so does the cache folder, since the
// lock that keeps two pw processes from renewing one sign-in at once is in
// it, and a sign-in renewed twice is signed out.

// place is which of this host's daemons a request is for.
type place int

const (
	// routed is whichever one the request's session is in, else whichever
	// is on the Studio's platform, the account's first.
	routed place = iota
	accounts
	studios
)

// maxOwnState bounds the own daemon's state folder: pw binds sockets in it
// ("pw/code-<key>.peer-<pid>.sock" the longest), and a socket's path may
// have 103 bytes.
func maxOwnState() int { return 103 - len("/pw/code-.peer-4194304.sock") - len(HostKey()) }

// ownState is the state folder of the Studio's own daemon, in the Studio's
// data where a socket's path has room for it, else beside pw's own or in
// the home folder; "" where the Studio cannot have one: on no platform, or told which socket
// to use.
func (s *Service) ownState() string {
	host := s.p.StudioHost()
	if !s.checksPlatform() || host == "" || s.p.Getenv("PW_CODE_SOCKET") != "" || s.p.IndexBase() == "" {
		return ""
	}
	base, err := filepath.Abs(s.p.IndexBase())
	if err != nil {
		return ""
	}
	// A Studio moved to another platform has another daemon.
	name := func(of string) string {
		sum := sha256.Sum256([]byte(of))
		return hex.EncodeToString(sum[:4])
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{
		filepath.Join(base, "pwcode", name(host)),
		filepath.Join(s.stateHome(), "pw-studio", name(base+"\x00"+host)),
		filepath.Join(home, ".pw-studio", name(base+"\x00"+host)),
	} {
		if filepath.IsAbs(dir) && len(dir) <= maxOwnState() {
			return dir
		}
	}
	return ""
}

// stateHome is XDG_STATE_HOME, as the account's pw resolves it.
func (s *Service) stateHome() string {
	if v := s.p.Getenv("XDG_STATE_HOME"); filepath.IsAbs(v) {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state")
}

func storeOf(state string) string { return filepath.Join(state, "pw", "code-sessions") }

// stored reports whether state has session id.
func stored(state, id string) bool {
	if state == "" || !IsRouteID(id) {
		return false
	}
	_, err := os.Stat(filepath.Join(storeOf(state), id+".jsonl"))
	return err == nil
}

// ownHas reports whether session id is the Studio's own daemon's.
func (s *Service) ownHas(id string) bool {
	if id == "" {
		return false
	}
	s.ownMu.Lock()
	made := s.ownMade[id]
	s.ownMu.Unlock()
	return made || stored(s.ownState(), id)
}

// LeftBehind reports whether session id is in the account's daemon's
// store and not in the one the Studio uses now, its own.
func (s *Service) LeftBehind(id string) bool {
	return s.ownState() != "" && !s.ownHas(id) && stored(s.stateHome(), id)
}

// madeOwn keeps the session an answer of the own daemon made, which has no
// file before its first turn.
func (s *Service) madeOwn(method, route string, v any) {
	path, _, _ := strings.Cut(route, "?")
	id := jsonv.Str(jsonv.Path(v, "id"))
	if method != http.MethodPost || id == "" || path != "/v1/sessions" && !strings.HasSuffix(path, "/fork") {
		return
	}
	s.ownMu.Lock()
	defer s.ownMu.Unlock()
	if s.ownMade == nil {
		s.ownMade = map[string]bool{}
	}
	s.ownMade[id] = true
}

// sessionOf is the session a route is about, "" for none.
func sessionOf(route string) string {
	path, _, _ := strings.Cut(route, "?")
	rest, ok := strings.CutPrefix(path, "/v1/sessions/")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, "/")
	if v, err := url.PathUnescape(id); err == nil {
		return v
	}
	return id
}

type sessionKey struct{}

// forSession is ctx for a connection that carries session id's events.
func forSession(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, sessionKey{}, id)
}

// notRunning is a dial that found no daemon.
func notRunning(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || isRefused(err)
}

// dialAt connects to the account's daemon or the Studio's own.
func (s *Service) dialAt(ctx context.Context, at place) (net.Conn, error) {
	if err := s.heldBack(ctx, at); err != nil {
		return nil, err
	}
	if at == endpoints {
		return s.dialEndpoint(ctx)
	}
	if at != studios {
		return s.dial(ctx)
	}
	state := s.ownState()
	if state == "" {
		return nil, fs.ErrNotExist
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(state, "pw", "code-"+HostKey()+".sock"))
}

// dialCheckedAt is dialAt for a request that carries the person's work:
// the daemon's status is asked on the connection, and one not on the
// Studio's platform is refused.
func (s *Service) dialCheckedAt(ctx context.Context, at place) (net.Conn, error) {
	conn, err := s.dialCheckedOnce(ctx, at)
	var ee *EndpointDaemonError
	if at == endpoints && errors.As(err, &ee) && ee.Why == whyUnread && !noStart(ctx) {
		// An endpoint daemon found running whose environment cannot be
		// read is stopped and started again once (endpointours.go).
		if _, err = s.EnsureEndpoint(ctx); err == nil {
			conn, err = s.dialCheckedOnce(ctx, at)
		}
	}
	return conn, err
}

func (s *Service) dialCheckedOnce(ctx context.Context, at place) (net.Conn, error) {
	conn, err := s.dialAt(ctx, at)
	if at == endpoints && notRunning(err) && !noStart(ctx) {
		if _, err = s.EnsureEndpoint(ctx); err == nil {
			conn, err = s.dialAt(ctx, at)
		}
	}
	if err != nil || !s.checksPlatform() {
		return conn, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	asked := time.Now()
	conn.SetDeadline(asked.Add(answerWait))
	st, err := statusOn(conn, bufio.NewReader(conn))
	s.noteStatus(ctx, at, err, time.Since(asked))
	if err == nil {
		conn.SetDeadline(time.Time{})
		if at == endpoints {
			err = s.allowedEndpoint(ctx, st)
		} else {
			err = s.allowed(ctx, daemonAt{own: at == studios}, st)
		}
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// leftWait is how long a daemon that is not running is waited for, as one
// being replaced by a newer pw, before a session in it is given up.
var leftWait = 3 * time.Second

// dialFor connects to the daemon session id is in, or with none to the
// one new sessions go to, and says which. The answer of the own daemon for
// a session left in the account's is that it has none, so the chat goes on
// in a new one.
func (s *Service) dialFor(ctx context.Context, id string) (net.Conn, place, error) {
	if s.ownState() == "" {
		conn, err := s.dialCheckedAt(ctx, accounts)
		return conn, accounts, err
	}
	// With the key saved under Settings, Accounts as what turns piko on,
	// a new session is the own daemon's, which has it (accountskey.go).
	keyed := (id == "" || !stored(s.stateHome(), id)) && AccountsKey(s.p) != ""
	if s.ownHas(id) || keyed {
		s.SettleOwnKey(ctx)
		conn, err := s.dialCheckedAt(ctx, studios)
		if notRunning(err) {
			if _, err = s.ensureOwn(ctx); err == nil {
				conn, err = s.dialCheckedAt(ctx, studios)
			}
		}
		return conn, studios, s.ownWaitsFor(err)
	}
	conn, err := s.dialCheckedAt(ctx, accounts)
	if notRunning(err) && id != "" && !s.sharesStart() {
		for until := time.Now().Add(leftWait); notRunning(err) && time.Now().Before(until) && ctx.Err() == nil; {
			time.Sleep(100 * time.Millisecond)
			conn, err = s.dialCheckedAt(ctx, accounts)
		}
	}
	pe := OnAnotherPlatform(err)
	if err == nil || pe == nil && !notRunning(err) || pe != nil && pe.unread || id != "" && pe == nil && s.sharesStart() {
		return conn, accounts, err
	}
	if c, oerr := s.dialCheckedAt(ctx, studios); oerr == nil {
		return c, studios, nil
	}
	return nil, accounts, err
}

// sharesStart reports whether the daemon the Studio starts may be the
// account's: where the pw CLI is signed in to another platform too, a
// terminal there would find it running on the Studio's.
func (s *Service) sharesStart() bool {
	studio := s.p.StudioHost()
	servers, _ := platform.ContextServers(s.p.CredentialsFile())
	for _, host := range servers {
		if host != "" && host != studio {
			return false
		}
	}
	return true
}

// ownRetry is how long after the own daemon did not start before it is
// tried again.
const ownRetry = time.Minute

// EnsureOwn is the status of the Studio's own daemon, started if need be,
// whatever the account's daemon is.
func (s *Service) EnsureOwn(ctx context.Context) (*jsonv.Object, error) { return s.ensureOwn(ctx) }

// ensureOwn is the status of the Studio's own daemon, started if need be.
func (s *Service) ensureOwn(ctx context.Context) (*jsonv.Object, error) {
	s.ownStart.Lock()
	defer s.ownStart.Unlock()
	if time.Since(s.ownFailedAt) < ownRetry {
		return nil, s.ownFailed
	}
	st, err := s.startOwn(ctx)
	s.ownFailed, s.ownFailedAt = nil, time.Time{}
	// One that stalled may answer in a moment, and one left to finish is
	// asked again at the next request: neither is kept.
	if err != nil && ctx.Err() == nil && !IsGone(err) && !Stalled(err) && OwnWaits(err) == nil {
		s.ownFailed, s.ownFailedAt = err, time.Now()
		if s.ownLog != nil {
			s.ownLog.Warn("piko: the Studio's own did not start", "err", err.Error())
		}
	}
	return st, err
}

func (s *Service) startOwn(ctx context.Context) (*jsonv.Object, error) {
	state := s.ownState()
	if state == "" {
		return nil, &DaemonError{Message: "the Studio cannot run a piko of its own here"}
	}
	if s.p.Stopped() {
		return nil, errStopped()
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return nil, &DaemonError{Message: "could not make the folder of the Studio's own piko: " + err.Error()}
	}
	env, mark := s.ownStartEnv(state)
	// The key it runs with is kept only where this start began it.
	ran := s.Status(ctx, s.own) != nil
	st, err := s.start(ctx, s.own, env)
	if err != nil {
		return nil, err
	}
	if !ran && st != nil {
		noteOwnMark(state, mark, pidOf(st))
	}
	if why := UnusableReason(st); why != "" {
		return nil, &DaemonError{Message: why}
	}
	if err := s.allowed(ctx, daemonAt{own: true}, st); err != nil {
		return nil, s.ownWaitsFor(err)
	}
	return st, nil
}

// retryOwn forgets that the own daemon did not start.
func (s *Service) retryOwn() {
	s.ownStart.Lock()
	defer s.ownStart.Unlock()
	s.ownFailed, s.ownFailedAt = nil, time.Time{}
}

// ranOwn reports whether the Studio ever ran a daemon of its own.
func (s *Service) ranOwn() bool {
	state := s.ownState()
	if state == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(state, "pw"))
	return err == nil
}

// listBoth is the sessions of both of this host's daemons that run on the
// Studio's platform.
func (s *Service) listBoth(ctx context.Context, route string, timeout time.Duration) (any, error) {
	ours, oerr := s.own.Call(ctx, http.MethodGet, route, nil, timeout)
	theirs, err := s.account.Call(ctx, http.MethodGet, route, nil, timeout)
	if oerr != nil {
		return theirs, err
	}
	if err != nil {
		// Not reached, or not there as pw is gone (gone): passed over.
		var de *DaemonError
		if OnAnotherPlatform(err) == nil && !(errors.As(err, &de) && (de.Unreached || de.Gone)) {
			return nil, err
		}
		return ours, nil
	}
	rows := func(v any) []any {
		if a := jsonv.Arr(v); a != nil {
			return a
		}
		return jsonv.Arr(jsonv.Path(v, "sessions"))
	}
	return append(append([]any{}, rows(theirs)...), rows(ours)...), nil
}

// ResumeCommand is what opens session id, on this host, in a terminal.
func (s *Service) ResumeCommand(id string) string {
	cmd := "pw code" // a command every supported pw has; pw piko is from 8.3.0
	if c := s.p.StudioContext(); c != "" {
		cmd += " --context " + shellWord(c)
	}
	return s.Command(id, cmd+" --resume "+shellWord(id))
}

// Command is cmd, a pw command for a terminal on this host, as it reaches
// the daemon session id is in.
func (s *Service) Command(id, cmd string) string {
	var words []string
	for _, kv := range s.daemonVars(s.daemonOf(id)) {
		k, v, _ := strings.Cut(kv, "=")
		words = append(words, k+"="+shellWord(v))
	}
	return strings.Join(append(words, cmd), " ")
}

// shellWord is v as one word of a shell's.
func shellWord(v string) string {
	if v != "" && !strings.ContainsFunc(v, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-", r)
	}) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// ownFields is the part of a Service this file keeps.
type ownFields struct {
	// own and account are each daemon by itself, where Local is routed.
	own, account *localClient

	ownMu sync.Mutex
	// ownMade is the sessions made in the own daemon by this process.
	ownMade map[string]bool

	ownStart    sync.Mutex
	ownFailed   error
	ownFailedAt time.Time
	// ownBusyAt: when SettleOwnKey last found a turn of it running.
	ownBusyAt time.Time
	// ownWaits: SettleOwnKey last left it running as it was busy.
	ownWaits atomic.Bool
	// ownOtherStopped is the key (keyMark) for which SettleOwnKey stopped
	// an own daemon the Studio did not start.
	ownOtherStopped string
	ownLog          *slog.Logger
	// refusedSaid is the reason logRefused logged last.
	refusedMu   sync.Mutex
	refusedSaid string
}
