// Package pwcode is a client for the pw code daemon, the process that hosts
// pw code sessions for one Unix user: this host's daemon over its
// owner-only Unix socket, and another machine's over `pw ssh` (bridge.go).
// It ports server/src/pwcode.ts and server/src/pwcodeBridge.ts.
//
// The daemon's API is versioned by an integer it reports; this client
// checks it by strict equality, as the CLI does, because a session request
// the daemon misreads would run with the wrong settings.
//
// Answers are JSON values as JSON.parse gives them (internal/jsonv), so a
// route that sends a daemon's answer on keeps the daemon's key order.
package pwcode

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
)

// ProtocolVersion is the daemon API this client speaks.
const ProtocolVersion = 2

// DaemonError is a failed daemon request: Status is the daemon's HTTP
// status when it answered, 0 when it did not.
type DaemonError struct {
	Message string
	Status  int
	// Code is the problem's code where the daemon gave one
	// (workspace_invalid).
	Code string
	// Unreached: the daemon was not reached, or did not answer in time,
	// on Site ("" for this host's); Message says what the pipe or socket
	// said.
	Unreached bool
	Site      string
	// dropped: the connection to Site closed before the login (pwssh), so
	// nothing of the request was sent; Message says so in plain words.
	dropped *pwssh.DroppedError
	// stale: it failed on a kept bridge whose proxy had gone, before it
	// reached a daemon (bridge.go), so it may be sent again.
	stale bool
	// Gone: no daemon was started, as pw is not on this computer (removed
	// by Remove piko or by hand); Message is PikoGone.
	Gone bool
	// Late: the daemon took the request and did not answer it in time, as
	// a stalled one does (a loaded computer, one waking up, a slow disk).
	Late bool
	// NotSent: the connection itself was not made (refused, or no
	// socket), so nothing of the request went out.
	NotSent bool
	// kept: a page's read refused at once, as its daemon is kept as
	// silent (silent.go); nothing was asked.
	kept bool
	// NotStarted: this computer's daemon was not reached, and the Studio
	// starts none here; Message says why (Service.NotStarted).
	NotStarted bool
}

// notReached is a dial that found no daemon: refused, or no socket.
type notReached struct{ err error }

func (n *notReached) Error() string { return n.err.Error() }
func (n *notReached) Unwrap() error { return n.err }

// NotSent reports whether err is a request to this host's daemon whose
// connection was not made (refused, or no socket), so nothing of it went
// out and it may be sent again as it is. A reset or a timeout after the
// connection was made is not.
func NotSent(err error) bool {
	var de *DaemonError
	return errors.As(err, &de) && de.NotSent
}

// Stalled reports whether err is a daemon that did not answer in time
// (DaemonError.Late): it may answer again soon, so nothing is started in
// its place and its failure is not kept for long.
func Stalled(err error) bool {
	var de *DaemonError
	return errors.As(err, &de) && de.Unreached && de.Late
}

// answerWait is how long this host's daemon has to answer its status, and
// callWait a request that names no time of its own.
var (
	answerWait = 5 * time.Second
	callWait   = 30 * time.Second
)

// TestWaits sets answerWait and callWait in a package's tests, whose
// stand-in daemons are frozen to stall, and gives the way to put them
// back. It panics outside a test.
func TestWaits(answer, call time.Duration) (restore func()) {
	if !testing.Testing() {
		panic("pwcode: TestWaits outside a test")
	}
	a, c := answerWait, callWait
	answerWait, callWait = answer, call
	return func() { answerWait, callWait = a, c }
}

func (e *DaemonError) Error() string { return e.Message }

// PikoGone is what a chat on this computer is told where piko cannot start
// as pw is not here any more, in place of what starting it said.
const PikoGone = "piko is not on this computer any more."

// Gone is the error of a daemon not started as pw is not on this computer.
func Gone() error { return &DaemonError{Message: PikoGone, Gone: true} }

// IsGone reports whether err is a daemon not started as pw is not on this
// computer (PikoGone).
func IsGone(err error) bool {
	var de *DaemonError
	return errors.As(err, &de) && de.Gone
}

// startCommand runs pw's command that starts a daemon. Where pw is not
// where the Studio last found it, it is looked for again once, so one put
// back since, by Install or by hand, is used with no restart; where it is
// nowhere, the error is PikoGone.
func (s *Service) startCommand(ctx context.Context, args []string, o platform.ExecOptions) error {
	_, err := s.p.Exec(ctx, args, o)
	if platform.IsMissing(err) {
		if f, _ := s.p.FindCLI(); f != "" {
			_, err = s.p.Exec(ctx, args, o)
		}
		if platform.IsMissing(err) {
			s.pwGone.Store(true)
			return Gone()
		}
	}
	s.pwGone.Store(false)
	return err
}

