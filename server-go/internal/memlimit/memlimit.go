// Package memlimit keeps the Studio, its server and every program it
// starts, inside one memory limit (STUDIO_MEMORY_LIMIT), so a Studio
// shared on a cluster's node never takes the node down with it.
//
// Nodes built from hardened images run without swap and reserve a large
// share of memory for the kernel, so when a program outgrows the rest the
// node does not kill it: it stalls, reclaiming file pages, for as long as
// the program keeps asking. The Studio therefore keeps under its own limit
// instead of waiting for the kernel: workers take new files only while
// there is room (Room), the index runs fewer of them (Jobs), and the
// Governor stops a program the server started when the whole of it is
// over the limit all the same, the indexing programs first (pick).
package memlimit

import (
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Env names the setting: a share of the computer's memory ("50%"), an
// amount ("6G", "512M", or bytes), or "off".
const Env = "STUDIO_MEMORY_LIMIT"

// Default is the limit where nothing sets one on a deployment the
// workflow launched on a cluster's node: half the computer's memory
// leaves the other half to whatever else the node runs, which is other
// people's work and the platform's own agent.
const Default = "50%"

// BoundedDefault is the limit where nothing sets one inside a control
// group with a memory limit (a scheduler job, a container): the group
// already keeps the computer safe, so the Studio takes most of what the
// person was given, leaving room for the kernel's charges the Studio does
// not see (files cached, tmpfs).
const BoundedDefault = "90%"

// LockEnv, set to 1 by whoever deploys the Studio, keeps Env as the limit:
// the app shows it but cannot change it, so the people a shared Studio
// serves cannot raise it.
const LockEnv = "STUDIO_MEMORY_LIMIT_LOCKED"

// Shared reports whether the Studio runs where others share the memory: a
// deployment the workflow launched on a cluster (it sets
// STUDIO_CLUSTER_PROVIDER), or inside a control group with a memory limit
// (a scheduler job, a container).
func Shared() bool { return os.Getenv("STUDIO_CLUSTER_PROVIDER") != "" || bounded() }

func defaultLimit() string {
	switch {
	case os.Getenv("STUDIO_CLUSTER_PROVIDER") != "":
		return Default
	case bounded():
		return BoundedDefault
	}
	return "off"
}

// Parse is the limit s names, in bytes, on a computer with total bytes of
// memory; 0 is no limit.
func Parse(s string, total uint64) (uint64, error) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "", "0", "off", "none", "unlimited":
		return 0, nil
	}
	if p, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || f <= 0 || f > 100 || math.IsNaN(f) {
			return 0, fmt.Errorf("%s: %q is not a share of memory between 0%% and 100%%", Env, s)
		}
		if total == 0 {
			return 0, fmt.Errorf("%s: %q is a share of memory, but this computer's memory is not known", Env, s)
		}
		return uint64(float64(total) * f / 100), nil
	}
	num := strings.TrimRight(s, "bBiI")
	mult := uint64(1)
	if n := len(num); n > 0 {
		switch num[n-1] {
		case 'k', 'K':
			mult, num = 1<<10, num[:n-1]
		case 'm', 'M':
			mult, num = 1<<20, num[:n-1]
		case 'g', 'G':
			mult, num = 1<<30, num[:n-1]
		case 't', 'T':
			mult, num = 1<<40, num[:n-1]
		}
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if err != nil || f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s: %q is neither a share (50%%) nor an amount (6G, 512M) of memory", Env, s)
	}
	return uint64(f * float64(mult)), nil
}

// Where a limit came from.
const (
	FromDefault = "default"
	FromEnv     = "deployment"
	FromApp     = "app"
)

var st struct {
	sync.Mutex
	once   sync.Once
	limit  atomic.Uint64
	of     string // what the limit was given as: "50%", "6G", "off"
	source string
	err    error
	file   string // where the app keeps the limit it was given, "" for none
	locked bool
	hooks  []func(uint64)
}

