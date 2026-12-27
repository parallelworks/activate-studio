package memlimit

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ServerEnv names the server every program it starts descends from, as
// "<pid>.<start>": a program a server that died left behind still says so,
// and the next server finds it.
const ServerEnv = "STUDIO_SERVER_ID"

func serverID(pid int) string {
	return strconv.Itoa(pid) + "." + strconv.FormatUint(procStart(pid), 10)
}

// aliveID says whether the server id names is still running: its pid
// runs, and started when the id says (procStart).
func aliveID(id string) bool {
	p, s, ok := strings.Cut(id, ".")
	if !ok {
		return false
	}
	pid, err := strconv.Atoi(p)
	if err != nil {
		return false
	}
	start, _ := strconv.ParseUint(s, 10, 64)
	return pid > 0 && procStart(pid) == start
}

// identify gives the server's environment its id, before it starts
// anything.
func identify() { os.Setenv(ServerEnv, serverID(os.Getpid())) }

// Usage is what the Studio held when the Governor last looked.
type Usage struct {
	Studio  uint64            `json:"studio"`
	Server  uint64            `json:"server"`
	ByClass map[string]uint64 `json:"byClass,omitempty"`
	// Low is the computer close to stalling, whoever holds the memory;
	// Yield is that while the Studio holds a good part of its limit, when
	// its own work is to give way.
	Low       bool      `json:"computerLow"`
	Yield     bool      `json:"yield"`
	Pressure  float64   `json:"pressure"`
	Available uint64    `json:"available"`
	At        time.Time `json:"at"`
}

var usage struct {
	sync.Mutex
	u Usage
}

func publish(u Usage) {
	u.At = time.Now()
	usage.Lock()
	usage.u = u
	usage.Unlock()
}

// Used is what the Studio held when the Governor last looked; zero where
// it does not run.
func Used() Usage {
	usage.Lock()
	defer usage.Unlock()
	return usage.u
}

// StopLine is where the Governor starts stopping programs under a limit
// of l: a sixteenth short of it, as it measures every few hundred ms and
// a program can grow meanwhile.
func StopLine(l uint64) uint64 { return l - l/16 }

// BusyMessage is what the server answers work it holds back while Busy.
const BusyMessage = "The Studio is at its memory limit; try again in a moment."

// Stops is the programs the Governor stopped in the last hour, the latest
// first.
func Stops() []Stop {
	reg.Lock()
	out := make([]Stop, 0, len(reg.stops))
	for _, s := range reg.stops {
		if time.Since(s.At) <= time.Hour {
			out = append(out, s)
		}
	}
	reg.Unlock()
	slices.SortFunc(out, func(a, b Stop) int { return b.At.Compare(a.At) })
	return out
}

// Reason is why the program a Handle follows ended, for its person, ""
// when the Governor did not stop it.
func (h *Handle) Reason() string {
	s, ok := h.Stopped()
	if !ok {
		return ""
	}
	return s.Reason()
}

// ReasonFor is why process pid, started after since, ended, "" when the
// Governor did not stop it.
func ReasonFor(pid int, since time.Time) string {
	h := &Handle{since: since, pid: pid}
	return h.Reason()
}

// Reason is the stop for a person.
func (s Stop) Reason() string {
	if s.Low {
		return "Stopped: the computer was running out of memory (" + Bytes(s.RSS) + " held here)."
	}
	return "Stopped for the Studio's memory limit: the Studio held " + Bytes(s.Total) + " of " + Bytes(s.Limit) + ", this " + Bytes(s.RSS) + "."
}

// StoppedError is a program the Governor stopped, as Run returns it.
type StoppedError struct{ Stop Stop }

func (e *StoppedError) Error() string { return e.Stop.Reason() }

// WorkNeed is what Run counts a program as needing before it starts: a
// page render holds tens of MiB.
const WorkNeed = 64 << 20

// MeshNeed is what meshing a 3D model in the server is counted as needing.
const MeshNeed = 256 << 20

// workWait is how long Run waits for room before it answers Busy.
var workWait = 20 * time.Second

// work is the Work Run has started and not seen end, and the memory it
// counted them as needing.
var work struct {
	sync.Mutex
	inFlight int
	// What work in flight was counted as needing, from when it was let in.
	// Once a measure taken settle after that is published, the program's
	// own memory is in it, and its reservation no longer counts.
	held   map[int]reservation
	nextID int
	want   uint64 // what waiting work would have were indexing stopped
}

type reservation struct {
	need uint64
	at   time.Time
}

// settle is how long after work is let in a measure of the Studio is
// taken to hold it.
var settle = time.Second