// Unwrap is the connection that was dropped, where one was.
func (e *DaemonError) Unwrap() error {
	if e.dropped == nil {
		return nil
	}
	return e.dropped
}

// droppedError is d as a failed daemon request.
func droppedError(d *pwssh.DroppedError) *DaemonError {
	return &DaemonError{Message: d.Error(), Unreached: true, Site: d.Site, dropped: d}
}

// Client is where daemon requests go: this host's socket, or another
// machine's daemon through the bridge.
type Client interface {
	// Site is "local", or the platform resource the daemon runs on.
	Site() string
	// Call sends one request; timeout 0 is the client's default. The
	// answer is the parsed JSON body (nil for an empty one).
	Call(ctx context.Context, method, route string, body any, timeout time.Duration) (any, error)
}

// Service is one process's daemon access: the local daemon, the bridges
// to remote ones, and the start of the local daemon.
type Service struct {
	p *platform.Platform

	local *localClient

	startMu  sync.Mutex
	starting *startFlight

	// pwGone is set where a start found pw nowhere, until pw is found
	// again: this host's daemon not answering meanwhile is that (gone).
	pwGone atomic.Bool

	bridges *bridges

	signInOnce sync.Once
	deviceOnce sync.Once
	device     *devices
	signIn     *signIns

	// platforms is which platform each daemon was found on
	// (daemonplatform.go); processOf stands in for reading a daemon's
	// process and checkPlatform has the check made, in tests.
	platforms     platformChecks
	processOf     func(at daemonAt, pid int) (string, error)
	checkPlatform bool

	ownFields
	endpointFields
	reapFields
	silentFields
}

type startFlight struct {
	done chan struct{}
	st   *jsonv.Object
	err  error
}

// New is the daemon access for p.
func New(p *platform.Platform) *Service {
	s := &Service{p: p}
	s.local = &localClient{s: s}
	s.account, s.own = &localClient{s: s, at: accounts}, &localClient{s: s, at: studios}
	s.endpoint = &localClient{s: s, at: endpoints}
	s.bridges = newBridges(s)
	return s
}

// Local is this host's daemon.
func (s *Service) Local() Client { return s.local }

// Account is this host's daemon of the account (pw's own state folder),
// whichever platform it is on.
func (s *Service) Account() Client { return s.account }

// Own is the Studio's own daemon on this host (owndaemon.go), there or not.
func (s *Service) Own() Client { return s.own }

// IsLocal reports whether c is this host's daemon.
func (s *Service) IsLocal(c Client) bool { _, ok := c.(*localClient); return ok }

type localClient struct {
	s  *Service
	at place
}

func (l *localClient) Site() string { return "local" }

func (l *localClient) Call(ctx context.Context, method, route string, body any, timeout time.Duration) (any, error) {
	if l.at == endpoints {
		if err := l.s.endpointRefused(ctx, method, route, body); err != nil {
			return nil, err
		}
		v, err := l.call(ctx, method, route, body, timeout)
		if err == nil {
			l.s.keepMadeURL(method, route, body, v)
		}
		return v, l.gone(err)
	} else if err := l.s.endpointElsewhere(method, route, body); err != nil {
		return nil, err
	}
	v, err := l.call(ctx, method, route, body, timeout)
	return v, l.gone(err)
}

// gone is err, or Gone where err is this host's daemon not reached and pw
// has gone from this computer: none answers until pw is back, and a person
// is told that, not what the socket said. So with no start of the Studio's
// made first: a daemon that ended as pw went, under a chat left open, is
// not started before that chat's next message is refused. One that took
// the request and did not answer in time runs (a stall), and is said as
// before, unless a start found pw nowhere; so is a daemon not reached on a
// computer where pw was never found, from which it has not gone.
func (l *localClient) gone(err error) error {
	var de *DaemonError
	if !errors.As(err, &de) || !de.Unreached || (de.Late && !l.s.pwGone.Load()) {
		return err
	}
	if f, _ := l.s.p.FindCLI(); f != "" {
		l.s.pwGone.Store(false)
		return l.notStarted(err, de)
	}
	if !l.s.pwGone.Load() && !l.s.p.CLIFoundOnce() {
		return l.notStarted(err, de)
	}
	return Gone()
}

// notStarted is err, a daemon of this computer's not reached, or where the
// Studio starts none here (Service.NotStarted) the reason, so each page says
// the same as the chat. The endpoint daemon is not one of these.
func (l *localClient) notStarted(err error, de *DaemonError) error {
	if l.at == endpoints || de.Late || de.Site != "" {
		return err
	}
	why := l.s.NotStarted()
	if why == nil {
		return err
	}
	return &DaemonError{Message: why.Error(), Status: http.StatusConflict, Unreached: true, NotSent: de.NotSent, NotStarted: true}
}

