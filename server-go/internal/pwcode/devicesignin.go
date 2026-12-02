package pwcode

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// Signing pw on a machine in from the Studio: `pw auth --device <host>` run
// on the machine over pw ssh as the viewer, with their own key, so the
// sign-in lands in their own home there (~/.config/pw/credentials, mode
// 0600). With no terminal, pw prints the address and code on stderr and
// waits; the viewer approves the code in their browser as themselves.
// Nothing of the Studio's own credentials, and nothing of the viewer's,
// goes to the machine: the viewer's key only opens the pw ssh, as it does
// for every bridge. Once pw there says it is signed in, the Studio asks
// `pw auth whoami`, and the sign-in counts only if it is the viewer's.

// Device sign-in states.
const (
	DeviceStarting = "starting"
	DeviceWaiting  = "waiting"
	DeviceDone     = "done"
	DeviceExpired  = "expired"
	DeviceCanceled = "canceled"
	DeviceFailed   = "failed"
)

// DeviceSignIn is how one sign-in stands, as the page shows it.
type DeviceSignIn struct {
	State   string `json:"state"`
	Machine string `json:"machine"`
	// URL and Code are what pw there printed for the viewer to approve.
	URL       string    `json:"url,omitempty"`
	Code      string    `json:"code,omitempty"`
	User      string    `json:"user,omitempty"`
	Message   string    `json:"message,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Live is whether it is still running.
func (d DeviceSignIn) Live() bool { return d.State == DeviceStarting || d.State == DeviceWaiting }

// DeviceExpiry is how long a code waits for approval before the Studio
// ends the sign-in (pw's own code lasts about as long).
var DeviceExpiry = 15 * time.Minute

type deviceRun struct {
	st   DeviceSignIn
	cmd  *exec.Cmd
	pid  int
	stop context.CancelFunc
}

type devices struct {
	mu   sync.Mutex
	runs map[string]*deviceRun
	// spawn makes the pw ssh that runs the sign-in (a test seam).
	spawn func(resource, key, host string) *exec.Cmd
}

func (s *Service) devices() *devices {
	s.deviceOnce.Do(func() {
		s.device = &devices{runs: map[string]*deviceRun{}}
		s.device.spawn = func(resource, key, host string) *exec.Cmd {
			return s.bridges.proxy("pw auth --device "+host)(resource, key)
		}
	})
	return s.device
}

// SetDeviceSpawn replaces what runs in place of `pw ssh … pw auth --device`
// (tests). host is the platform host it is given.
func (s *Service) SetDeviceSpawn(fn func(resource, key, host string) *exec.Cmd) {
	d := s.devices()
	d.mu.Lock()
	d.spawn = fn
	d.mu.Unlock()
}

// DeviceState is the viewer's (key's) sign-in on resource, if one ran.
func (s *Service) DeviceState(resource, key string) (DeviceSignIn, bool) {
	d := s.devices()
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.runs[signInKey(resource, key)]
	if !ok {
		return DeviceSignIn{}, false
	}
	return r.st, true
}

// StartDeviceSignIn signs pw in on resource for the viewer whose key it is
// (username, as ACTIVATE knows them), named machine. One runs at a time
// for a viewer and machine: a second start while one waits answers that
// one. It answers once pw there printed its code, or failed, or after
// wait. signedIn runs once the sign-in is confirmed as the viewer's.
func (s *Service) StartDeviceSignIn(resource, key, username, machine string, wait time.Duration, signedIn func()) (DeviceSignIn, error) {
	host := s.platformHost()
	if host == "" {
		return DeviceSignIn{}, errors.New("This Studio does not know its ACTIVATE host, so it cannot sign pw in there.")
	}
	d := s.devices()
	k := signInKey(resource, key)
	d.mu.Lock()
	if r, ok := d.runs[k]; ok && r.st.Live() {
		st := r.st
		d.mu.Unlock()
		return st, nil
	}
	now := time.Now()
	run := &deviceRun{st: DeviceSignIn{State: DeviceStarting, Machine: machine, StartedAt: now, ExpiresAt: now.Add(DeviceExpiry)}}
	d.runs[k] = run
	cmd := d.spawn(resource, key, host)
	d.mu.Unlock()

	// Its own process group, so Cancel ends pw ssh and what it started by
	// the one PID recorded here.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	shown := make(chan struct{})
	var once sync.Once
	show := func() { once.Do(func() { close(shown) }) }
	out := &promptBuf{on: func(text string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if run.st.State != DeviceStarting {
			return
		}
		if u, c := platform.ParseDevicePrompt(text); u != "" && c != "" {
			run.st.State, run.st.URL, run.st.Code = DeviceWaiting, u, c
			show()
		}
	}}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		d.mu.Lock()
		run.st.State, run.st.Message = DeviceFailed, "The Studio could not start pw ssh: "+err.Error()
		st := run.st
		d.mu.Unlock()
		return st, nil
	}
	ctx, stop := context.WithDeadline(context.Background(), run.st.ExpiresAt)
	d.mu.Lock()
	run.cmd, run.pid, run.stop = cmd, cmd.Process.Pid, stop
	d.mu.Unlock()
	go func() {
		<-ctx.Done()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			d.mu.Lock()
			if run.st.Live() {
				run.st.State, run.st.Message = DeviceExpired, "The code expired before it was approved. Start the sign-in again for a new one."
				endGroup(run.pid)
			}
			d.mu.Unlock()
		}
	}()
	go func() {
		err := cmd.Wait()
		defer stop()
		defer show()
		d.mu.Lock()
		ended := !run.st.Live()
		d.mu.Unlock()
		if ended {
			return
		}
		if err != nil {
			msg := lastLine(platform.StripANSI(out.String()))
			low := strings.ToLower(msg)
			state := DeviceFailed
			switch {
			case strings.Contains(low, "expired"):
				state, msg = DeviceExpired, "The code expired before it was approved. Start the sign-in again for a new one."
			case strings.Contains(low, "denied"), strings.Contains(low, "rejected"):
				msg = "The sign-in was refused in the browser."
			case msg == "" || strings.HasPrefix(low, "waiting"):
				msg = "The sign-in on " + machine + " ended before it was approved."
			}
			d.mu.Lock()
			run.st.State, run.st.Message = state, msg
			d.mu.Unlock()
			return
		}
		// pw there says it is signed in: confirm it is the viewer.
		ctx, cancel := context.WithTimeout(context.Background(), 2*whoamiLimit)
		si := s.CheckSignIn(ctx, resource, key, machine, true)
		cancel()
		d.mu.Lock()
		switch {
		case si.State == SignedIn && strings.EqualFold(si.User, username):
			run.st.State, run.st.User, run.st.Message = DeviceDone, si.User, "pw code on "+machine+" is signed in to ACTIVATE as "+si.User+"."
		case si.State == SignedIn:
			run.st.State, run.st.User = DeviceFailed, si.User
			run.st.Message = "pw on " + machine + " is now signed in as " + si.User + ", not as you (" + username + "): the code was approved by another account. In a terminal there, run pw auth " + host + " as yourself."
		default:
			run.st.State, run.st.Message = DeviceFailed, "pw on "+machine+" finished the sign-in, but pw auth whoami there does not say it is signed in: "+firstLineOf(si.Detail)
		}
		done := run.st.State == DeviceDone
		d.mu.Unlock()
		if done && signedIn != nil {
			signedIn()
		}
	}()
	select {
	case <-shown:
	case <-time.After(wait):
	}
	d.mu.Lock()
	st := run.st
	d.mu.Unlock()
	return st, nil
}

// CancelDeviceSignIn ends the viewer's sign-in on resource: the pw ssh
// that runs it is ended by its recorded PID (its process group).
func (s *Service) CancelDeviceSignIn(resource, key string) (DeviceSignIn, bool) {
	d := s.devices()
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.runs[signInKey(resource, key)]
	if !ok {
		return DeviceSignIn{}, false
	}
	if r.st.Live() {
		r.st.State, r.st.Message = DeviceCanceled, "Sign-in canceled. Nothing was saved on "+r.st.Machine+"."
		endGroup(r.pid)
		if r.stop != nil {
			r.stop()
		}
	}
	return r.st, true
}

// endGroup sends SIGTERM to the process group led by pid.
func endGroup(pid int) {
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
}

// promptBuf keeps what pw ssh printed, and tells on of it as it grows.
type promptBuf struct {
	mu sync.Mutex
	b  strings.Builder
	on func(string)
}

func (p *promptBuf) Write(b []byte) (int, error) {
	p.mu.Lock()
	p.b.Write(b)
	text := p.b.String()
	p.mu.Unlock()
	if p.on != nil {
		p.on(text)
	}
	return len(b), nil
}

func (p *promptBuf) String() string { p.mu.Lock(); defer p.mu.Unlock(); return p.b.String() }

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "it said nothing"
	}
	return s
}

// ReauthenticateLive has each live session of the viewer's daemon on
// resource read its credential store again (POST /v1/sessions/{id}/
// reauthenticate with no credential), so a session that started before
// the sign-in uses it. The daemon is reached over the viewer's bridge and
// not started where none runs. It answers how many sessions took it, and
// why each other one did not.
func (s *Service) ReauthenticateLive(ctx context.Context, resource, key string) (int, []string, error) {
	c := s.RemoteIfRunning(resource, key)
	v, err := ListSessions(ctx, c)
	if err != nil {
		return 0, nil, err
	}
	n := 0
	var failed []string
	for _, id := range liveSessionIDs(v) {
		if err := Reauthenticate(ctx, c, id); err == nil {
			n++
		} else {
			failed = append(failed, id+": "+err.Error())
		}
	}
	return n, failed, nil
}

// liveSessionIDs is the ids of the sessions in a GET /v1/sessions answer
// that are not ended.
func liveSessionIDs(v any) []string {
	list := jsonv.Arr(v)
	if list == nil {
		list = jsonv.Arr(jsonv.Path(v, "sessions"))
	}
	var ids []string
	for _, x := range list {
		id, status := jsonv.Str(jsonv.Path(x, "id")), jsonv.Str(jsonv.Path(x, "status"))
		if id == "" || status == "closed" || status == "ended" || status == "archived" {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}
