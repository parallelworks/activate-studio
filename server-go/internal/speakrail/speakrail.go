// Package speakrail sets up and runs Speakrail, voice mode's service, on
// this computer, so turning voice on is one step: it says whether the
// computer can run it and with which setup (machine.go), installs it in a
// folder of the Studio's own (install.go), and runs it as a program the
// Studio starts when someone talks and stops when the Studio stops
// (service.go). What it installs is pinned (pins.go). package voice has the
// routes and relays the conversation.
package speakrail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Manager is this computer's Speakrail. Its methods may be called at once.
type Manager struct {
	opts Options
	sys  System

	mu  sync.Mutex
	job *job
	run *run
	// cutJob and cutRun are what Cut stopped, for WaitCut.
	cutJob *job
	cutRun *run
	fail   string // why the last setup or start failed
	// talks is how many conversations run.
	talks int
	// seen is the last look at the computer.
	seen   Machine
	seenAt time.Time
}

// Options are what a Manager is made with.
type Options struct {
	// Home is the folder Speakrail is installed in, the Studio's own.
	Home string
	Log  *slog.Logger
	// Wanted is whether voice is on, through this Speakrail. While it is
	// not, a running one is stopped.
	Wanted func() bool
	// Hold, while true, keeps a running one that is not Wanted: the
	// settings that say whether voice is on were not read. Nil never holds.
	Hold func() bool
	// Installed is called when a setup finished (true) and when it was
	// removed (false), to turn voice on and off in the settings.
	Installed func(on bool) error
	// Elsewhere is why voice is not set up by this Studio at all, or "".
	Elsewhere string
}

// New is the Manager for o.
func New(o Options) *Manager {
	if o.Wanted == nil {
		o.Wanted = func() bool { return true }
	}
	if o.Installed == nil {
		o.Installed = func(bool) error { return nil }
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Manager{opts: o, sys: host()}
}

// Home is the install folder under a Studio's data folder. Speakrail's
// native builds do not take a path with a space, which a Mac app's data
// folder has, so there it is in the account's home.
func Home(data string) string {
	if !strings.ContainsAny(data, " \t") {
		return filepath.Join(data, "speakrail")
	}
	h, err := os.UserHomeDir()
	if err != nil {
		h = data
	}
	return filepath.Join(h, ".activate-studio", "speakrail")
}

// Installed is what is set up.
type Installed struct {
	Setup string `json:"setup"`
	Label string `json:"label"`
	// Update is whether this Studio release installs something newer.
	Update bool `json:"update,omitempty"`
}

// The states Speakrail can be in here.
const (
	NotSet     = "none"       // not set up
	Installing = "installing" // being set up (State.Job)
	Unfinished = "unfinished" // a setup stopped before its end
	Stopped    = "stopped"
	Starting   = "starting"
	Ready      = "ready"
	Asleep     = "asleep" // runs, its models unloaded until someone talks
	Failed     = "failed"
)

// State is what Settings shows.
type State struct {
	State string `json:"state"`
	// Elsewhere is why this Studio does not set voice up, or "".
	Elsewhere string     `json:"elsewhere,omitempty"`
	Fit       *Fit       `json:"fit,omitempty"`
	Installed *Installed `json:"installed,omitempty"`
	Job       *Progress  `json:"job,omitempty"`
	// Detail is what a starting one does, or why the last one failed.
	Detail string `json:"detail,omitempty"`
	// On is whether voice is on, through this Speakrail.
	On bool `json:"on"`

	// On a Studio ACTIVATE started (Hosted), the service is a run of the
	// speakrail workflow (Run) on the Studio's host (Resource, where it is
	// known), and Trust is what the person has to approve first.
	Hosted   bool   `json:"hosted,omitempty"`
	Run      string `json:"run,omitempty"`
	Resource string `json:"resource,omitempty"`
	Trust    string `json:"trust,omitempty"`
}

// record is <home>/studio.json: what the Studio installed. Its presence
// also marks the folder as the Studio's to remove.
type record struct {
	Pin    string `json:"pin"`
	Commit string `json:"commit"`
	Setup  string `json:"setup"`
	// Done is whether the setup reached its end.
	Done bool `json:"done"`
	// Pulled are the container images the setup brought, which removing
	// it takes away.
	Pulled []string `json:"pulled,omitempty"`
}

func (m *Manager) recordFile() string { return filepath.Join(m.opts.Home, "studio.json") }

// record is what is installed, or nil.
func (m *Manager) record() *record {
	b, err := os.ReadFile(m.recordFile())
	if err != nil {
		return nil
	}
	var r record
	if json.Unmarshal(b, &r) != nil || r.Setup == "" {
		return nil
	}
	return &r
}

func (m *Manager) writeRecord(r record) error {
	b, _ := json.MarshalIndent(r, "", " ")
	tmp := m.recordFile() + ".new"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.recordFile())
}

// machine is the computer as last looked at, up to 20 seconds ago, or as it
// is now with fresh.
func (m *Manager) machine(ctx context.Context, fresh bool) Machine {
	m.mu.Lock()
	if !fresh && time.Since(m.seenAt) < 20*time.Second {
		defer m.mu.Unlock()
		return m.seen
	}
	m.mu.Unlock()
	seen := look(ctx, m.sys, m.opts.Home)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen, m.seenAt = seen, time.Now()
	return seen
}