// NotStarted is why the Studio starts no daemon on this computer for the
// chats (the account's or its own), in the words the chat says it with:
// what start finds (platform.DaemonTarget). nil where it would start one.
func (s *Service) NotStarted() error {
	if s.AccountsKeyOn() {
		// The Studio's own starts with the key saved under Accounts.
		return nil
	}
	_, err := s.p.DaemonTarget()
	return err
}

// NotStartedWhy is why no daemon was started on this computer where err
// is a daemon not reached for that reason, "" otherwise.
func NotStartedWhy(err error) string {
	var de *DaemonError
	if errors.As(err, &de) && de.NotStarted {
		return de.Message
	}
	return ""
}

// call is Call without the endpoint daemon's rules.
func (l *localClient) call(ctx context.Context, method, route string, body any, timeout time.Duration) (any, error) {
	if method == http.MethodGet {
		ctx = pageRead(ctx)
	}
	path, _, _ := strings.Cut(route, "?")
	if l.at == routed && method == http.MethodGet && path == "/v1/sessions" && l.s.ranOwn() {
		return l.s.listBoth(ctx, route, timeout)
	}
	tr, used := l.s.transport(l.at, route)
	client := &http.Client{Transport: tr}
	defer client.CloseIdleConnections()
	asked := time.Now()
	v, err := Request(ctx, client, method, route, body, timeout)
	l.s.noteAnswer(ctx, used(), path, err, time.Since(asked))
	if err == nil && used() == studios {
		l.s.madeOwn(method, route, v)
	}
	if err == nil && used() == endpoints {
		l.s.madeEndpoint(method, route, v)
	}
	return v, err
}

