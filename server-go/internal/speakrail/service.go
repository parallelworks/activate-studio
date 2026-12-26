package speakrail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// run is the service: Speakrail's `run`, a child of the Studio's, from the
// moment it is asked for.
type run struct {
	m *Manager
	// ready closes once it takes conversations, and done once it is over,
	// err then saying why.
	ready, done chan struct{}
	err         error
	// quit closes when it is told to stop.
	quit     chan struct{}
	quitOnce sync.Once

	mu  sync.Mutex
	say string
	url string
	tok string
	pid int
	log string
}

// idleOnNVIDIA is how many minutes after the last conversation an NVIDIA
// setup gives its GPU memory back. Speakrail itself keeps it for good
// there, and gives a Mac's back after ten minutes.
const idleOnNVIDIA = 30

// startLimit is how long a start may take: the engines' own limits come
// to less.
const startLimit = 20 * time.Minute

// Ready starts the service where it does not run, waits until it takes a
// conversation, telling say what it does meanwhile, and returns its
// address and token.
func (m *Manager) Ready(ctx context.Context, say func(string)) (url, token string, err error) {
	for try := 0; ; try++ {
		r, err := m.ensure()
		if err != nil {
			return "", "", err
		}
		if err := r.wait(ctx, say); err != nil {
			return "", "", err
		}
		st, err := r.wake(ctx, say)
		if err != nil {
			return "", "", err
		}
		// Engines that failed stay so until Speakrail starts again.
		if st != Failed || try > 0 {
			return r.url, r.tok, nil
		}
		if err := m.Stop(ctx); err != nil {
			return "", "", err
		}
	}
}

// ensure is the service, started if it was not running.
func (m *Manager) ensure() (*run, error) {
	rec := m.record()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run != nil {
		return m.run, nil
	}
	if rec == nil || !rec.Done {
		if m.job != nil {
			return nil, refuse("Voice is being set up on this computer.")
		}
		return nil, refuse("Voice is not set up on this computer yet (Settings, Feature previews).")
	}
	r := &run{m: m, ready: make(chan struct{}), done: make(chan struct{}), quit: make(chan struct{}), say: "Starting voice"}
	m.run, m.fail = r, ""
	go func() {
		err := r.serve(rec.Setup)
		m.mu.Lock()
		m.run = nil
		if err != nil && !r.quitting() {
			m.fail = err.Error()
			m.opts.Log.Warn("voice: stopped", "err", m.fail)
		}
		m.mu.Unlock()
		if err == nil {
			err = refuse("Voice was stopped.")
		}
		r.err = err
		close(r.done)
	}()
	return r, nil
}

func (r *run) isReady() bool {
	select {
	case <-r.ready:
		return true
	default:
		return false
	}
}

func (r *run) quitting() bool {
	select {
	case <-r.quit:
		return true
	default:
		return false
	}
}

func (r *run) saying() string { r.mu.Lock(); defer r.mu.Unlock(); return r.say }

func (r *run) says(s string) { r.mu.Lock(); r.say = s; r.mu.Unlock() }

