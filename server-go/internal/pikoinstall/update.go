package pikoinstall

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Updating pw is `pw upgrade`'s, by the Studio's button: it takes this
// Studio's platform's release, checks it against the platform's signed
// manifest and replaces the binary in one move. The Studio looks for a
// newer release only while Settings' piko page or the chat's menu is open,
// at most every six hours, and never updates by itself, nor while a turn
// runs in the daemon it uses (a terminal's session of that daemon too).

// LookEvery is how often the platform is asked for its release.
var LookEvery = 6 * time.Hour

// lookAgainAfterFail is how soon a look that got no answer is tried again.
var lookAgainAfterFail = 30 * time.Minute

// UpdateLimit bounds `pw upgrade`.
var UpdateLimit = 10 * time.Minute

// waitEvery is how often "Update when it ends" asks what runs.
var waitEvery = 5 * time.Second

// waitLimit is how long "Update when it ends" waits at most.
var waitLimit = 12 * time.Hour

// Update is another pw on this Studio's platform than the one here: a
// newer one, or an older one (Older) where the platform went back. An
// older one is said, and never offered: it would take piko back to one with
// fewer features, which may not open the sessions a newer piko wrote.
type Update struct {
	Version string `json:"version"`
	Older   bool   `json:"older,omitempty"`
	// Why says, where it is so, that this pw is not the Studio's to update;
	// Command is then what to run, as whoever can.
	Why     string `json:"why,omitempty"`
	Command string `json:"command,omitempty"`
	// Chosen: the pw updated is one chosen in Settings, so the page's
	// confirm names the file it replaces.
	Chosen bool `json:"chosen,omitempty"`
}

// Update phases.
const (
	UpdateIdle     = "idle"
	UpdateWaiting  = "waiting"
	UpdateUpdating = "updating"
	// UpdateMoving: pw is updated, and piko's daemon moves to it, once the
	// turn it runs ends (Running).
	UpdateMoving = "moving"
	UpdateDone   = "done"
	UpdateFailed = "failed"
)

// UpdateProgress is GET /api/piko/update.
type UpdateProgress struct {
	Phase string `json:"phase"`
	// Running is how many turns an update waits for.
	Running int `json:"running,omitempty"`
	// Version is the release asked for; once done, the version pw says,
	// and PikoVersion the piko it carries.
	Version     string `json:"version,omitempty"`
	PikoVersion string `json:"pikoVersion,omitempty"`
	Error       string `json:"error,omitempty"`
}

// TurnsRunning is an update or a removal refused while turns run.
type TurnsRunning struct{ N int }

func (e *TurnsRunning) Error() string {
	if e.N == 1 {
		return "piko is running a turn."
	}
	return fmt.Sprintf("piko is running %d turns.", e.N)
}

type looked struct {
	at      time.Time
	host    string
	version string
}

// latest is the platform's release, asked at most every LookEvery unless
// fresh; "" where it did not answer, which is no notice and no error.
func (m *Module) latest(ctx context.Context, fresh bool) string {
	host := m.Host()
	m.updMu.Lock()
	l := m.looked
	m.updMu.Unlock()
	if !fresh && l.host == host && !l.at.IsZero() {
		if age := time.Since(l.at); age < LookEvery && (l.version != "" || age < lookAgainAfterFail) {
			return l.version
		}
	}
	v := ""
	if src, err := m.source(); err == nil {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		if man, err := src.Manifest(c); err == nil {
			v = man.ReleaseVersion
		}
		cancel()
	}
	m.updMu.Lock()
	m.looked = looked{at: time.Now(), host: host, version: v}
	m.updMu.Unlock()
	return v
}

// withUpdate adds the platform's release to o where it is another than the
// one here.
func (m *Module) withUpdate(ctx context.Context, o *Offer, fresh bool) {
	// Not on Windows yet, where pw upgrade has not run from the Studio.
	if o.ActivateOnly || o.Installed == nil || o.Installed.Kind != "pw" || o.Installed.Version == "" {
		return
	}
	// A development build is never replaced by surprise: no release is
	// offered over it, older or newer (devBuild).
	if m.devAt(o.Installed.Path) {
		return
	}
	v := m.latest(ctx, fresh)
	have := o.Installed.Version
	if v == "" || (!OlderThan(have, v) && !OlderThan(v, have)) {
		return
	}
	u := &Update{Version: v, Older: OlderThan(v, have), Chosen: m.chosenHere(o.Installed.Path)}
	if !u.Older {
		u.Why, u.Command = m.notOurs(o.Installed.Path)
	}
	o.Update = u
}

