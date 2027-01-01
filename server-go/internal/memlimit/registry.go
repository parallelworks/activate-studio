package memlimit

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Class is what a program the server started is to the Studio, which
// decides which the Governor stops first.
type Class int

const (
	// Index is an indexing program (extract, embed): the index runs it
	// again with fewer workers, so it is stopped first.
	Index Class = iota
	// Work is anything that ends with its task or its person: a page
	// being drawn, a transfer, a tool call, a terminal, pw code's agents.
	// It fails and is asked for again.
	Work
	// Service is a long-lived helper the Studio relies on (the query
	// embedder, voice, Node, an endpoint): stopped only when nothing
	// else is left to stop.
	Service
	// Host is a service that runs other people's work below it: pw
	// code's daemon, whose agents start builds and tools. The daemon
	// itself is a Service; each program below it is Work, stopped on its
	// own, so a runaway build does not take every session with it.
	Host
)

// ClassEnv names the class a program the server starts carries in its
// environment, as "<class>:<server id>.<n>:<program>" ("service:4021.88123.3:node").
// The programs it starts inherit it, so it says what the process it was
// given to is and nothing about them (tagOwner): for this server's own
// programs, that is the process it marked once started (Mark), and for
// those a server that died left behind, whose marks went with it, the
// first started of those running that program.
const ClassEnv = "STUDIO_MEMLIMIT_CLASS"

var tags atomic.Int64

// Prepare gives cmd, not yet started, the environment that says what it
// is (ClassEnv). Mark it with its pid once started.
func Prepare(cmd *exec.Cmd, c Class) {
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	tag := ownID() + "." + strconv.FormatInt(tags.Add(1), 10)
	cmd.Env = append(cmd.Env, ClassEnv+"="+c.String()+":"+tag+":"+filepath.Base(cmd.Path))
	reg.Lock()
	reg.prepared[tag] = time.Now()
	reg.Unlock()
}

var own struct {
	once sync.Once
	id   string
}

// ownID is this server's id, as ServerEnv has it.
func ownID() string {
	own.once.Do(func() { own.id = serverID(os.Getpid()) })
	return own.id
}

// ownTag is whether tag is one this server gave.
func ownTag(tag string) bool {
	return strings.HasPrefix(tag, ownID()+".")
}

// splitTag is a ClassEnv value's class, tag and program.
func splitTag(v string) (Class, string, string, bool) {
	name, rest, ok := strings.Cut(v, ":")
	tag, prog, _ := strings.Cut(rest, ":")
	if !ok || tag == "" {
		return Work, "", "", false
	}
	c, ok := classNamed(name)
	return c, tag, prog, ok
}

// runs is whether p runs prog, as its arguments say.
func runs(p Proc, prog string) bool {
	if prog == "" {
		return true
	}
	args := cachedCmdline(p)
	return len(args) > 0 && filepath.Base(args[0]) == prog
}

func classNamed(s string) (Class, bool) {
	for _, c := range []Class{Index, Work, Service, Host} {
		if c.String() == s {
			return c, true
		}
	}
	return Work, false
}

func (c Class) String() string {
	switch c {
	case Index:
		return "indexing"
	case Service:
		return "service"
	case Host:
		return "host"
	}
	return "work"
}

// Stop is a program the Governor stopped.
type Stop struct {
	PID   int    `json:"pid"`
	Name  string `json:"name"`
	Class Class  `json:"class"`
	RSS   uint64 `json:"rss"`   // the program's, with everything below it
	Total uint64 `json:"total"` // the Studio's, the program included
	Limit uint64 `json:"limit"`
	// Low is set when the computer, not the Studio, was out of memory.
	Low bool `json:"computerLow"`
	// Cause is why: CauseLimit, CauseRoom or CauseComputer.
	Cause string `json:"cause"`
	// Work is what work of the moment (pages, terminals, tool calls) held
	// then: without it, was the Studio under its line (Passing)?
	Work uint64    `json:"work"`
	At   time.Time `json:"at"`
}

// Passing is whether s was for memory work of the moment held, or for the
// computer, not for the size of what it stopped and what lasts beside it:
// without that work the Studio would have been under its stop line. What
// it stopped waits for the room, and is not to blame.
func (s Stop) Passing() bool {
	return s.Cause != CauseLimit || s.Total-min(s.Work, s.Total) <= StopLine(s.Limit)
}

