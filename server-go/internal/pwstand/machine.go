//go:build !windows

package pwstand

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// The pw CLI on a machine of the bed, as a person runs it there (in a
// terminal, or in the login pw ssh gives the Studio): its sign-in, its pw
// code daemon and its pw code MCP servers. The words are the CLI's own,
// seen with v7.141.1:
//
//   - with no sign-in, pw auth whoami and pw auth token --print say
//     "no context configured; use 'pw auth' to authenticate" (exit 1);
//   - a sign-in the platform refuses makes whoami say the Expired line, and
//     token --print still prints the token (exit 0);
//   - pw code daemon proxy with no daemon running says why and to try
//     --ensure (exit 1); status and stop say "Daemon is not running".
//
// The platform's address is the one in the sign-in, as for the CLI; with
// none, pw code's daemon has none either.

// NoContext is the CLI's words with no sign-in.
const NoContext = "no context configured; use 'pw auth' to authenticate"

// Machine runs pw as a person on a machine, with their environment.
type Machine struct {
	Getenv func(string) string
	In     io.Reader
	Out    io.Writer
	Err    io.Writer
}

// NewMachine is a Machine with the process's own environment and files.
func NewMachine() *Machine {
	return &Machine{Getenv: os.Getenv, In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
}

func (m *Machine) fail(msg string) int {
	fmt.Fprintln(m.Err, logLine(msg))
	return 1
}

// Run is pw with args, on this machine.
func (m *Machine) Run(args []string) int {
	for len(args) >= 2 && (args[0] == "--context" || args[0] == "--platform-host") {
		args = args[2:]
	}
	a := strings.Join(args, " ")
	switch {
	case len(args) == 0:
		return m.fail("no command")
	case args[0] == "version" || a == "--version":
		fmt.Fprintln(m.Out, "Version: v0.0.0-stand")
		return 0
	case strings.HasPrefix(a, "auth whoami"):
		return m.whoami()
	case strings.HasPrefix(a, "auth token"):
		id := ReadIdentity(m.Getenv)
		if id == nil {
			return m.fail(NoContext)
		}
		fmt.Fprintln(m.Out, id.Secret())
		return 0
	case strings.HasPrefix(a, "auth logout"):
		os.Remove(CredentialsFile(m.Getenv))
		fmt.Fprintln(m.Out, "Signed out")
		return 0
	case args[0] == "auth" && strings.Contains(a, "--with-api-key"):
		return m.withKey()
	case a == "code daemon status" || a == "piko daemon status":
		return m.status()
	case a == "code daemon stop" || a == "piko daemon stop":
		return m.stop()
	case args[0] == "context":
		return m.contexts()
	case strings.HasPrefix(a, "code daemon start"):
		pid, started, err := m.ensure()
		if err != nil {
			return m.fail(err.Error())
		}
		if started {
			fmt.Fprintf(m.Out, "Daemon started (pid %d)\n", pid)
		} else {
			fmt.Fprintf(m.Out, "Daemon already running (pid %d)\n", pid)
		}
		return 0
	case strings.HasPrefix(a, "code daemon proxy"):
		return m.proxy(strings.Contains(a, "--ensure"))
	case len(args) >= 3 && args[0] == "code" && args[1] == "mcp":
		return m.mcp(args[2], args[3:])
	}
	return m.fail(fmt.Sprintf("unknown command %q for \"pw\"", args[0]))
}

// contexts is pw context ls -o json: the one sign-in there may be.
func (m *Machine) contexts() int {
	list := []any{}
	if id := ReadIdentity(m.Getenv); id != nil {
		list = append(list, map[string]any{"name": "stand", "server": id.Server, "isCurrent": true})
	}
	b, _ := json.Marshal(list)
	fmt.Fprintln(m.Out, string(b))
	return 0
}

func (m *Machine) whoami() int {
	id := ReadIdentity(m.Getenv)
	if id == nil {
		return m.fail(NoContext)
	}
	who, err := askWhoami(id)
	if err != nil {
		return m.fail(err.Error())
	}
	fmt.Fprintln(m.Out, who)
	return 0
}

// askWhoami asks the platform in a sign-in who it is.
func askWhoami(id *Identity) (string, error) {
	req, err := http.NewRequest(http.MethodGet, id.Server+"/api/auth/whoami", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+id.Secret())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("%s", Expired)
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the platform answered %d", res.StatusCode)
	}
	var s string
	if json.Unmarshal(b, &s) != nil {
		s = strings.TrimSpace(string(b))
	}
	return strings.TrimPrefix(s, "user:"), nil
}