// State says how Speakrail stands here. fresh looks at the computer again.
func (m *Manager) State(ctx context.Context, fresh bool) State {
	st := State{State: NotSet, Elsewhere: m.opts.Elsewhere, On: m.opts.Wanted()}
	if st.Elsewhere != "" {
		return st
	}
	rec := m.record()
	m.mu.Lock()
	j, r := m.job, m.run
	st.Detail = m.fail
	m.mu.Unlock()
	if rec != nil {
		s, _ := setup(rec.Setup)
		st.Installed = &Installed{Setup: rec.Setup, Label: s.Label, Update: rec.Done && rec.Pin != pin}
	}
	switch {
	case j != nil:
		st.State, st.Job, st.Detail = Installing, j.progress(), ""
		return st
	case rec == nil:
	case !rec.Done:
		st.State = Unfinished
	case r == nil:
		st.State = Stopped
		if st.Detail != "" {
			st.State = Failed
		}
	case !r.isReady():
		st.State, st.Detail = Starting, r.saying()
	default:
		st.State, st.Detail = r.engines(ctx)
	}
	if st.State == NotSet || st.State == Unfinished {
		f := fit(m.machine(ctx, fresh))
		st.Fit = &f
	}
	return st
}

// Here is whether Speakrail is set up here, or being set up.
func (m *Manager) Here() bool {
	if m.opts.Elsewhere != "" {
		return false
	}
	m.mu.Lock()
	busy := m.job != nil
	m.mu.Unlock()
	rec := m.record()
	return busy || rec != nil && rec.Done
}

// Start starts the service where it does not run, without waiting.
func (m *Manager) Start(context.Context) error {
	_, err := m.ensure()
	return err
}

// Busy is whether a restart of the Studio would cut something off: a setup
// under way or a conversation.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.job != nil || m.talks > 0
}

// Talking counts a conversation until the function it returns is called.
func (m *Manager) Talking() func() {
	m.mu.Lock()
	m.talks++
	m.mu.Unlock()
	return sync.OnceFunc(func() {
		m.mu.Lock()
		m.talks--
		m.mu.Unlock()
	})
}

// Close stops the setup under way and the service, as the Studio stops; it
// returns how many it stopped. The service gets a moment to end its
// engines, and goes on ending them if that takes longer.
func (m *Manager) Close() int {
	n := m.Cut()
	m.WaitCut()
	return n
}

// Cut is Close's first half, which the Studio's stop runs with the other
// stop hooks (app.OnStopWait): the setup is called off and the service is
// told to stop, at once. Returns how many it stopped.
func (m *Manager) Cut() int {
	m.mu.Lock()
	j, r := m.job, m.run
	m.cutJob, m.cutRun = j, r
	m.mu.Unlock()
	n := 0
	if j != nil {
		n++
		j.cancel()
	}
	if r != nil {
		n++
		go r.stop()
	}
	return n
}

// WaitCut is Close's second half: up to 3 s for the setup to end and for
// the service, side by side. A setup cut off is left unfinished, as one
// that stops for any other reason, until voice is set up again; a service
// still ending then, in a group of its own, ends on the TERM it was sent
// (or, on Linux, the one its parent's end sends), and the next start's
// Sweep stops one that did not.
func (m *Manager) WaitCut() {
	m.mu.Lock()
	j, r := m.cutJob, m.cutRun
	m.mu.Unlock()
	var wg sync.WaitGroup
	if j != nil {
		wg.Go(func() { within(j.done, cutWait) })
	}
	if r != nil {
		wg.Go(func() { within(r.done, cutWait) })
	}
	wg.Wait()
}

// cutWait is how long WaitCut waits for each.
const cutWait = 3 * time.Second

func within(done <-chan struct{}, d time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// Sweep is what a Studio that starts does: it stops what one that died left
// running, which would hold the memory of its models.
func (m *Manager) Sweep(ctx context.Context) {
	if m.opts.Elsewhere == "" && m.record() != nil {
		m.sweep(ctx)
	}
}

// Stop stops the service; talking starts it again.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	r := m.run
	m.fail = ""
	m.mu.Unlock()
	if r == nil {
		return nil
	}
	go r.stop()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Remove stops Speakrail and deletes what the Studio installed, the
// container images it brought included, and turns voice off.
func (m *Manager) Remove(ctx context.Context) error {
	m.mu.Lock()
	j := m.job
	m.mu.Unlock()
	if j != nil {
		j.cancel()
		<-j.done
	}
	rec := m.record()
	if rec == nil {
		return refuse("Voice is not set up on this computer.")
	}
	if err := m.opts.Installed(false); err != nil {
		return err
	}
	if err := m.Stop(ctx); err != nil {
		return err
	}
	m.sweep(ctx)
	if err := os.RemoveAll(m.opts.Home); err != nil {
		return err
	}
	for _, i := range rec.Pulled {
		// Kept where a container still runs it.
		m.sys.Run(ctx, "docker", "image", "rm", i)
	}
	m.mu.Lock()
	m.fail, m.seenAt = "", time.Time{}
	m.mu.Unlock()
	return nil
}

// pinOf is the name of a release's pins.
func pinOf(files ...[]byte) string {
	h := sha256.New()
	for _, s := range []string{Commit, packagesBefore, uvVersion, vllmImage, audioImage} {
		h.Write([]byte(s + "\n"))
	}
	for _, f := range files {
		h.Write(f)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