// Init is the server's: the limit comes from the app's own setting kept in
// file, where there is one and LockEnv does not hold Env, then from Env,
// then the default. Programs the server starts get the limit through Env,
// so they need no Init.
func Init(file string) {
	st.once.Do(func() {})
	st.Lock()
	defer st.Unlock()
	st.file = file
	identify()
	env, envSet := os.LookupEnv(Env)
	st.locked = truthy(os.Getenv(LockEnv))
	of, source := defaultLimit(), FromDefault
	if envSet {
		of, source = env, FromEnv
		os.Setenv(envAtStart, env)
	}
	if saved, err := os.ReadFile(file); err == nil && !st.locked && file != "" {
		// The app's value, then the deployment's when it was saved: a
		// deployment that has since set another limit wins over it.
		v, was, _ := strings.Cut(strings.TrimSpace(string(saved)), "\n")
		if v = strings.TrimSpace(v); v != "" && strings.TrimSpace(was) == env {
			of, source = v, FromApp
		} else if v != "" {
			os.Remove(file)
		}
	}
	applyLocked(of, source)
	// What the server starts inherits the limit in bytes, and keeps to it.
	os.Setenv(Env, strconv.FormatUint(st.limit.Load(), 10))
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Limit is the Studio's limit in bytes, from Init in the server, from Env
// in a program it started; 0 for none. A limit that cannot be read is no
// limit, with the reason in Err.
func Limit() uint64 {
	st.once.Do(func() {
		st.Lock()
		defer st.Unlock()
		v, set := os.LookupEnv(Env)
		if !set {
			v = defaultLimit()
		}
		applyLocked(v, FromEnv)
	})
	return st.limit.Load()
}

// Err is why the limit given was not used, nil when it was.
func Err() error {
	Limit()
	st.Lock()
	defer st.Unlock()
	return st.err
}

// OnChange calls f with the new limit each time Set changes it.
func OnChange(f func(uint64)) {
	st.Lock()
	st.hooks = append(st.hooks, f)
	st.Unlock()
}

// retuneServer gives the server's Go runtime its quarter of limit l to
// collect within, never below 256 MiB, where collecting would take the
// server's time for little; none without a limit.
func retuneServer(l uint64) {
	if l == 0 {
		debug.SetMemoryLimit(math.MaxInt64)
		return
	}
	debug.SetMemoryLimit(int64(max(l/4, 256<<20)))
}

// IndexNeed is the room an indexing pass waits for before it reads again:
// one worker reading an ordinary document.
const IndexNeed = 256 << 20

// Floor is the least limit Set takes: one at which the server and its
// long-lived services still leave an indexing pass IndexNeed under the
// stop line, at least 512 MiB. Below it an index would wait for room it
// can never have.
func Floor() uint64 {
	u := Used()
	fixed := u.Server + u.ByClass[Service.String()]
	if u.Server == 0 {
		fixed = SelfRSS()
	}
	need := (fixed + IndexNeed) * 16 / 15
	return max(512<<20, (need+(1<<20)-1)&^((1<<20)-1))
}

// Set is the app's setting: s as Parse reads it, "" to go back to the
// deployment's (Env) or the default. It is kept for the next start, and
// taken at once: the Governor's next look, and every program the server
// starts from now on.
func Set(s string) error {
	Limit()
	st.Lock()
	if st.locked {
		st.Unlock()
		return fmt.Errorf("the deployment fixes the memory limit (%s); it cannot be changed here", LockEnv)
	}
	s = strings.TrimSpace(s)
	b, err := Parse(s, Total())
	if err != nil {
		st.Unlock()
		return err
	}
	if t := Total(); b > 0 && t > 0 && b > t {
		st.Unlock()
		return fmt.Errorf("%s is more than this computer leaves the Studio, %s", s, Bytes(t))
	}
	if floor := Floor(); s != "" && b > 0 && b < floor {
		st.Unlock()
		return fmt.Errorf("%s is less than the Studio needs to run: at least %s", s, Bytes(floor))
	}
	if st.file != "" {
		var err error
		if s == "" {
			err = os.Remove(st.file)
			if os.IsNotExist(err) {
				err = nil
			}
		} else {
			// With the deployment's value it was set over (Init).
			err = os.WriteFile(st.file, []byte(s+"\n"+os.Getenv(envAtStart)+"\n"), 0o600)
		}
		if err != nil {
			st.Unlock()
			return fmt.Errorf("the memory limit could not be kept: %w", err)
		}
	}
	of, source := s, FromApp
	if s == "" {
		of, source = defaultLimit(), FromDefault
		if v := os.Getenv(envAtStart); v != "" {
			of, source = v, FromEnv
		}
	}
	applyLocked(of, source)
	l := st.limit.Load()
	os.Setenv(Env, strconv.FormatUint(l, 10))
	hooks := slices.Clone(st.hooks)
	st.Unlock()
	for _, f := range hooks {
		f(l)
	}
	return nil
}

// Info is the limit for a page.
type Info struct {
	Limit  uint64 `json:"limit"`
	Of     string `json:"of"`
	Source string `json:"source"`
	Locked bool   `json:"locked"`
	Total  uint64 `json:"total"`
	Error  string `json:"error,omitempty"`
}

// Current is the limit, what it was given as, and where it came from.
func Current() Info {
	Limit()
	st.Lock()
	defer st.Unlock()
	i := Info{Limit: st.limit.Load(), Of: st.of, Source: st.source, Locked: st.locked, Total: Total()}
	if st.err != nil {
		i.Error = st.err.Error()
	}
	return i
}

// Describe is the limit for a log line or a page: "6.0 GiB (50% of 12.0
// GiB)", or "none".
func Describe() string {
	l := Limit()
	if l == 0 {
		return "none"
	}
	st.Lock()
	of := strings.TrimSpace(st.of)
	st.Unlock()
	if t := Total(); strings.HasSuffix(of, "%") && t > 0 {
		return fmt.Sprintf("%s (%s of %s)", Bytes(l), of, Bytes(t))
	}
	return Bytes(l)
}

// Bytes is n for people: "1.5 GiB", "300 MiB".
func Bytes(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	default:
		return fmt.Sprintf("%d KiB", n>>10)
	}
}

