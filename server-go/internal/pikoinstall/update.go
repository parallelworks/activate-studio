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

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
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
// newer one, or an older one (Older) where the platform went back, which
// pw upgrade goes to all the same.
type Update struct {
	Version string `json:"version"`
	Older   bool   `json:"older,omitempty"`
	// Why says, where it is so, that this pw is not the Studio's to update;
	// Command is then what to run, as whoever can.
	Why     string `json:"why,omitempty"`
	Command string `json:"command,omitempty"`
}

// Update phases.
const (
	UpdateIdle     = "idle"
	UpdateWaiting  = "waiting"
	UpdateUpdating = "updating"
	UpdateDone     = "done"
	UpdateFailed   = "failed"
)

// UpdateProgress is GET /api/piko/update.
type UpdateProgress struct {
	Phase string `json:"phase"`
	// Running is how many turns an update waits for.
	Running int `json:"running,omitempty"`
	// Version is the release asked for; once done, the version pw says.
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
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
	if o.Installed == nil || o.Installed.Kind != "pw" || o.Installed.Version == "" {
		return
	}
	v := m.latest(ctx, fresh)
	have := o.Installed.Version
	if v == "" || (!OlderThan(have, v) && !OlderThan(v, have)) {
		return
	}
	u := &Update{Version: v, Older: OlderThan(v, have)}
	u.Why, u.Command = m.notOurs(o.Installed.Path)
	o.Update = u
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

// turnsRunning is how many turns run in the daemon the Studio uses, waiting
// on an approval included; none where no daemon answers.
func (m *Module) turnsRunning(ctx context.Context) (int, error) {
	if m.Running != nil {
		return m.Running(ctx)
	}
	sites := agentsites.Current()
	if sites == nil || sites.Daemon == nil {
		return 0, nil
	}
	c := sites.Daemon.Local()
	if sites.Daemon.Status(ctx, c) == nil {
		return 0, nil
	}
	v, err := c.Call(ctx, http.MethodGet, "/v1/sessions", nil, 10*time.Second)
	if err != nil {
		return 0, errors.New("piko did not say what it is running: " + err.Error())
	}
	n := 0
	for _, s := range jsonv.Arr(v) {
		switch jsonv.Str(jsonv.Path(jsonv.Obj(s), "status")) {
		case "running", "awaiting_approval":
			n++
		}
	}
	return n, nil
}

// upgrade runs `pw upgrade` for pw with this Studio's platform named.
func (m *Module) upgrade(ctx context.Context, pw, host string) (string, error) {
	if m.Upgrade != nil {
		return m.Upgrade(ctx, pw, host)
	}
	out, err := bounded(UpdateLimit, m.Home, pw, "upgrade", "--platform-host", host)
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		// What pw says when it fails, it says on stderr.
		out = append(out, ee.Stderr...)
	}
	return string(out), err
}

// StartUpdate begins `pw upgrade` in the background: the person pressed
// Update. While turns run it is refused, or with whenIdle it waits for
// them to end ("Update when it ends").
func (m *Module) StartUpdate(r *http.Request, whenIdle bool) error {
	o := m.State(r)
	if o.Installed == nil || o.Installed.Kind != "pw" {
		return errors.New("There is no pw here to update.")
	}
	pw := o.Installed.Path
	if why, cmd := m.notOurs(pw); why != "" {
		if cmd != "" {
			why += " " + cmd
		}
		return errors.New(why)
	}
	m.mu.Lock()
	installing := m.cancel != nil
	m.mu.Unlock()
	if installing {
		return ErrBusy
	}
	n, err := m.turnsRunning(r.Context())
	if err != nil {
		return err
	}
	if n > 0 && !whenIdle {
		return &TurnsRunning{N: n}
	}
	m.updMu.Lock()
	if m.updCancel != nil {
		m.updMu.Unlock()
		return ErrUpdating
	}
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit+UpdateLimit)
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
	host := m.Host()
	go func() {
		defer cancel()
		err := m.runUpdate(ctx, pw, host)
		m.updMu.Lock()
		defer m.updMu.Unlock()
		m.updCancel = nil
		if err != nil {
			m.upd = UpdateProgress{Phase: UpdateFailed, Version: m.upd.Version, Error: err.Error()}
			m.log("piko: the update failed", "pw", pw, "err", err.Error())
			return
		}
		v := versionOf(pw)
		m.upd = UpdateProgress{Phase: UpdateDone, Version: v}
		m.log("piko: pw updated", "pw", pw, "version", v)
	}()
	return nil
}

// ErrUpdating is a second update while one runs or waits.
var ErrUpdating = errors.New("pw is being updated already")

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
			return errors.New("The update was called off; pw is as it was.")
		case <-time.After(waitEvery):
		}
	}
	m.updMu.Lock()
	m.upd.Phase, m.upd.Running = UpdateUpdating, 0
	m.updMu.Unlock()
	before := versionOf(pw)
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
	if after := versionOf(pw); after == before && before != "" {
		m.log("piko: pw upgrade left the version as it was", "version", after)
	}
	return nil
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