// Why a program was stopped. Only CauseLimit is about the program's own
// size; the others ask it to wait and go on.
const (
	CauseLimit    = "limit"    // the Studio at its stop line
	CauseRoom     = "room"     // to make room for work waiting to start
	CauseComputer = "computer" // the computer running out of memory
)

// MarshalText is the class's name, for a page.
func (c Class) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

type mark struct {
	c Class
	// start is the process's start time (Proc.Start), so a later process
	// with the same id does not take its mark; 0 where it was not read.
	start uint64
	at    time.Time
}

var reg = struct {
	sync.Mutex
	class map[int]mark
	stops map[int]Stop
	env   map[procKey]string // ClassEnv read from a process's environment
	cmd   map[procKey][]string
	// owner is, for each ClassEnv tag, the process it was given to: the
	// first started of those carrying it when one was first seen. It stays
	// after that process ends, so a program it left does not take its
	// class; seen is when a process carrying the tag was last seen.
	owner    map[string]procKey
	seen     map[string]time.Time
	prepared map[string]time.Time // this server's tags not yet marked
}{class: map[int]mark{}, stops: map[int]Stop{}, env: map[procKey]string{}, cmd: map[procKey][]string{}, owner: map[string]procKey{}, seen: map[string]time.Time{}, prepared: map[string]time.Time{}}

// noteTags records, among procs, the owner of each ClassEnv tag not yet
// owned: the one that started first.
func noteTags(procs []Proc) {
	first := map[string]Proc{}
	now := time.Now()
	reg.Lock()
	for _, p := range procs {
		v, ok := reg.env[procKey{p.PID, p.Start}]
		if !ok {
			continue
		}
		if _, tag, _, ok := splitTag(v); ok {
			reg.seen[tag] = now
		}
	}
	reg.Unlock()
	for _, p := range procs {
		_, tag, prog, ok := splitTag(envClass(p))
		// This server's own tags are owned by what it marked.
		if !ok || ownTag(tag) || !runs(p, prog) {
			continue
		}
		if q, ok := first[tag]; !ok || p.Start < q.Start || p.Start == q.Start && p.PID < q.PID {
			first[tag] = p
		}
	}
	reg.Lock()
	defer reg.Unlock()
	for tag, p := range first {
		reg.seen[tag] = now
		if _, ok := reg.owner[tag]; !ok {
			reg.owner[tag] = procKey{p.PID, p.Start}
		}
	}
}

// tagOwner is the class in p's environment and whether p is the process
// it was given to (ClassEnv).
func tagOwner(p Proc) (Class, bool) {
	c, tag, prog, ok := splitTag(envClass(p))
	if !ok {
		return Work, false
	}
	reg.Lock()
	o, known := reg.owner[tag]
	at, prepared := reg.prepared[tag]
	reg.Unlock()
	if known {
		return c, o == procKey{p.PID, p.Start}
	}
	if ownTag(tag) {
		// Started, not yet marked: the program itself, for the moment
		// between the two.
		return c, prepared && time.Since(at) < 10*time.Second && runs(p, prog)
	}
	// A leftover outside a pass, before noteTags saw it: taken as given
	// when it runs the program.
	return c, runs(p, prog)
}

// hostRe is a piko daemon's command line, started as pw piko or as pw code.
// A running one has written its own, with its version, as one argument:
// "/usr/bin/pw code[v8.3.0] daemon run --context mine".
var hostRe = regexp.MustCompile(`^(?:.*[/\\])?pw(?:\.exe)?(?: .*)? (?:code|piko)(?:\[[^\]]*\])?(?: .*)? daemon(?: |$)`)

// isHost says whether p is piko's daemon, wherever it was started from:
// the Studio's, or the person's from a terminal of the Studio.
func isHost(p Proc) bool {
	return hostRe.MatchString(strings.Join(cachedCmdline(p), " "))
}

func cachedCmdline(p Proc) []string {
	k := procKey{p.PID, p.Start}
	reg.Lock()
	v, ok := reg.cmd[k]
	reg.Unlock()
	if ok {
		return v
	}
	v = cmdline(p.PID)
	reg.Lock()
	reg.cmd[k] = v
	reg.Unlock()
	return v
}

// procKey is one process: its id with its start time.
type procKey struct {
	pid   int
	start uint64
}