// ToolEnv names the limit the server gives a program it starts: the
// program keeps under it (Room) and its Go runtime collects garbage before
// reaching it.
const ToolEnv = "STUDIO_TOOL_MEMORY_LIMIT"

// Tool is the limit the server gave this program, 0 for none.
func Tool() uint64 {
	n, err := strconv.ParseUint(strings.TrimSpace(os.Getenv(ToolEnv)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// PerExtractJob is about what one document worker holds at most while it
// reads a large PDF: Federal Register issues of 1,000 pages took 0.8 to
// 1.5 GiB each on a cluster's node.
const PerExtractJob = 1 << 30

// Jobs is how many workers of per bytes each fit in share, at least one
// and at most want.
func Jobs(want int, share, per uint64) int {
	if share == 0 || per == 0 {
		return want
	}
	return max(1, min(want, int(share/per)))
}

// envAtStart keeps Env as the deployment gave it: Init overwrites Env with
// the limit in bytes for the programs the server starts.
const envAtStart = "STUDIO_MEMORY_LIMIT_DEPLOYED"

// applyLocked sets the limit from of, from source; st is held.
func applyLocked(of, source string) {
	total := Total()
	l, err := Parse(of, total)
	if err != nil {
		l = 0
	}
	// An amount above what the computer (or its container) has would never
	// be reached: the kernel would stop the Studio first.
	if total > 0 && l > total {
		l = total
	}
	st.limit.Store(l)
	st.of, st.source, st.err = of, source, err
}