// withKey is pw auth --with-api-key: the key on stdin, the platform from
// PWSTAND_PLATFORM_URL (the bed's), checked before it is kept.
func (m *Machine) withKey() int {
	line, _ := bufio.NewReader(m.In).ReadString('\n')
	key := strings.TrimSpace(line)
	if key == "" {
		return m.fail("no API key given")
	}
	id := Identity{Server: m.Getenv("PWSTAND_PLATFORM_URL"), APIKey: key}
	who, err := askWhoami(&id)
	if err != nil {
		return m.fail(err.Error())
	}
	if err := WriteIdentity(m.Getenv, "stand", id); err != nil {
		return m.fail(err.Error())
	}
	fmt.Fprintf(m.Out, "Authenticated as %s\n", who)
	return 0
}

/* ---- the daemon ---- */

// StateDir is ~/.local/state/pw, or $XDG_STATE_HOME/pw.
func StateDir(getenv func(string) string) string {
	if d := getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "pw")
	}
	return filepath.Join(getenv("HOME"), ".local", "state", "pw")
}

func hostName() string {
	h, _ := os.Hostname()
	if h == "" {
		h = "localhost"
	}
	return h
}

// DaemonSocket is the daemon's socket for an environment.
func DaemonSocket(getenv func(string) string) string {
	return filepath.Join(StateDir(getenv), "code-"+pwcode.HostKey()+".sock")
}

func daemonPidFile(getenv func(string) string) string {
	return filepath.Join(StateDir(getenv), "code-"+pwcode.HostKey()+".pid")
}

func (m *Machine) running() (int, bool) {
	c, err := net.DialTimeout("unix", DaemonSocket(m.Getenv), time.Second)
	if err != nil {
		return 0, false
	}
	c.Close()
	b, _ := os.ReadFile(daemonPidFile(m.Getenv))
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid, true
}