// Doer sends one HTTP request (an *http.Client, or a bridge's pipe).
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Request is daemonRequest: one request through client, which reaches the
// daemon. The timeout (default 30 s) is a plain timer.
func Request(ctx context.Context, client Doer, method, route string, body any, timeout time.Duration) (any, error) {
	if timeout <= 0 {
		timeout = callWait
	}
	var payload []byte
	if body != nil {
		b, err := jsonv.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = b
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rd io.Reader
	if len(payload) > 0 {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(cctx, method, "http://daemon"+route, rd)
	if err != nil {
		return nil, &DaemonError{Message: "piko daemon unreachable: " + err.Error(), Unreached: true}
	}
	req.Host = "daemon"
	req.Header.Set("Accept", "application/json")
	if len(payload) > 0 {
		req.Header.Set("Content-Type", "application/json")
		req.ContentLength = int64(len(payload))
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, transportError(cctx, err)
	}
	defer res.Body.Close()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, transportError(cctx, err)
	}
	var parsed any
	if len(text) > 0 {
		if v, err := jsonv.Decode(text); err == nil {
			parsed = v
		}
	}
	if res.StatusCode >= 400 {
		return nil, statusError(res.StatusCode, parsed, text)
	}
	return parsed, nil
}

// statusError is a daemon's refusal, worded from its problem's detail or
// title, else its body.
func statusError(status int, parsed any, text []byte) error {
	detail, code := "", ""
	if o := jsonv.Obj(parsed); o != nil {
		code = jsonv.String(jsonv.Path(o, "code"))
		d, _ := o.Get("detail")
		t, _ := o.Get("title")
		switch {
		case jsonv.Truthy(d):
			detail = jsonv.String(d)
		case jsonv.Truthy(t):
			detail = jsonv.String(t)
		}
	}
	if detail == "" {
		detail = sliceRunes(string(text), 200)
	}
	if detail == "" {
		detail = strconv.Itoa(status)
	}
	if WantsModel(detail) {
		return &DaemonError{Message: NoModel, Status: status}
	}
	return &DaemonError{Message: "piko daemon: " + detail, Status: status, Code: code}
}

// goneRe is pw code's refusal of a folder that is not there: a session's
// (`this session's workspace "<dir>" no longer exists`) or a new one's
// (`workspace "<dir>" does not exist`).
var goneRe = regexp.MustCompile(`(?:workspace|directory) "([^"]+)" (?:no longer exists|does not exist)`)

// FolderGone is the folder an error says is not there, for a session whose
// folder is gone or a new session in one that does not exist; "" for any
// other error.
func FolderGone(err error) string {
	if err == nil {
		return ""
	}
	if m := goneRe.FindStringSubmatch(err.Error()); m != nil {
		return m[1]
	}
	return ""
}

// FolderGoneIn is FolderGone for an answer's text.
func FolderGoneIn(said string) string {
	if m := goneRe.FindStringSubmatch(said); m != nil {
		return m[1]
	}
	return ""
}

// NotStored is whether err is the daemon's answer for a session it does
// not have: not found, and not one it has saved but not taken up ("not
// live").
func NotStored(err error) bool {
	var de *DaemonError
	return errors.As(err, &de) && de.Status == http.StatusNotFound && !de.Unreached &&
		!strings.Contains(strings.ToLower(de.Message), "not live")
}

// NoModel is what the Studio says where pw code has no model to run on: pw
// code's own words send the person to its terminal.
const NoModel = "No model is set. Choose one beside the message box, or add one under Settings, Accounts."

// WantsModel is whether a refusal is pw code's for want of a model.
func WantsModel(said string) bool {
	return strings.Contains(said, "model is required") && strings.Contains(said, "interactive TUI")
}

// Bytes is an answer whose body is not JSON, such as an image, as it came.
type Bytes struct {
	Type string
	Body []byte
}

// ByteGetter is a Client that can also read a body that is not JSON.
type ByteGetter interface {
	GetBytes(ctx context.Context, route string, max int64) (*Bytes, error)
}

// RequestBytes is a GET through client whose answer is kept as it came, up
// to max bytes; a longer one is refused rather than cut.
func RequestBytes(ctx context.Context, client Doer, route string, max int64) (*Bytes, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "http://daemon"+route, nil)
	if err != nil {
		return nil, &DaemonError{Message: "piko daemon unreachable: " + err.Error(), Unreached: true}
	}
	req.Host = "daemon"
	res, err := client.Do(req)
	if err != nil {
		return nil, transportError(cctx, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, transportError(cctx, err)
	}
	if res.StatusCode >= 400 {
		parsed, _ := jsonv.Decode(body)
		return nil, statusError(res.StatusCode, parsed, body)
	}
	if int64(len(body)) > max {
		return nil, &DaemonError{Message: "piko daemon: the answer is larger than the Studio passes on", Status: http.StatusBadGateway}
	}
	return &Bytes{Type: res.Header.Get("Content-Type"), Body: body}, nil
}

// Stream is an answer handed on as it arrives: its media type, and its
// body, which the caller closes.
type Stream struct {
	Type string
	Body io.ReadCloser
}

// StreamGetter is a Client that can hand a GET's answer on as it arrives,
// for a large one whose start is of use before its end: a transcript the
// daemon answers tail first.
type StreamGetter interface {
	GetStream(ctx context.Context, route string) (*Stream, error)
}

// streamLimit is how long a streamed answer may take in all, so a stalled
// machine or relay never holds the request open.
var streamLimit = 2 * time.Minute

// RequestStream is a GET through client whose body is handed back unread.
// A refusal (a status of 400 or more) is read and returned as the daemon's
// error, as Request returns it.
func RequestStream(ctx context.Context, client Doer, route string) (*Stream, error) {
	cctx, cancel := context.WithTimeout(ctx, streamLimit)
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "http://daemon"+route, nil)
	if err != nil {
		cancel()
		return nil, &DaemonError{Message: "piko daemon unreachable: " + err.Error(), Unreached: true}
	}
	req.Host = "daemon"
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		cancel()
		return nil, transportError(cctx, err)
	}
	if res.StatusCode >= 400 {
		defer cancel()
		defer res.Body.Close()
		text, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		parsed, _ := jsonv.Decode(text)
		return nil, statusError(res.StatusCode, parsed, text)
	}
	return &Stream{Type: res.Header.Get("Content-Type"), Body: cancelOnClose{res.Body, cancel}}, nil
}

// cancelOnClose ends a streamed request's deadline with its body.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// GetStream hands on a GET's answer from this host's daemon as it arrives.
func (l *localClient) GetStream(ctx context.Context, route string) (*Stream, error) {
	ctx = pageRead(ctx)
	tr, _ := l.s.transport(l.at, route)
	client := &http.Client{Transport: tr}
	st, err := RequestStream(ctx, client, route)
	return st, l.gone(err)
}

func (l *localClient) GetBytes(ctx context.Context, route string, max int64) (*Bytes, error) {
	ctx = pageRead(ctx)
	tr, _ := l.s.transport(l.at, route)
	client := &http.Client{Transport: tr}
	defer client.CloseIdleConnections()
	b, err := RequestBytes(ctx, client, route, max)
	return b, l.gone(err)
}

