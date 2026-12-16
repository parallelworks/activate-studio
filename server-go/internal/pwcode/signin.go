package pwcode

import (
	"bytes"
	"context"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// pw code on a machine makes its model calls with that machine's own pw
// CLI sign-in, never with the viewer's key, which authenticates only the
// `pw ssh` hop that reaches it. ACTIVATE signs the CLI in on user
// workspaces and existing clusters, but not on cloud clusters, where pw
// code then has no platform address at all and every model call fails
// with `unsupported protocol scheme ""`. The daemon's API has no route
// that says whether it is signed in (its status has no such field, and
// /v1/inference/models lists only self-hosted inference servers), so the
// Studio asks the machine's pw CLI with `pw auth whoami` over `pw ssh`,
// keeps the answer a while per viewer and machine, and asks again when
// the person presses Check again.

// Sign-in states of pw code on a machine.
const (
	SignedIn  = "signed_in"
	SignedOut = "signed_out"
	// SignInExpired is a sign-in the platform no longer takes: an expired
	// or revoked API key or token.
	SignInExpired = "expired"
	// SignInUnknown is a machine that did not say: pw ssh failed, or pw
	// there could not reach the platform. SignIn.Unreached tells the two
	// apart.
	SignInUnknown = "unknown"
	// SignInChecking is a machine being asked now.
	SignInChecking = "checking"
)

// SignIn is how pw code on one machine stands with ACTIVATE.
type SignIn struct {
	State string `json:"state"`
	// Machine is the machine's name as the Studio shows it, and MachineID
	// the id Check again names it by ("studio" for the Studio's own),
	// where the chat knows it.
	Machine   string `json:"machine"`
	MachineID string `json:"machineId,omitempty"`
	// User is who pw there is signed in as.
	User string `json:"user,omitempty"`
	// Host is this deployment's platform host, which pw auth takes.
	Host string `json:"host,omitempty"`
	// Label is a few words for a list; Message what to tell the person,
	// with the steps, "" when nothing is wrong.
	Label   string `json:"label"`
	Message string `json:"message,omitempty"`
	// Detail is what pw there said, for a details toggle.
	Detail string `json:"detail,omitempty"`
	// Unreached: the machine did not answer at all, so what pw code there
	// has is not known; Detail is what pw ssh said.
	Unreached bool      `json:"unreached,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

// Blocks says whether a chat should not be sent there.
func (s SignIn) Blocks() bool { return s.State == SignedOut || s.State == SignInExpired }

// ---- the words, in one place ----

// signInLabel is what a list says of a machine in state.
func signInLabel(state, user string) string {
	switch state {
	case SignedIn:
		if user != "" {
			return "pw code signed in as " + user
		}
		return "pw code signed in"
	case SignedOut:
		return "pw code not signed in to ACTIVATE"
	case SignInExpired:
		return "pw code sign-in expired"
	case SignInChecking:
		return "checking pw code's sign-in"
	}
	return "pw code sign-in not checked"
}

// The words, in one place. SignInMessage is what the Studio tells the
// person when pw code on machine is not signed in to ACTIVATE (expired:
// its sign-in expired or was revoked), where the page offers to sign it in
// (DeviceOfferLabel): that first, then the steps by hand. host is this
// deployment's platform host, "" when not known.
func SignInMessage(machine, host string, expired bool) string {
	return signInWords(machine, host, expired, true, "Press Check again.")
}

// SignInMessageThen is the message for a place with no offer and no Check
// again (a terminal, Set up for me), with then as its last step.
func SignInMessageThen(machine, host string, expired bool, then string) string {
	return signInWords(machine, host, expired, false, then)
}

// DeviceOfferLabel is the button that signs pw code in on machine.
func DeviceOfferLabel(machine string) string { return "Sign pw code in on " + machine }

func signInWords(machine, host string, expired, offer bool, then string) string {
	if machine == "" {
		machine = "this machine"
	}
	auth := "pw auth"
	if host != "" {
		auth += " " + host
	}
	what := "pw code on " + machine + " is not signed in to ACTIVATE, so it cannot reach a model."
	if expired {
		what = "pw code on " + machine + " has an ACTIVATE sign-in that expired or was revoked, so it cannot reach a model."
	}
	how := "To sign it in:"
	if offer {
		how = "Press " + DeviceOfferLabel(machine) + " and approve the code it shows in your browser, as yourself. The sign-in is saved in your home folder on " + machine + ".\n\nOr sign it in by hand:"
	}
	return what + "\n\n" + how + "\n\n" +
		"1. Open a terminal on " + machine + ".\n" +
		"2. Run `" + auth + "` and enter the code it shows in a browser. Or save an API key instead: run `pw auth --with-api-key` and paste the key.\n" +
		"3. " + then + "\n\n" +
		"pw code there uses that sign-in from then on. If a session already open there still cannot reach a model, run `pw code daemon stop` there while no reply is running, then send again: pw code starts again with the sign-in."
}

// ---- reading it ----

// whoamiMark ends the machine's answer with pw's exit status, so an
// answer from the machine is told from a pw ssh that did not get there
// (whose own errors, such as an expired viewer key, say much the same).
const whoamiMark = "@@studio-whoami "

// whoamiCommand runs on the machine.
const whoamiCommand = "pw auth whoami 2>&1; echo " + whoamiMark + "$?"

// How long an answer is kept: a sign-in is checked again now and then, a
// missing one sooner, and one that did not say soonest.
const (
	signedInKeep  = 10 * time.Minute
	signedOutKeep = time.Minute
	unknownKeep   = 30 * time.Second
	// whoamiLimit bounds one check.
	whoamiLimit = 30 * time.Second
)

type signIns struct {
	mu     sync.Mutex
	m      map[string]SignIn
	flight map[string]*signInFlight
	// spawn makes the command that asks the machine (a test seam).
	spawn func(resource, key string) *exec.Cmd
}

// signInFlight is one question to a machine, and its answer once done.
type signInFlight struct {
	done chan struct{}
	v    SignIn
}

func (s *Service) signIns() *signIns {
	s.signInOnce.Do(func() {
		s.signIn = &signIns{m: map[string]SignIn{}, flight: map[string]*signInFlight{}}
		s.signIn.spawn = s.bridges.proxy(whoamiCommand)
	})
	return s.signIn
}

// SetSignInSpawn replaces what runs in place of `pw ssh … pw auth whoami`
// (tests).
func (s *Service) SetSignInSpawn(fn func(resource, key string) *exec.Cmd) {
	si := s.signIns()
	si.mu.Lock()
	si.spawn = fn
	si.m = map[string]SignIn{}
	si.mu.Unlock()
}

// PlatformHost is this deployment's platform host, which pw auth takes.
func (s *Service) PlatformHost() string { return s.platformHost() }

func signInKey(resource, key string) string { return remote.KeyID(key) + "|" + resource }

func keep(state string) time.Duration {
	switch state {
	case SignedIn:
		return signedInKeep
	case SignedOut, SignInExpired:
		return signedOutKeep
	}
	return unknownKeep
}

// CachedSignIn is the last answer for the viewer (key) and resource
// while it holds, and whether there was one.
func (s *Service) CachedSignIn(resource, key string) (SignIn, bool) {
	si := s.signIns()
	si.mu.Lock()
	defer si.mu.Unlock()
	v, ok := si.m[signInKey(resource, key)]
	if !ok || time.Since(v.CheckedAt) >= keep(v.State) {
		return SignIn{}, false
	}
	return v, true
}

// NoteSignIn keeps what a failed turn showed of the machine: pw code
// there could not reach ACTIVATE for want of a sign-in.
func (s *Service) NoteSignIn(resource, key, machine string, expired bool) SignIn {
	state := SignedOut
	if expired {
		state = SignInExpired
	}
	v := s.signInOf(state, machine, "", "")
	if resource == "" || key == "" {
		return v
	}
	si := s.signIns()
	si.mu.Lock()
	si.m[signInKey(resource, key)] = v
	si.mu.Unlock()
	return v
}

// ForgetSignIn drops the answer kept for the viewer and resource.
func (s *Service) ForgetSignIn(resource, key string) {
	si := s.signIns()
	si.mu.Lock()
	delete(si.m, signInKey(resource, key))
	si.mu.Unlock()
}

func (s *Service) signInOf(state, machine, user, detail string) SignIn {
	v := SignIn{State: state, Machine: machine, User: user, Host: s.platformHost(), Label: signInLabel(state, user), Detail: detail, CheckedAt: time.Now()}
	if v.Blocks() {
		v.Message = SignInMessage(machine, v.Host, state == SignInExpired)
	}
	return v
}

// CheckSignIn is how pw code on resource (pw://owner/name) stands with
// ACTIVATE, asked as the viewer (key authenticates the pw ssh hop only):
// the answer kept for them, else the machine's pw CLI's, which is then
// kept. fresh asks the machine whatever is kept. machine is its name as
// shown. The machine is asked on whatever becomes of ctx, so its answer is
// kept for the next look and no login is cut off half way; a caller whose
// ctx ends first hears SignInChecking.
func (s *Service) CheckSignIn(ctx context.Context, resource, key, machine string, fresh bool) SignIn {
	if !fresh {
		if v, ok := s.CachedSignIn(resource, key); ok {
			return v.named(machine)
		}
	}
	si := s.signIns()
	id := signInKey(resource, key)
	for {
		si.mu.Lock()
		f, busy := si.flight[id]
		if !busy {
			f = &signInFlight{done: make(chan struct{})}
			si.flight[id] = f
			spawn := si.spawn
			go func() {
				v := s.askWhoami(context.Background(), func() *exec.Cmd { return spawn(resource, key) }, resource, machine)
				si.mu.Lock()
				delete(si.flight, id)
				si.m[id], f.v = v, v
				si.mu.Unlock()
				close(f.done)
			}()
		}
		si.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return s.signInOf(SignInChecking, machine, "", "")
		}
		// One asked before this fresh look may be older than the sign-in
		// it looks for.
		if fresh && busy {
			continue
		}
		return f.v.named(machine)
	}
}

// named is s as said of machine.
func (s SignIn) named(machine string) SignIn {
	s.Machine = machine
	if s.Blocks() {
		s.Message = SignInMessage(machine, s.Host, s.State == SignInExpired)
	}
	return s
}

// unreachedSignIn is how pw code on machine stands where pw ssh did not
// get there, which said so.
func (s *Service) unreachedSignIn(machine, said string) SignIn {
	v := s.signInOf(SignInUnknown, machine, "", pwssh.Plain(said))
	v.Unreached = true
	v.Label = "cannot be reached now"
	v.Message = "The Studio cannot reach " + machine + " now, so it cannot say whether pw code there is signed in to ACTIVATE. Try again in a minute."
	return v
}

// askWhoami runs what spawn makes, the pw ssh that asks the machine at
// resource, and reads its answer.
func (s *Service) askWhoami(ctx context.Context, spawn func() *exec.Cmd, resource, machine string) (v SignIn) {
	ctx, cancel := context.WithTimeout(ctx, whoamiLimit)
	defer cancel()
	err := pwssh.Do(ctx, func() error {
		var said string
		if v, said = s.whoamiOnce(ctx, spawn(), machine); v.State == SignInUnknown {
			if d := pwssh.Dropped(resource, said); d != nil {
				return d
			}
		}
		return nil
	})
	if d := pwssh.Of(err); d != nil {
		return s.unreachedSignIn(machine, d.Said)
	}
	return v
}

// whoamiOnce is one try of askWhoami's, and what pw ssh said itself.
func (s *Service) whoamiOnce(ctx context.Context, cmd *exec.Cmd, machine string) (SignIn, string) {
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		return s.unreachedSignIn(machine, err.Error()), ""
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return s.unreachedSignIn(machine, "pw ssh did not answer in time"), ""
	}
	state, user, detail := ReadWhoami(out.String(), errb.String())
	if !strings.Contains(out.String(), whoamiMark) {
		return s.unreachedSignIn(machine, detail), errb.String()
	}
	return s.signInOf(state, machine, user, detail), errb.String()
}

// ReadWhoami reads what `pw auth whoami 2>&1; echo @@studio-whoami $?`
// wrote over pw ssh (out) and what pw ssh wrote itself (errOut): the
// state, who it is signed in as, and what pw said.
func ReadWhoami(out, errOut string) (state, user, detail string) {
	i := strings.LastIndex(out, whoamiMark)
	if i < 0 {
		// The machine did not answer: pw ssh did not get there.
		return SignInUnknown, "", lastLine(errOut + "\n" + out)
	}
	said := out[:i]
	code, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(out[i+len(whoamiMark):], "\n", 2)[0]))
	if err != nil {
		return SignInUnknown, "", lastLine(said)
	}
	detail = lastLine(said)
	if code == 0 && detail != "" {
		return SignedIn, detail, ""
	}
	low := strings.ToLower(said)
	switch {
	case strings.Contains(low, "no context configured"), strings.Contains(low, "must first authenticate"),
		strings.Contains(low, "no contexts available"), strings.Contains(low, "no credentials"):
		return SignedOut, "", detail
	case strings.Contains(low, "expired"), strings.Contains(low, "401"), strings.Contains(low, "unauthorized"),
		strings.Contains(low, "invalid token"), strings.Contains(low, "invalid api key"), strings.Contains(low, "revoked"):
		return SignInExpired, "", detail
	}
	return SignInUnknown, "", detail
}

func lastLine(s string) string {
	last := ""
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			last = l
		}
	}
	if r := []rune(last); len(r) > 300 {
		last = string(r[:299]) + "…"
	}
	return last
}

// SignInFailure says whether a daemon's error or notice says pw code
// there cannot reach ACTIVATE for want of a sign-in, and whether the
// sign-in it has expired: no platform address at all (`unsupported
// protocol scheme ""`, a daemon that started with no sign-in), the
// platform refusing its credential (401 or 403), or no models listed.
func SignInFailure(text string) (failed, expired bool) {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, `unsupported protocol scheme ""`):
		return true, false
	case strings.Contains(low, "authentication expired or invalid"), strings.Contains(low, "authentication failed: your sign-in"),
		strings.Contains(low, "401 unauthorized"), strings.Contains(low, "api error 403"), strings.Contains(low, "403 forbidden"):
		return true, true
	case strings.Contains(low, "no models available"), strings.Contains(low, "no models are available"), strings.Contains(low, "no models found"):
		return true, false
	}
	return false, false
}

// Canceled says whether a daemon's error is its turn being cancelled: a
// Stop pressed in the session's view, or the session closed, which pw
// code reports as "stream error: context canceled".
func Canceled(text string) bool {
	return strings.Contains(strings.ToLower(text), "context canceled")
}

// KeptSignIn is an answer kept for a viewer, with the cluster it is of.
type KeptSignIn struct {
	Cluster string
	SignIn
}

// SignInsFor is the answers kept for the viewer (key) that still hold.
func (s *Service) SignInsFor(key string) []KeptSignIn {
	prefix := remote.KeyID(key) + "|"
	si := s.signIns()
	si.mu.Lock()
	defer si.mu.Unlock()
	var out []KeptSignIn
	for id, v := range si.m {
		if cluster, ok := strings.CutPrefix(id, prefix); ok && time.Since(v.CheckedAt) < keep(v.State) {
			out = append(out, KeptSignIn{cluster, v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Machine < out[j].Machine })
	return out
}