// wait waits until the service is ready, telling say what it does when
// that changes, and every few seconds.
func (r *run) wait(ctx context.Context, say func(string)) error {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		if !r.isReady() {
			say(r.saying())
		}
		select {
		case <-r.done:
			return r.err
		case <-r.ready:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// stop ends the service and waits until it is gone.
func (r *run) stop() {
	r.quitOnce.Do(func() { close(r.quit) })
	<-r.done
}

// serve runs the service until it ends. It returns nil when it was told
// to stop.
func (r *run) serve(id string) error {
	m := r.m
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-r.quit:
			cancel()
		case <-ctx.Done():
		}
	}()
	if m.sys.OS == "linux" {
		if o := other(ctx, m.sys, m.opts.Home); o != "" {
			return refuse("Another Speakrail runs on this computer (%s), and a computer runs one at a time.", o)
		}
	}
	m.sweep(ctx)
	if r.quitting() {
		return nil
	}
	args, port, err := m.command(ctx, id)
	if err != nil {
		return err
	}
	more := map[string]string{"UI_HOST": "127.0.0.1", "UI_PORT": strconv.Itoa(port), "PYTHONUNBUFFERED": "1"}
	if m.sys.OS == "linux" {
		more["IDLE_OFFLOAD_MIN"] = strconv.Itoa(idleOnNVIDIA)
	}
	r.log = filepath.Join(m.opts.Home, "logs", "studio-run.log")
	if err := os.MkdirAll(filepath.Dir(r.log), 0o700); err != nil {
		return err
	}
	log, err := os.Create(r.log)
	if err != nil {
		return err
	}
	cmd := exec.Command(m.python(), args...)
	cmd.Dir, cmd.Env = filepath.Join(m.opts.Home, "app"), m.env(more)
	cmd.Stdout, cmd.Stderr = log, log
	ownGroup(cmd)
	started, exited := make(chan error, 1), make(chan struct{})
	go func() {
		// The kernel ends the service with the thread that started it
		// (parentDeath), so this one is kept for as long as it runs.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(exited)
		defer log.Close()
		memlimit.Prepare(cmd, memlimit.Service)
		err := cmd.Start()
		if err == nil {
			memlimit.Mark(cmd.Process.Pid, memlimit.Service)
		}
		started <- err
		if err == nil {
			cmd.Wait()
		}
	}()
	if err := <-started; err != nil {
		return fmt.Errorf("voice could not start: %w", err)
	}
	r.mu.Lock()
	r.url, r.pid = "http://127.0.0.1:"+strconv.Itoa(port), cmd.Process.Pid
	r.mu.Unlock()
	m.opts.Log.Info("voice: Speakrail starting", "pid", cmd.Process.Pid, "port", port, "setup", id)

	end := func() {
		terminate(cmd.Process.Pid)
		if !within(exited, 50*time.Second) {
			killGroup(cmd)
			<-exited
		}
		c, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		m.sweep(c)
	}
	deadline := time.Now().Add(startLimit)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for n := 0; ; n++ {
		select {
		case <-exited:
			if r.quitting() {
				return nil
			}
			out, _ := os.ReadFile(r.log)
			why := reason(strings.Split(string(out), "\n"))
			if !r.isReady() {
				// Speakrail reads its measurements of this computer as it
				// starts, and a bad one would stop every start: it
				// measures again.
				_ = os.Remove(filepath.Join(m.opts.Home, "config", "benchmark.json"))
			}
			c, done := context.WithTimeout(context.Background(), time.Minute)
			m.sweep(c)
			done()
			if why == "" {
				why = "Speakrail ended."
			}
			return errors.New(why)
		case <-r.quit:
			end()
			return nil
		case <-t.C:
		}
		if r.isReady() {
			// Voice turned off in Settings stops it.
			if n%5 == 0 && !m.opts.Wanted() && (m.opts.Hold == nil || !m.opts.Hold()) {
				r.quitOnce.Do(func() { close(r.quit) })
			}
			continue
		}
		out, _ := os.ReadFile(r.log)
		r.says(phase(string(out)))
		if strings.Contains(string(out), "Speakrail is ready") {
			b, err := os.ReadFile(filepath.Join(m.opts.Home, "config", "api_token"))
			if err != nil {
				end()
				return err
			}
			r.mu.Lock()
			r.tok = strings.TrimSpace(string(b))
			r.mu.Unlock()
			close(r.ready)
			m.opts.Log.Info("voice: Speakrail ready", "pid", cmd.Process.Pid)
		} else if time.Now().After(deadline) {
			end()
			return errors.New("Voice did not start within 20 minutes.")
		}
	}
}

var engineReady = regexp.MustCompile(`(?m)^\[(asr|tts|llm)/[^\]]+\] ready`)

// phase is what a starting Speakrail does, from its output.
func phase(out string) string {
	switch {
	case strings.Contains(out, "Rendering the phrase cache"):
		return "Preparing the voice, once"
	case strings.Contains(out, "Measuring this machine"):
		return "Measuring this computer, once"
	}
	if n := len(engineReady.FindAllString(out, -1)); n < 3 {
		return fmt.Sprintf("Loading the voice models (%d of 3)", n+1)
	}
	return "Starting voice"
}

// command is the service's arguments, with free ports for each engine,
// and the port it listens on.
func (m *Manager) command(ctx context.Context, id string) ([]string, int, error) {
	config, err := os.ReadFile(filepath.Join(m.opts.Home, "app", "configs", id+".toml"))
	if err != nil {
		return nil, 0, err
	}
	var held []net.Listener
	defer func() {
		for _, l := range held {
			l.Close()
		}
	}()
	free := func() (int, error) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		held = append(held, l)
		return l.Addr().(*net.TCPAddr).Port, nil
	}
	port, err := free()
	if err != nil {
		return nil, 0, err
	}
	args := []string{"-u", "-m", "speakrail", "run", "--config", id}
	engines := tomlTable(string(config), "engines")
	roles := make([]string, 0, len(engines))
	for role := range engines {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		e := engines[role]
		b, err := os.ReadFile(filepath.Join(m.opts.Home, "engines", e, "engine.toml"))
		if err != nil {
			b, err = os.ReadFile(filepath.Join(m.opts.Home, "app", "engines", e, "engine.toml"))
		}
		if err != nil {
			return nil, 0, err
		}
		for k := range tomlTable(string(b), "ports") {
			p, err := free()
			if err != nil {
				return nil, 0, err
			}
			args = append(args, "--param", fmt.Sprintf("%s:port_%s=%d", e, k, p))
		}
	}
	if s, ok := setup(id); ok && s.Card > 0 {
		if g, _ := gpu(ctx, m.sys); g != nil {
			if share := gpuShare(string(config), engines["llm"], s.Card, g.Total); share != "" {
				args = append(args, "--param", engines["llm"]+":gpu_share="+share)
			}
		}
	}
	return args, port, nil
}