// devAt is whether the pw at path is a development build.
func (m *Module) devAt(path string) bool { return m.checked(path).Dev }

// chosenHere is whether path is the location chosen in Settings.
func (m *Module) chosenHere(path string) bool {
	pl := m.places()
	return pl != nil && pl.ChosenCLI() != "" && filepath.Clean(pl.ChosenCLI()) == filepath.Clean(path)
}

// notOurs says why pw at path is not this account's to update, and what to
// run instead; "" where it is.
func (m *Module) notOurs(path string) (string, string) {
	cmd := "pw upgrade --platform-host " + m.Host()
	if m.Getenv("PW_AGENT_UPGRADE_DISABLE") != "" {
		return "Updates of pw are turned off on this computer (PW_AGENT_UPGRADE_DISABLE). Ask whoever manages it.", ""
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "pw could not be read at " + path + ".", cmd
	}
	// The new pw goes in beside it and takes its place in one move.
	if !canWrite(filepath.Dir(real)) || !canWrite(real) {
		return "This account cannot change " + real + ". Run this as whoever can, or ask whoever manages this computer.", cmd
	}
	return "", ""
}

// upgrade runs `pw upgrade` for pw with this Studio's platform named.
func (m *Module) upgrade(ctx context.Context, pw, host string) (string, error) {
	if m.Upgrade != nil {
		return m.Upgrade(ctx, pw, host)
	}
	// A home of its own, empty and removed after, and only the environment
	// below: pw reads the platform's version with no sign-in, so it is
	// given none, neither the person's stored one nor one in the
	// environment.
	home, err := os.MkdirTemp("", "studio-pw-upgrade-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(home)
	out, err := boundedEnv(UpdateLimit, home, upgradeEnv(m.Getenv, home), pw, "upgrade", "--platform-host", host)
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		// What pw says when it fails, it says on stderr.
		out = append(out, ee.Stderr...)
	}
	return string(out), err
}

// upgradeKeeps is what of the Studio's environment `pw upgrade` is given:
// where to find programs, the language, where temporary files go, how the
// platform is reached (a proxy, the certificates trusted), and whether
// updates are turned off.
var upgradeKeeps = []string{
	"PATH", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR",
	"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR",
	"PW_AGENT_UPGRADE_DISABLE",
}