// transportError is how Node's request reports a connection that failed:
// its errno code, else its message.
func transportError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &DaemonError{Message: "piko daemon did not answer in time", Unreached: true, Late: true}
	}
	var de *DaemonError
	if errors.As(err, &de) {
		return de
	}
	if pe := OnAnotherPlatform(err); pe != nil {
		return pe
	}
	if w := OwnWaits(err); w != nil {
		return w
	}
	var ee *EndpointDaemonError
	if errors.As(err, &ee) {
		return ee
	}
	if d := pwssh.Of(err); d != nil {
		return droppedError(d)
	}
	// The socket took the request and the daemon did not answer within
	// the time its status is given (dialCheckedOnce).
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &DaemonError{Message: "piko daemon did not answer in time", Unreached: true, Late: true}
	}
	var st *errStale
	var nr *notReached
	return &DaemonError{Message: "piko daemon unreachable: " + errCode(err), Unreached: true, stale: errors.As(err, &st), NotSent: errors.As(err, &nr)}
}

func errCode(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if n := errnoNames[errno]; n != "" {
			return n
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "ECONNRESET" // Node: "socket hang up", code ECONNRESET
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

var errnoNames = map[syscall.Errno]string{
	syscall.ENOENT: "ENOENT", syscall.ECONNREFUSED: "ECONNREFUSED", syscall.EACCES: "EACCES",
	syscall.ECONNRESET: "ECONNRESET", syscall.EPIPE: "EPIPE", syscall.ENOTSOCK: "ENOTSOCK",
	syscall.ETIMEDOUT: "ETIMEDOUT", syscall.EPERM: "EPERM",
}

func sliceRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

/* ---- status ---- */

// Status is daemonStatus: the daemon's status object, or nil when nothing
// answers (5 s locally, 60 s over a bridge).
func (s *Service) Status(ctx context.Context, c Client) *jsonv.Object {
	st, _ := s.statusOf(ctx, c)
	return st
}

// statusOf is Status, and why there is none: a daemon that did not answer
// in time is Stalled.
func (s *Service) statusOf(ctx context.Context, c Client) (*jsonv.Object, error) {
	if c == nil {
		c = s.local
	}
	t := 60 * time.Second
	if s.IsLocal(c) {
		t = answerWait
	}
	v, err := c.Call(ctx, http.MethodGet, "/v1/status", nil, t)
	if err != nil {
		if s.IsLocal(c) {
			s.reapDaemons(0)
		}
		return nil, err
	}
	o := jsonv.Obj(v)
	if o != nil && s.IsLocal(c) {
		s.noteDaemon(o)
	}
	if o == nil && v != nil {
		// A daemon answering something other than an object: what the
		// fields read as in Node (undefined) is no object at all here.
		return jsonv.NewObject(), nil
	}
	return o, nil
}

// UnusableReason is unusableReason: why the daemon cannot be used, or "".
func UnusableReason(st *jsonv.Object) string {
	if st == nil {
		return "no piko daemon answers on this host"
	}
	pv, _ := st.Get("protocolVersion")
	if f, ok := pv.(float64); !ok || f != ProtocolVersion {
		shown := "undefined"
		switch {
		case !st.Has("protocolVersion"):
		case pv == nil:
			shown = "null"
		default:
			shown = jsonv.String(pv)
		}
		return "the piko daemon speaks protocol " + shown + "; this Studio speaks " + strconv.Itoa(ProtocolVersion)
	}
	return ""
}

// EnsureDaemon is ensureDaemon: the local daemon's status, starting it on
// the Studio's platform (`pw code daemon start --context ctx
// --platform-host host`, then up to 40 polls 250 ms apart) when none
// answers. Where the one that answers is on another platform, or a
// terminal may want it on one, it is the Studio's own daemon's instead
// (owndaemon.go), and where there can be none, a PlatformError.
// Concurrent callers share one start.
func (s *Service) EnsureDaemon(ctx context.Context) (*jsonv.Object, error) {
	s.startMu.Lock()
	f := s.starting
	if f == nil {
		f = &startFlight{done: make(chan struct{})}
		s.starting = f
		go func() {
			f.st, f.err = s.ensure(context.WithoutCancel(ctx))
			s.startMu.Lock()
			s.starting = nil
			s.startMu.Unlock()
			close(f.done)
		}()
	}
	s.startMu.Unlock()
	select {
	case <-f.done:
		return f.st, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) ensure(ctx context.Context) (*jsonv.Object, error) {
	if s.AccountsKeyOn() {
		// The key saved under Settings, Accounts turns piko on: the
		// Studio's own daemon has it (accountskey.go).
		s.settleOwnKey(ctx, true)
		return s.ensureOwn(ctx)
	}
	st, statusErr := s.statusOf(ctx, s.account)
	if st == nil && s.p.Stopped() {
		return nil, errStopped()
	}
	var refused error
	if st != nil {
		if why := UnusableReason(st); why != "" {
			return nil, &DaemonError{Message: why}
		}
		if refused = s.allowed(ctx, daemonAt{}, st); refused == nil {
			return st, nil
		}
		if pe := OnAnotherPlatform(refused); pe == nil || pe.unread {
			return nil, refused
		}
	}
	// The account's daemon is left as it is: the Studio has its own beside
	// it, where one can run.
	if s.ownState() != "" && (refused != nil || !s.sharesStart()) {
		if own, err := s.ensureOwn(ctx); err == nil {
			return own, nil
		}
	}
	if refused != nil {
		return nil, refused
	}
	if Stalled(statusErr) {
		// It took the request and did not answer: start would ask it its
		// status again and say the same, answerWait later.
		return nil, statusErr
	}
	st, err := s.start(ctx, s.account, nil)
	if err != nil {
		return nil, err
	}
	if why := UnusableReason(st); why != "" {
		return nil, &DaemonError{Message: why}
	}
	if err := s.allowed(ctx, daemonAt{}, st); err != nil {
		return nil, err
	}
	return st, nil
}

// errStopped is a daemon not started, since it would run on the pw CLI's
// sign-in, which the Studio was told to stop using.
func errStopped() error {
	return &DaemonError{Message: "The Studio is not using the pw CLI, so it does not start piko. Choose Use it again under Settings, Accounts."}
}

// start starts c's daemon on the Studio's platform, with env over the
// Studio's own environment, and gives its status, nil where it does not
// answer. One already running is left as it is.
func (s *Service) start(ctx context.Context, c *localClient, env map[string]string) (*jsonv.Object, error) {
	st, err := s.statusOf(ctx, c)
	if st != nil {
		return st, nil
	}
	if Stalled(err) {
		// One runs and does not answer: pw would wait on it as well, and
		// say so in its own words.
		return nil, err
	}
	target, err := s.p.DaemonTargetWith(env["PW_API_KEY"])
	if err != nil {
		s.logRefused(err)
		return nil, &DaemonError{Message: err.Error()}
	}
	args := append([]string{"code", "daemon", "start"}, target...)
	// pw waits out a daemon that is still stopping before it starts one.
	if err := s.startCommand(ctx, args, platform.ExecOptions{Timeout: 30*time.Second + stopLimit, Env: env}); err != nil {
		if IsGone(err) {
			return nil, err
		}
		return nil, &DaemonError{Message: "could not start the piko daemon: " + sliceRunes(trimJS(platform.ErrText(err)), 300), Unreached: true}
	}
	for i := 0; i < 40 && st == nil; i++ {
		time.Sleep(250 * time.Millisecond)
		st = s.Status(ctx, c)
	}
	return st, nil
}

var wsTrim = regexp.MustCompile(`^[\s\x{feff}\x{a0}]+|[\s\x{feff}\x{a0}]+$`)

func trimJS(s string) string { return wsTrim.ReplaceAllString(s, "") }

/* ---- sessions ---- */

func sid(id string) string { return "/v1/sessions/" + platform.EncodeURIComponent(id) }

// PlanMode is the permission mode of a session that only plans; defaultMode
// is the one pw code starts in where it was never told another.
const (
	PlanMode    = "plan"
	defaultMode = "accept-edits"
)

// CreateSession is POST /v1/sessions with the request as given (an
// object whose absent fields are left out, as Node's). Where Claude Code
// accounts are off for the person ctx is for (ClaudeCode), a session on a
// claude-code/ model or a Claude account is refused before pw code is
// asked, and one pw code starts on such a model by its own default is
// archived and refused.
//
// pw code keeps the mode of any session, /plan's too, as the mode of every
// later one that names none. A session the Studio makes starts as its
// settings say, so one that names no mode (where the machine did not say
// what it takes) and comes up in plan mode unasked is made again in pw
// code's own default.
func CreateSession(ctx context.Context, c Client, req *jsonv.Object) (*jsonv.Object, error) {
	if err := ClaudeCodeRefused(ctx, req); err != nil {
		return nil, err
	}
	s, err := obj(c.Call(ctx, http.MethodPost, "/v1/sessions", req, 0))
	if err == nil && jsonv.String(jsonv.Path(s, "permissionMode")) == PlanMode && jsonv.String(jsonv.Path(req, "permissionMode")) == "" {
		// Nothing was said in it.
		if id := jsonv.String(jsonv.Path(s, "id")); id != "" {
			_, _ = c.Call(ctx, http.MethodDelete, sid(id), nil, 0)
		}
		req = req.Clone()
		req.Set("permissionMode", defaultMode)
		s, err = obj(c.Call(ctx, http.MethodPost, "/v1/sessions", req, 0))
	}
	if err == nil && s != nil && IsClaudeModel(jsonv.String(jsonv.Path(s, "model"))) {
		if why := ClaudeCodeOff(ctx); why != "" {
			if id := jsonv.String(jsonv.Path(s, "id")); id != "" {
				_, _ = ArchiveSession(ctx, c, id)
			}
			return nil, apierr.New(403, "%s piko started the session on its default model, %s; choose another model, such as under Settings, External access, piko model.", why, jsonv.String(jsonv.Path(s, "model")))
		}
	}
	return s, err
}

// ListSessions is GET /v1/sessions, each preview without the Studio's words.
func ListSessions(ctx context.Context, c Client) (any, error) {
	v, err := c.Call(ctx, http.MethodGet, "/v1/sessions", nil, 0)
	// Each session's preview without the Studio's words (studiowords.go).
	for _, row := range jsonv.Arr(v) {
		if o := jsonv.Obj(row); o != nil {
			if p, ok := o.Get("preview"); ok {
				if s, ok := p.(string); ok && HasStudioWords(s) {
					o.Set("preview", WithoutPreviewWords(s))
				}
			}
		}
	}
	return v, err
}

// GetSession is GET /v1/sessions/:id.
func GetSession(ctx context.Context, c Client, id string) (*jsonv.Object, error) {
	return obj(c.Call(ctx, http.MethodGet, sid(id), nil, 0))
}

// AttachSession loads a saved session into the daemon, which a goal needs.
func AttachSession(ctx context.Context, c Client, id string) (any, error) {
	return c.Call(ctx, http.MethodPost, sid(id)+"/attach", jsonv.NewObject(), 0)
}

// SessionMCP is GET /v1/sessions/:id/mcp.
func SessionMCP(ctx context.Context, c Client, id string) (any, error) {
	return c.Call(ctx, http.MethodGet, sid(id)+"/mcp", nil, 0)
}

// ReconnectMCP is POST /v1/sessions/:id/mcp/:name/reconnect: the session
// connects to that MCP server again and lists its tools anew.
func ReconnectMCP(ctx context.Context, c Client, id, name string) (any, error) {
	return c.Call(ctx, http.MethodPost, sid(id)+"/mcp/"+platform.EncodeURIComponent(name)+"/reconnect", jsonv.NewObject(), 0)
}

// SetMCPEnabled is POST /v1/sessions/:id/mcp/:name/enabled.
func SetMCPEnabled(ctx context.Context, c Client, id, name string, on bool) (any, error) {
	return c.Call(ctx, http.MethodPost, sid(id)+"/mcp/"+platform.EncodeURIComponent(name)+"/enabled", jsonv.NewObject("enabled", on), 0)
}

// ArchiveSession is POST /v1/sessions/:id/archive.
func ArchiveSession(ctx context.Context, c Client, id string) (any, error) {
	return c.Call(ctx, http.MethodPost, sid(id)+"/archive", jsonv.NewObject(), 0)
}

// SendMessage queues a message as the session's next turn.
func SendMessage(ctx context.Context, c Client, id, text string) (*jsonv.Object, error) {
	return SendMessageWith(ctx, c, id, text, nil)
}

// Image is one image a message goes with, as SaveImage saved it: the
// placeholder its text names it by ("[Image #1]"), where the session's
// machine keeps it, and its type.
type Image struct{ Placeholder, Path, Mime string }

// SendMessageWith queues a message with images as the session's next turn.
func SendMessageWith(ctx context.Context, c Client, id, text string, images []Image) (*jsonv.Object, error) {
	body := jsonv.NewObject("text", text)
	if len(images) > 0 {
		list := make([]any, len(images))
		for i, im := range images {
			list[i] = jsonv.NewObject("placeholder", im.Placeholder, "path", im.Path, "mime", im.Mime)
		}
		body.Set("images", list)
	}
	return obj(c.Call(ctx, http.MethodPost, sid(id)+"/messages", body, 0))
}

// MaxImageBytes is the largest image pw code takes with a message.
const MaxImageBytes = 5 << 20

// SaveImage is POST /v1/sessions/:id/images: the image is kept on the
// session's machine for the next message, numbered seq, and is named by
// the path it answers with.
func SaveImage(ctx context.Context, c Client, id string, seq int, mime string, data []byte) (string, error) {
	v, err := obj(c.Call(ctx, http.MethodPost, sid(id)+"/images", jsonv.NewObject("seq", seq, "mime", mime, "data", base64.StdEncoding.EncodeToString(data)), 0))
	if err != nil {
		return "", err
	}
	p := jsonv.String(jsonv.Path(v, "path"))
	if p == "" {
		return "", errors.New("piko did not say where it kept the image")
	}
	return p, nil
}

// AnswerApproval answers an approval request: {allowed, denyMessage?}.
func AnswerApproval(ctx context.Context, c Client, id, approvalID string, answer *jsonv.Object) (any, error) {
	return c.Call(ctx, http.MethodPost, sid(id)+"/approvals/"+platform.EncodeURIComponent(approvalID), answer, 0)
}

// SteerSession gives a running turn direction without ending it.
func SteerSession(ctx context.Context, c Client, id, text string) (*jsonv.Object, error) {
	return obj(c.Call(ctx, http.MethodPost, sid(id)+"/direction", jsonv.NewObject("text", text), 0))
}

// SessionState is GET /v1/sessions/:id/state.
func SessionState(ctx context.Context, c Client, id string) (*jsonv.Object, error) {
	return obj(c.Call(ctx, http.MethodGet, sid(id)+"/state", nil, 0))
}

// InterruptSession stops the session's turn.
func InterruptSession(ctx context.Context, c Client, id string) (any, error) {
	return c.Call(ctx, http.MethodPost, sid(id)+"/interrupt", jsonv.NewObject(), 0)
}

var notLive = regexp.MustCompile(`(?i)not live`)

// SetGoal is setGoal: a condition sets the goal, "" reads it, and pause,
// resume and clear do what they say; a session not live in the daemon is
// attached and the request sent again.
func SetGoal(ctx context.Context, c Client, id, args string) (any, error) {
	goal := func() (any, error) {
		return c.Call(ctx, http.MethodPost, sid(id)+"/goal", jsonv.NewObject("args", args, "client", "studio"), 0)
	}
	v, err := goal()
	if err == nil {
		return v, nil
	}
	var de *DaemonError
	if !errors.As(err, &de) || !notLive.MatchString(de.Message) {
		return nil, err
	}
	if _, err := AttachSession(ctx, c, id); err != nil {
		return nil, err
	}
	return goal()
}

// WaitForMCP is waitForMcp: polls the session's MCP servers until none is
// pending or timeout (default 20 s) passes; a daemon without the route
// gives none.
func WaitForMCP(ctx context.Context, c Client, id string, timeout time.Duration) []*jsonv.Object {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	until := time.Now().Add(timeout)
	for {
		r, err := SessionMCP(ctx, c, id)
		if err != nil {
			return nil
		}
		var list []any
		if a, ok := r.([]any); ok {
			list = a
		} else {
			list = jsonv.Arr(jsonv.Path(r, "servers"))
		}
		servers := make([]*jsonv.Object, 0, len(list))
		pending := false
		for _, x := range list {
			o := jsonv.Obj(x)
			if o == nil {
				o = jsonv.NewObject()
			}
			servers = append(servers, o)
			g := func(k string) bool { v, _ := o.Get(k); return jsonv.Truthy(v) }
			if g("connecting") || (!g("connected") && !g("err") && !g("disabled")) {
				pending = true
			}
		}
		if !pending || time.Now().After(until) {
			return servers
		}
		select {
		case <-ctx.Done():
			return servers
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func obj(v any, err error) (*jsonv.Object, error) {
	if err != nil {
		return nil, err
	}
	return jsonv.Obj(v), nil
}

// SetSessionModel is PATCH /v1/sessions/:id/settings {model}: the
// session's later turns run on that model.
func SetSessionModel(ctx context.Context, c Client, id, model string) (any, error) {
	return c.Call(ctx, http.MethodPatch, sid(id)+"/settings", jsonv.NewObject("model", model), 0)
}

// Reauthenticate has session id read its machine's credential store again
// (POST /v1/sessions/:id/reauthenticate with no credential): a session the
// daemon made before the machine was signed in keeps no platform address
// until then. Nothing is sent with it.
func Reauthenticate(ctx context.Context, c Client, id string) error {
	_, err := c.Call(ctx, http.MethodPost, sid(id)+"/reauthenticate", jsonv.NewObject(), 0)
	return err
}

// logRefused logs, once until it changes, why the Studio does not start a
// daemon on this computer.
func (s *Service) logRefused(err error) {
	if s.ownLog == nil {
		return
	}
	s.refusedMu.Lock()
	said := s.refusedSaid == err.Error()
	s.refusedSaid = err.Error()
	s.refusedMu.Unlock()
	if !said {
		s.ownLog.Warn("piko: no daemon started on this computer", "why", err.Error())
	}
}