// Mark says what the program the server just started as process pid is.
// A program neither marked nor Prepared is Work, or what its command line
// says for this binary's subcommands and pw code's daemon. The mark goes
// when the process does.
func Mark(pid int, c Class) {
	if pid <= 0 {
		return
	}
	m := mark{c: c, start: procStart(pid), at: time.Now()}
	reg.Lock()
	reg.class[pid] = m
	reg.Unlock()
	// The process its tag was given to, so the programs it starts are not.
	if _, tag, _, ok := splitTag(environ(pid)[ClassEnv]); ok && ownTag(tag) {
		reg.Lock()
		reg.owner[tag] = procKey{pid, m.start}
		reg.seen[tag] = m.at
		delete(reg.prepared, tag)
		reg.Unlock()
	}
}

// Handle follows one program for its owner: whether the Governor stopped
// it.
type Handle struct {
	since time.Time
	pid   int
}

// Track starts following a program of class c that is about to start;
// Started gives its process.
func Track(c Class) *Handle { return &Handle{since: time.Now(), pid: -int(c) - 1} }

// Started records the process the program runs as.
func (h *Handle) Started(pid int) {
	c := Class(-h.pid - 1)
	h.pid = pid
	Mark(pid, c)
}

// Stopped reports whether the Governor stopped the program, and how.
func (h *Handle) Stopped() (Stop, bool) {
	if h == nil || h.pid <= 0 {
		return Stop{}, false
	}
	reg.Lock()
	defer reg.Unlock()
	s, ok := reg.stops[h.pid]
	// A stop of an earlier process that had the same id is not this one's.
	return s, ok && !s.At.Before(h.since)
}

func noteStop(s Stop) {
	reg.Lock()
	defer reg.Unlock()
	for pid, old := range reg.stops {
		if time.Since(old.At) > time.Hour {
			delete(reg.stops, pid)
		}
	}
	reg.stops[s.PID] = s
}

// classOf is what the server's child p is: its mark, then what its
// command line says, then the class its environment carries.
func classOf(p Proc) Class {
	reg.Lock()
	m, ok := reg.class[p.PID]
	reg.Unlock()
	if ok && (m.start == 0 || p.Start == 0 || m.start == p.Start) {
		return m.c
	}
	args := cachedCmdline(p)
	if len(args) >= 2 && filepath.Base(args[0]) == "studio-server" {
		switch args[1] {
		case "extract", "embed":
			return Index
		case "embed-query":
			return Service
		}
	}
	if isHost(p) {
		return Host
	}
	// Last: only the process the server gave its class to has it, not the
	// programs it started, which carry it too (a build pw code's bridge
	// left running is not the bridge).
	if c, ok := tagOwner(p); ok && c != Host {
		return c
	}
	return Work
}

// shownName is what to call process pid where a person reads it: the
// server's own subcommands by their name ("studio-server extract"), as its
// process name alone says which of them it is only cut at 15 characters.
func shownName(pid int, name string) string {
	args := cmdline(pid)
	if len(args) >= 2 && strings.HasPrefix(filepath.Base(args[0]), "studio-server") && !strings.HasPrefix(args[1], "-") {
		return "studio-server " + args[1]
	}
	return name
}

// envClass is the ClassEnv p's environment holds, read once per process.
func envClass(p Proc) string {
	k := procKey{p.PID, p.Start}
	reg.Lock()
	v, ok := reg.env[k]
	reg.Unlock()
	if ok {
		return v
	}
	v = environ(p.PID)[ClassEnv]
	reg.Lock()
	reg.env[k] = v
	reg.Unlock()
	return v
}

// forget drops the marks of processes gone by the time of a snapshot taken
// at since: a mark made after it is of a process the snapshot could not
// have seen, and stays.
func forget(alive map[int]bool, since time.Time) {
	reg.Lock()
	defer reg.Unlock()
	for pid, m := range reg.class {
		if !alive[pid] && m.at.Before(since) {
			delete(reg.class, pid)
		}
	}
	for k := range reg.env {
		if !alive[k.pid] {
			delete(reg.env, k)
		}
	}
	for k := range reg.cmd {
		if !alive[k.pid] {
			delete(reg.cmd, k)
		}
	}
	for tag, at := range reg.seen {
		if time.Since(at) > time.Minute {
			delete(reg.seen, tag)
			delete(reg.owner, tag)
		}
	}
	for tag, at := range reg.prepared {
		if time.Since(at) > time.Minute {
			delete(reg.prepared, tag)
		}
	}
}