// gpuShare is the share of a GPU of total bytes that gives the language
// model what config gives it on one of card bytes, or "" where config's
// own does.
func gpuShare(config, engine string, card, total int64) string {
	share, err := strconv.ParseFloat(tomlTable(config, `params."`+engine+`"`)["gpu_share"], 64)
	// A card's memory is a little under or over its name's.
	if err != nil || total <= card+gib {
		return ""
	}
	return strconv.FormatFloat(share*float64(card)/float64(total), 'f', 3, 64)
}

// engines is the state of the running service's engines: Ready, Asleep,
// Starting or Failed, and why.
func (r *run) engines(ctx context.Context) (state, detail string) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", r.url+"/v1/control/status", nil)
	if err != nil {
		return Ready, ""
	}
	req.Header.Set("Authorization", "Bearer "+r.tok)
	res, err := direct.Do(req)
	if err != nil {
		return Ready, ""
	}
	defer res.Body.Close()
	var st struct{ State, Error string }
	json.NewDecoder(res.Body).Decode(&st)
	switch st.State {
	case "stopped", "unloading":
		return Asleep, ""
	case "loading":
		return Starting, "Loading the voice models"
	case "failed":
		return Failed, st.Error
	}
	return Ready, ""
}

// wake loads the engines of the running service where they are unloaded,
// and waits until they are in, telling say meanwhile. Speakrail would load
// them for a conversation that opens, but it ends one that waits more than
// 20 seconds for them.
func (r *run) wake(ctx context.Context, say func(string)) (state string, err error) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		st, _ := r.engines(ctx)
		switch st {
		case Asleep:
			if err := r.load(ctx); err != nil {
				return st, err
			}
		case Starting:
		default:
			return st, nil
		}
		say("Loading the voice models")
		select {
		case <-r.done:
			return st, r.err
		case <-ctx.Done():
			return st, ctx.Err()
		case <-t.C:
		}
	}
}

// load asks the running service to load its engines. It answers at once,
// saying when they do not fit in the memory that is free.
func (r *run) load(ctx context.Context) error {
	// One that is unloading answers when it has.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", r.url+"/v1/control/load", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := direct.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 300 {
		return nil
	}
	var no struct{ Error struct{ Message string } }
	json.NewDecoder(res.Body).Decode(&no)
	if no.Error.Message == "" {
		return fmt.Errorf("the voice models could not be loaded (%d)", res.StatusCode)
	}
	return errors.New(no.Error.Message)
}

// direct reaches this computer's own addresses, whatever proxy is set.
var direct = &http.Client{Transport: &http.Transport{Proxy: nil}}

// sweep ends what is left of this install: programs whose own path is in
// its folder, and on Linux its containers. Called while none is meant to
// run.
func (m *Manager) sweep(ctx context.Context) {
	prefix := m.opts.Home + "/"
	for i := 0; i < 90; i++ {
		pids := m.processes(ctx, prefix)
		if len(pids) == 0 || ctx.Err() != nil {
			break
		}
		for _, p := range pids {
			switch {
			case i == 0:
				terminate(p)
			case i == 80:
				kill(p)
			}
		}
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	if m.sys.OS != "linux" || !m.sys.Look("docker") {
		return
	}
	names, _ := containers(ctx, m.sys, m.opts.Home)
	for n, ours := range names {
		if ours {
			m.sys.Run(ctx, "docker", "rm", "-f", n)
		}
	}
}

// processes are the programs that run from under prefix.
func (m *Manager) processes(ctx context.Context, prefix string) []int {
	out, err := m.sys.Run(ctx, "ps", "-axww", "-o", "pid=,args=")
	if err != nil {
		return nil
	}
	var pids []int
	for _, l := range strings.Split(out, "\n") {
		pid, args, _ := strings.Cut(strings.TrimSpace(l), " ")
		if n, err := strconv.Atoi(pid); err == nil && strings.HasPrefix(strings.TrimSpace(args), prefix) {
			pids = append(pids, n)
		}
	}
	return pids
}