// ensure starts the daemon unless one is running: the pid, and whether it
// was started now.
func (m *Machine) ensure() (int, bool, error) {
	if pid, ok := m.running(); ok {
		return pid, false, nil
	}
	dir := StateDir(m.Getenv)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, false, err
	}
	self, err := os.Executable()
	if err != nil {
		return 0, false, err
	}
	logf, err := os.OpenFile(filepath.Join(dir, "code-daemon-"+pwcode.HostKey()+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, false, err
	}
	defer logf.Close()
	cmd := exec.Command(self, "code-daemon")
	cmd.Env = os.Environ()
	if m.Getenv("HOME") != os.Getenv("HOME") {
		cmd.Env = append(cmd.Env, "HOME="+m.Getenv("HOME"))
	}
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, false, err
	}
	pid := cmd.Process.Pid
	cmd.Process.Release()
	for range 100 {
		if _, ok := m.running(); ok {
			return pid, true, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0, false, fmt.Errorf("the daemon did not start")
}

func (m *Machine) status() int {
	pid, ok := m.running()
	if !ok {
		fmt.Fprintln(m.Out, "Daemon is not running")
		return 0
	}
	n := 0
	if c, err := net.Dial("unix", DaemonSocket(m.Getenv)); err == nil {
		fmt.Fprint(c, "GET /v1/status HTTP/1.1\r\nHost: d\r\nConnection: close\r\n\r\n")
		if res, err := http.ReadResponse(bufio.NewReader(c), nil); err == nil {
			var st struct {
				Sessions int `json:"sessions"`
			}
			json.NewDecoder(res.Body).Decode(&st)
			n = st.Sessions
		}
		c.Close()
	}
	fmt.Fprintf(m.Out, "Daemon running: pid %d, version v0.0.0-stand, protocol v2, %d live session(s)\n", pid, n)
	return 0
}

func (m *Machine) stop() int {
	pid, ok := m.running()
	if !ok {
		fmt.Fprintln(m.Out, "Daemon is not running")
		return 0
	}
	if pid > 0 {
		syscall.Kill(pid, syscall.SIGTERM)
	}
	for range 100 {
		if _, ok := m.running(); !ok {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	fmt.Fprintln(m.Out, "Daemon stopped")
	return 0
}

// proxy bridges stdin and stdout to the daemon's socket, as pw ssh … pw
// code daemon proxy does for the Studio.
func (m *Machine) proxy(ensure bool) int {
	if ensure {
		if _, _, err := m.ensure(); err != nil {
			return m.fail(err.Error())
		}
	}
	sock := DaemonSocket(m.Getenv)
	c, err := net.Dial("unix", sock)
	if err != nil {
		return m.fail(fmt.Sprintf("dial daemon socket: dial unix %s: connect: no such file or directory (is the daemon running? try --ensure)", sock))
	}
	defer c.Close()
	go func() {
		io.Copy(c, m.In)
		c.(*net.UnixConn).CloseWrite()
	}()
	io.Copy(m.Out, c)
	return 0
}

/* ---- pw code mcp ---- */

// MCPFile holds the person's pw code MCP servers (user scope), by name.
func MCPFile(getenv func(string) string) string {
	return filepath.Join(getenv("HOME"), ".config", "pw", "code-mcp.json")
}

// ReadMCP is the person's MCP servers: name to its config.
func ReadMCP(getenv func(string) string) map[string]map[string]any {
	out := map[string]map[string]any{}
	b, err := os.ReadFile(MCPFile(getenv))
	if err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

func (m *Machine) mcp(verb string, a []string) int {
	var pos, rest []string
	for i := 0; i < len(a); i++ {
		switch a[i] {
		case "--scope", "-o", "--transport", "--header":
			i++
		case "--force":
		case "--":
			rest = a[i+1:]
			i = len(a)
		default:
			pos = append(pos, a[i])
		}
	}
	all := ReadMCP(m.Getenv)
	save := func() int {
		f := MCPFile(m.Getenv)
		os.MkdirAll(filepath.Dir(f), 0o700)
		b, _ := json.MarshalIndent(all, "", "  ")
		if err := os.WriteFile(f, b, 0o600); err != nil {
			return m.fail(err.Error())
		}
		return 0
	}
	if verb == "list" {
		if len(all) == 0 {
			fmt.Fprintln(m.Out, "No MCP servers configured. Add one with: pw code mcp add")
			return 0
		}
		names := make([]string, 0, len(all))
		for n := range all {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintln(m.Out, n)
		}
		return 0
	}
	if len(pos) == 0 {
		return m.fail("requires a server name")
	}
	name := pos[0]
	switch verb {
	case "get":
		c, ok := all[name]
		if !ok {
			return m.fail("no MCP server named " + name)
		}
		b, _ := json.Marshal(map[string]any{"name": name, "scope": "user", "config": c})
		fmt.Fprintln(m.Out, string(b))
		return 0
	case "add":
		c := map[string]any{"type": "stdio"}
		if len(rest) > 0 {
			c["command"], c["args"] = rest[0], rest[1:]
		} else if len(pos) > 1 {
			c["type"], c["url"] = "http", pos[1]
		}
		all[name] = c
		if code := save(); code != 0 {
			return code
		}
		fmt.Fprintln(m.Out, "Added MCP server "+name)
		return 0
	case "remove":
		if _, ok := all[name]; !ok {
			return m.fail("no MCP server named " + name)
		}
		delete(all, name)
		if code := save(); code != 0 {
			return code
		}
		fmt.Fprintln(m.Out, "Removed MCP server "+name)
		return 0
	}
	return m.fail("unknown command " + verb)
}
