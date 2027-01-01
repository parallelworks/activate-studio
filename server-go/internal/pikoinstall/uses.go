package pikoinstall

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// pw is the ACTIVATE command line too: this Studio's way to clusters and
// its sign-in, and whatever the person runs in a terminal. A removal names
// what stops working, and waits for a second word while a program runs it.

// Proc is one program running a pw.
type Proc struct {
	PID  int
	PPID int
	// Exe is the program it runs; Args its command line.
	Exe  string
	Args []string
}

// Use is a program that runs the pw to remove, said as the person knows it.
type Use struct {
	What string `json:"what"`
	// Studio: this Studio's own (a cluster connection, a copy); a removal
	// waits for the person's second word while one runs.
	Studio bool `json:"studio,omitempty"`
}

// Removal is what a removal of the Studio's pw would take with it: shown
// in the question before anything goes.
type Removal struct {
	// Studio: this Studio reaches clusters and signs in to ACTIVATE through
	// this pw, which stops here until piko is installed again: it is the
	// Studio's pw, and the Studio is signed in to ACTIVATE or has a library
	// on a cluster (ThroughPW).
	Studio bool `json:"studio,omitempty"`
	// Kept is how many endpoints the person added to piko's list
	// themselves: they stay for the next install.
	Kept  int   `json:"kept,omitempty"`
	InUse []Use `json:"inUse,omitempty"`
}

// removal is what removing pw at path would take with it.
func (m *Module) removal(path string) *Removal {
	r := &Removal{InUse: m.inUse(path), Kept: m.keptEndpoints()}
	if m.StudioCLI != nil {
		if cli := m.StudioCLI(); cli != "" && samePath(cli, path) {
			r.Studio = m.ThroughPW == nil || m.ThroughPW()
		}
	}
	return r
}

// samePath: a and b are one path, or lead to one, links followed.
func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, ea := filepath.EvalSymlinks(a)
	rb, eb := filepath.EvalSymlinks(b)
	return ea == nil && eb == nil && ra == rb
}

// inUse is the programs that run pw at path, its daemons left out (a
// removal stops those itself).
func (m *Module) inUse(path string) []Use {
	procs := m.processes()
	studio := map[int]bool{os.Getpid(): true}
	// Descendants of this Studio's process are its own.
	for changed := true; changed; {
		changed = false
		for _, p := range procs {
			if !studio[p.PID] && studio[p.PPID] {
				studio[p.PID], changed = true, true
			}
		}
	}
	var out []Use
	for _, p := range procs {
		if p.PID == os.Getpid() || !samePath(p.Exe, path) || isDaemon(p.Args) {
			continue
		}
		u := Use{What: describe(p.Args, studio[p.PID]), Studio: studio[p.PID]}
		out = append(out, u)
	}
	return out
}

func isDaemon(args []string) bool {
	return strings.Contains(strings.Join(args, " "), " daemon run")
}

// describe says what a pw command is, from its words.
func describe(args []string, studio bool) string {
	words := ""
	if len(args) > 1 {
		words = " " + strings.Join(args[1:], " ")
	}
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	switch {
	case studio && sub == "ssh":
		return "this Studio's connection to a cluster"
	case studio && (strings.Contains(words, " cp ") || strings.Contains(words, " sync") || strings.HasPrefix(sub, "bucket")):
		return "a copy this Studio is making"
	case studio:
		return "a pw command of this Studio's (pw" + clip(words) + ")"
	default:
		return "pw" + clip(words) + ", in a terminal or another program"
	}
}

func clip(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

// processes is the programs running now: from /proc on Linux, from ps on
// macOS; none elsewhere.
func (m *Module) processes() []Proc {
	if m.Processes != nil {
		return m.Processes()
	}
	switch runtime.GOOS {
	case "linux":
		return procProcesses()
	case "darwin":
		return psProcesses()
	}
	return nil
}

func procProcesses() []Proc {
	ents, _ := os.ReadDir("/proc")
	var out []Proc
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join("/proc", e.Name())
		exe, err := os.Readlink(filepath.Join(dir, "exe"))
		if err != nil {
			continue
		}
		exe = strings.TrimSuffix(exe, " (deleted)")
		raw, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		ppid := 0
		if st, err := os.ReadFile(filepath.Join(dir, "stat")); err == nil {
			// pid (comm) state ppid ...: comm may hold spaces, so after the last ')'.
			if i := strings.LastIndexByte(string(st), ')'); i > 0 {
				if f := strings.Fields(string(st)[i+1:]); len(f) > 1 {
					ppid, _ = strconv.Atoi(f[1])
				}
			}
		}
		out = append(out, Proc{PID: pid, PPID: ppid, Exe: exe, Args: args})
	}
	return out
}

func psProcesses() []Proc {
	// comm is the program's full path on macOS; args its command line.
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil
	}
	var procs []Proc
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		exe := strings.Join(f[2:], " ")
		if filepath.Base(exe) != "pw" {
			continue
		}
		p := Proc{PID: pid, PPID: ppid, Exe: exe}
		if a, err := exec.Command("ps", "-o", "args=", "-p", f[0]).Output(); err == nil {
			p.Args = strings.Fields(strings.TrimSpace(string(a)))
		}
		procs = append(procs, p)
	}
	return procs
}

// keptEndpoints is how many entries of piko's own endpoint list
// ($XDG_CONFIG_HOME/pw/inference-servers.json) the Studio did not make.
func (m *Module) keptEndpoints() int {
	base := m.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(m.Home, ".config")
	}
	b, err := os.ReadFile(filepath.Join(base, "pw", "inference-servers.json"))
	if err != nil {
		return 0
	}
	names := map[string]any{}
	if json.Unmarshal(b, &names) != nil {
		return 0
	}
	if n := m.handedName(); n != "" {
		delete(names, n)
	}
	return len(names)
}