// reservedLocked is what work in flight was counted as needing and that
// the measure taken at measured does not yet hold. work is locked.
func reservedLocked(measured time.Time) uint64 {
	var n uint64
	for _, r := range work.held {
		if measured.Before(r.at.Add(settle)) {
			n += r.need
		}
	}
	return n
}

// Run runs cmd as Work the Governor may stop, and says so when it did. It
// counts cmd as needing WorkNeed.
func Run(cmd *exec.Cmd) error { return RunNeeding(cmd, WorkNeed) }

// RunNeeding is Run for a program that may hold need bytes. It starts cmd
// only when there is room for it under the limit: what the Studio holds
// and what the programs in flight were counted as needing leave need. It waits for that, and answers Busy
// when the wait runs out, so that many people's renders at once take turns
// instead of all starting past the limit for the Governor to stop.
func RunNeeding(cmd *exec.Cmd, need uint64) error {
	release, ok := Admit(need)
	if !ok {
		return &BusyError{}
	}
	defer release()
	h := Track(Work)
	if err := cmd.Start(); err != nil {
		return err
	}
	h.Started(cmd.Process.Pid)
	err := cmd.Wait()
	if s, ok := h.Stopped(); ok && err != nil {
		return &StoppedError{s}
	}
	return err
}

// Admit waits until there is room under the Governor's stop line for work
// of the server's own that may hold need bytes, and reserves it until
// release: what the Studio holds and what the work in flight was counted
// as needing leave need. Only what fits starts, even with nothing else in
// flight: a page the server cannot draw the viewer draws itself. Room an
// indexing pass holds counts as room, as indexing yields first: while work
// waits for it, the Governor stops indexing (Wanted). It answers false
// when there is no room within the wait.
func Admit(need uint64) (release func(), ok bool) {
	deadline := time.Now().Add(workWait)
	wanting := false
	defer func() {
		if wanting {
			work.Lock()
			work.want -= need
			work.Unlock()
		}
	}()
	for {
		l := Limit()
		if l == 0 {
			return func() {}, true
		}
		line := StopLine(l)
		// What the Governor last measured; a measure older than a few of
		// its passes says nothing, and the work waits on what is in flight
		// alone.
		var held, index uint64
		var at time.Time
		if u := Used(); time.Since(u.At) <= 5*time.Second {
			held, index, at = u.Studio, u.ByClass[Index.String()], u.At
		}
		work.Lock()
		reserved := reservedLocked(at)
		if held+reserved+need <= line {
			work.inFlight++
			if work.held == nil {
				work.held = map[int]reservation{}
			}
			work.nextID++
			id := work.nextID
			work.held[id] = reservation{need, time.Now()}
			work.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					work.Lock()
					work.inFlight--
					delete(work.held, id)
					work.Unlock()
				})
			}, true
		}
		// It would fit were indexing stopped: ask for that.
		if !wanting && held-min(index, held)+reserved+need <= line {
			wanting = true
			work.want += need
		}
		work.Unlock()
		if time.Now().After(deadline) {
			return func() {}, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Wanted is the memory work of the server's own waits for that stopping
// indexing would free.
func Wanted() uint64 {
	work.Lock()
	defer work.Unlock()
	return work.want
}

// RoomForIndex is what the Studio leaves an indexing pass under the stop
// line, counting what indexing itself holds as its own: 0 when the rest of
// the Studio fills it.
func RoomForIndex() uint64 {
	return room(func(u Usage) uint64 { return u.Studio - min(u.ByClass[Index.String()], u.Studio) }, true)
}

// RoomBesideServices is what the server and its long-lived services leave
// an indexing pass under the stop line: the room it has once the work of
// the moment (pages, terminals, tool calls) has ended.
func RoomBesideServices() uint64 {
	return room(func(u Usage) uint64 { return u.Server + u.ByClass[Service.String()] }, false)
}

func room(rest func(Usage) uint64, withReserved bool) uint64 {
	l := Limit()
	if l == 0 {
		return ^uint64(0)
	}
	u := Used()
	if time.Since(u.At) > 5*time.Second {
		return ^uint64(0)
	}
	r := rest(u)
	if withReserved {
		work.Lock()
		r += reservedLocked(u.At)
		work.Unlock()
	}
	if line := StopLine(l); r < line {
		return line - r
	}
	return 0
}

// IsMemory is whether err is work the memory limit held back (BusyError)
// or stopped (StoppedError): a 503, try again, to whoever asked.
func IsMemory(err error) bool {
	var stopped *StoppedError
	var busy *BusyError
	return errors.As(err, &stopped) || errors.As(err, &busy)
}

// BusyError is work held back while the Studio is at its limit.
type BusyError struct{}

func (*BusyError) Error() string { return BusyMessage }