// upgradeEnv is `pw upgrade`'s environment: upgradeKeeps from getenv, with
// home as its home.
func upgradeEnv(getenv func(string) string, home string) []string {
	env := []string{"HOME=" + home}
	for _, k := range upgradeKeeps {
		if v := getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// StartUpdate begins `pw upgrade` in the background: the person pressed
// Update. While turns run it is refused, or with whenIdle it waits for
// them to end ("Update when it ends").
func (m *Module) StartUpdate(r *http.Request, whenIdle bool) error {
	o := m.State(r)
	if o.ActivateOnly {
		return errors.New("Updating pw from the Studio is not on Windows yet.")
	}
	if o.Installed == nil || o.Installed.Kind != "pw" {
		return errors.New("There is no pw here to update.")
	}
	pw := o.Installed.Path
	if m.devAt(pw) {
		return errors.New("The pw at " + pw + " is a development build; the Studio does not replace it with a release.")
	}
	if why, cmd := m.notOurs(pw); why != "" {
		if cmd != "" {
			why += " " + cmd
		}
		return errors.New(why)
	}
	if err := m.otherRuns(); err != nil {
		return err
	}
	n, err := m.turnsRunning(r.Context())
	if err != nil {
		return err
	}
	if n > 0 && !whenIdle {
		return &TurnsRunning{N: n}
	}
	// mu, then updMu, as a removal takes them: what runs is looked at
	// again as this update is set.
	m.mu.Lock()
	if err := m.otherRunsLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	m.updMu.Lock()
	if v := m.looked.version; v != "" && OlderThan(v, o.Installed.Version) {
		m.updMu.Unlock()
		m.mu.Unlock()
		return ErrNewerHere
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*waitLimit+UpdateLimit)
	m.updCancel = cancel
	want := ""
	if o.Update != nil {
		want = o.Update.Version
	} else {
		want = m.looked.version
	}
	m.upd = UpdateProgress{Phase: UpdateUpdating, Version: want}
	if n > 0 {
		m.upd = UpdateProgress{Phase: UpdateWaiting, Running: n, Version: want}
	}
	m.updMu.Unlock()
	m.mu.Unlock()
	host := m.Host()
	go func() {
		defer cancel()
		err := m.runUpdate(ctx, pw, host)
		m.updMu.Lock()
		defer m.updMu.Unlock()
		m.updCancel = nil
		if errors.Is(err, errCalledOff) {
			// The person's own press: back to where it was, nothing more.
			m.upd = UpdateProgress{Phase: UpdateIdle}
			m.log("piko: the update was called off", "pw", pw)
			return
		}
		if err != nil {
			m.upd = UpdateProgress{Phase: UpdateFailed, Version: m.upd.Version, Error: err.Error()}
			m.log("piko: the update failed", "pw", pw, "err", err.Error())
			return
		}
		v := versionOf(pw)
		m.upd = UpdateProgress{Phase: UpdateDone, Version: v, PikoVersion: pikoVersionOf(pw)}
		m.log("piko: pw updated", "pw", pw, "version", v)
	}()
	return nil
}

// ErrUpdating is a second update while one runs or waits.
var ErrUpdating = errors.New("pw is being updated already")

// ErrRemoving is an install, Use piko or an update while pw is being
// removed.
var ErrRemoving = errors.New("pw is being removed")

// otherRuns is the install, update or removal that runs now, as the error
// a press is answered with; nil for none.
func (m *Module) otherRuns() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.otherRunsLocked()
}

// otherRunsLocked is otherRuns with mu held.
func (m *Module) otherRunsLocked() error {
	switch {
	case m.cancel != nil:
		return ErrBusy
	case m.removing:
		return ErrRemoving
	}
	m.updMu.Lock()
	defer m.updMu.Unlock()
	if m.updCancel != nil {
		return ErrUpdating
	}
	return nil
}

// ErrNewerHere is an update asked where the platform's pw is older.
var ErrNewerHere = errors.New("Your pw is newer than the one this platform serves.")

// errCalledOff is the person's Call it off, which is no failure.
var errCalledOff = errors.New("called off")

// handOverWait is how long pw's own daemon is given to move to the new pw
// once idle (it looks every few seconds) before the Studio restarts it.
var handOverWait = 30 * time.Second

func (m *Module) runUpdate(ctx context.Context, pw, host string) error {
	until := time.Now().Add(waitLimit)
	for {
		n, err := m.turnsRunning(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		m.updMu.Lock()
		m.upd.Phase, m.upd.Running = UpdateWaiting, n
		m.updMu.Unlock()
		if time.Now().After(until) {
			return errors.New("The turns did not end within 12 hours, so pw was not updated.")
		}
		select {
		case <-ctx.Done():
			return errCalledOff
		case <-time.After(waitEvery):
		}
	}
	m.updMu.Lock()
	m.upd.Phase, m.upd.Running = UpdateUpdating, 0
	m.updMu.Unlock()
	before := versionOf(pw)
	// The daemons that answer now are the ones to see onto the new pw.
	var answered []Daemon
	var was []string
	for _, d := range m.daemons() {
		if st := d.State(ctx); st != nil {
			answered, was = append(answered, d), append(was, st.Version)
		}
	}
	out, err := m.upgrade(ctx, pw, host)
	if err != nil {
		// pw replaces itself only once the new one is checked, so the old
		// one is still in place and working.
		why := lastSaid(out)
		if why == "" {
			why = err.Error()
		}
		return errors.New("pw was not updated and works as before: " + why)
	}
	if r, ok := m.ours(pw); ok {
		r.Version = versionOf(pw)
		if err := m.keepReceipt(*r); err != nil {
			m.log("piko: the install's record was not updated", "err", err.Error())
		}
	}
	after := versionOf(pw)
	if after == before && before != "" {
		m.log("piko: pw upgrade left the version as it was", "version", after)
		return nil
	}
	return m.moveDaemons(context.WithoutCancel(ctx), after, answered, was)
}

// moveDaemons sees each daemon that answered before onto the new pw (version
// want): pw's own daemon moves there by itself, between turns, so it is
// given that time; one that has not moved once idle is stopped and started
// again from the new file, its sessions kept. Done only once the daemon
// that answers is the new one.
func (m *Module) moveDaemons(ctx context.Context, want string, ds []Daemon, was []string) error {
	for i, d := range ds {
		if was[i] == want {
			continue
		}
		if err := m.moveDaemon(ctx, d, want, was[i]); err != nil {
			return err
		}
	}
	return nil
}

// moveDaemon sees d, which answered before the update on version old, onto
// want.
func (m *Module) moveDaemon(ctx context.Context, d Daemon, want, old string) error {
	var st *DaemonState
	stillOld := func(why string) error {
		return fmt.Errorf("pw is now %s, but %s still runs %s: %s", want, d.Name, old, why)
	}
	until := time.Now().Add(waitLimit)
	idleSince := time.Time{}
	for {
		if st = m.answering(ctx, d, want); st == nil {
			return fmt.Errorf("pw is now %s, but %s stopped and did not start again", want, d.Name)
		}
		if st.Version == want {
			return nil
		}
		old = st.Version
		n, err := d.Turns(ctx)
		if err != nil {
			return stillOld(err.Error())
		}
		m.updMu.Lock()
		m.upd.Phase, m.upd.Running = UpdateMoving, n
		m.updMu.Unlock()
		if n > 0 {
			idleSince = time.Time{}
		} else if idleSince.IsZero() {
			idleSince = time.Now()
		} else if time.Since(idleSince) >= handOverWait {
			break
		}
		if time.Now().After(until) {
			return stillOld("its turns did not end within 12 hours. It moves once they do, or when it is started again.")
		}
		time.Sleep(waitEvery / 5)
	}
	// Idle, and not moved: stopped and started from the new file. A turn
	// begun just now is left to end first.
	if n, err := d.Turns(ctx); err != nil || n > 0 {
		return m.moveDaemon(ctx, d, want, old)
	}
	if err := d.Stop(ctx); err != nil {
		return stillOld("it did not stop (" + err.Error() + ")")
	}
	if err := d.Start(ctx); err != nil {
		return stillOld("it did not start again (" + err.Error() + ")")
	}
	if now := d.State(ctx); now == nil || now.Version != want {
		got := "nothing"
		if now != nil {
			got = now.Version
		}
		return fmt.Errorf("pw is now %s, but %s started again with %s", want, d.Name, got)
	}
	return nil
}

// answering is what d says now. d answered before, so silence is most
// likely its own restart onto the new pw: it is given handOverWait to come
// back, then started by the Studio; nil where it does not answer even so.
func (m *Module) answering(ctx context.Context, d Daemon, want string) *DaemonState {
	if st := d.State(ctx); st != nil {
		return st
	}
	for until := time.Now().Add(handOverWait); time.Now().Before(until); {
		time.Sleep(waitEvery / 5)
		if st := d.State(ctx); st != nil {
			return st
		}
	}
	if err := d.Start(ctx); err != nil {
		m.log("piko: the daemon did not start again after the update", "daemon", d.Name, "err", err.Error())
		return nil
	}
	return d.State(ctx)
}

// StopUpdate calls off an update that waits for turns to end.
func (m *Module) StopUpdate() bool {
	m.updMu.Lock()
	defer m.updMu.Unlock()
	if m.updCancel == nil || m.upd.Phase != UpdateWaiting {
		return false
	}
	m.updCancel()
	return true
}

// UpdateState is the update's progress.
func (m *Module) UpdateState() UpdateProgress {
	m.updMu.Lock()
	defer m.updMu.Unlock()
	if m.upd.Phase == "" {
		return UpdateProgress{Phase: UpdateIdle}
	}
	return m.upd
}

// lastSaid is the last line a program printed that says something.
func lastSaid(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if len(l) > 300 {
				l = l[:300]
			}
			return l
		}
	}
	return ""
}

// statRegular is f's info where f is a plain file, not a link.
func statRegular(f string) (os.FileInfo, bool) {
	fi, err := os.Lstat(f)
	return fi, err == nil && fi.Mode().IsRegular()
}

// withLoginPath reads the login shell's PATH for the PATH line's state, on
// Settings' piko page: the Studio's own PATH is short where it was opened
// from the Finder. Read at most every five minutes.
func (m *Module) withLoginPath(o *Offer) {
	p := o.Path
	if p == nil || o.Installed == nil || p.OnPath || p.Added || p.dir == "" {
		return
	}
	m.updMu.Lock()
	seen, at := m.loginPath, m.loginPathAt
	m.updMu.Unlock()
	if at.IsZero() || time.Since(at) > 5*time.Minute {
		read := m.LoginPath
		if read == nil {
			read = func() string { return LoginShellPath(m.Getenv("SHELL"), m.Home) }
		}
		seen = read()
		m.updMu.Lock()
		m.loginPath, m.loginPathAt = seen, time.Now()
		m.updMu.Unlock()
	}
	p.OnPath = onPath(p.dir, seen)
}
