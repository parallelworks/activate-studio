package pwcode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Which ACTIVATE platform a pw code daemon runs on. A machine has one
// daemon per person, whose platform is set by how it was started: the one
// a person's own `pw code` started runs on their pw CLI's context, which
// may not be the Studio's platform. A session there, with the person's
// words, files and tool output, is the daemon's platform's from the moment
// it is made, so before the Studio sends a daemon anything it confirms,
// on the connection it sends over, that the daemon is on the Studio's own
// platform, and otherwise sends nothing. A daemon that cannot be told is
// taken as one on another platform.

// PlatformError is a daemon the Studio does not use, since it runs on
// another ACTIVATE platform, or does not say which.
type PlatformError struct {
	// Site is the machine, "" for the Studio's own.
	Site string
	// Daemon is the host of the daemon's platform, "" where it is not
	// known; Studio the host of the Studio's.
	Daemon, Studio string
	// Elsewhere: pw on Site is not signed in to the Studio's platform, so
	// the Studio cannot start pw code there on it.
	Elsewhere bool
	// unread: the daemon's process could not be read just now.
	unread bool
}

func (e *PlatformError) Error() string {
	where := "this computer"
	if e.Site != "" {
		where = remote.ShortName(e.Site)
	}
	studio := e.Studio
	if studio == "" {
		studio = "no ACTIVATE platform it knows"
	}
	if e.Elsewhere {
		return "pw on " + where + " is signed in to " + e.Daemon + "; this Studio uses " + studio + ". Run pw auth " + e.Studio + " there."
	}
	if e.Daemon == "" {
		return "piko on " + where + " does not say which ACTIVATE platform it runs on; this Studio uses " + studio + "."
	}
	return "piko on " + where + " runs on " + e.Daemon + "; this Studio uses " + studio + "."
}

// Unwrap gives the routes the status and the words to answer with.
func (e *PlatformError) Unwrap() error { return apierr.New(http.StatusConflict, "%s", e.Error()) }

// JSON is the error as a page is given it.
func (e *PlatformError) JSON() *jsonv.Object {
	var daemon any
	if e.Daemon != "" {
		daemon = e.Daemon
	}
	return jsonv.NewObject("site", e.Site, "daemon", daemon, "studio", e.Studio, "elsewhere", e.Elsewhere)
}

// OnAnotherPlatform is the PlatformError in err, or nil.
func OnAnotherPlatform(err error) *PlatformError {
	var pe *PlatformError
	if errors.As(err, &pe) {
		return pe
	}
	return nil
}

var platformCheckOff atomic.Bool

// TestPlatformCheck turns the check off or on in a package's tests, whose
// stand-in daemons have no process to read. It panics outside a test.
func TestPlatformCheck(on bool) {
	if !testing.Testing() {
		panic("pwcode: TestPlatformCheck outside a test")
	}
	platformCheckOff.Store(!on)
}

func (s *Service) checksPlatform() bool { return s.checkPlatform || !platformCheckOff.Load() }

// openRoute is a request that carries nothing of the person's: what the
// check itself asks, and the stop of a daemon on another platform.
func openRoute(path string) bool { return path == "/v1/status" || path == "/v1/shutdown" }

// daemonAt is where a daemon is: "" for this host's, else a machine
// reached with a viewer's key.
type daemonAt struct {
	resource, key string
	// own is the Studio's own on this host (owndaemon.go), endpoint its
	// endpoint daemon (endpointdaemon.go).
	own, endpoint bool
}

func (a daemonAt) id() string {
	if a.endpoint {
		return "endpoint"
	}
	if a.own {
		return "own"
	}
	if a.resource == "" {
		return "local"
	}
	return remote.KeyID(a.key) + "|" + a.resource
}

// platformChecks is what was learned of each daemon.
type platformChecks struct {
	mu   sync.Mutex
	seen map[string]*platformSeen
}

type platformSeen struct {
	mu    sync.Mutex
	pid   int
	host  string
	until time.Time
	// unread is whether the pid's process could not be read, and lost the
	// connection for it that was dropped, if that is why.
	unread bool
	lost   *pwssh.DroppedError
	// wrong is the daemon's last refusal, for a list that asks nothing.
	wrong   *PlatformError
	wrongAt time.Time
}

func (c *platformChecks) at(id string) *platformSeen {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]*platformSeen{}
	}
	v := c.seen[id]
	if v == nil {
		v = &platformSeen{}
		c.seen[id] = v
	}
	return v
}

// How long the answer for a pid is kept. One its command line fixes cannot
// change while it runs; one read from the CLI's current context can, and is
// kept as long on another machine, where reading it takes a pw ssh.
const (
	fixedKeep      = time.Minute
	currentKeep    = 5 * time.Second
	unknownKeepFor = 10 * time.Second
	// connKeep is how long a kept connection goes without being asked.
	connKeep = 15 * time.Second
)

// allowed refuses a daemon with status st that is not on the Studio's
// platform.
func (s *Service) allowed(ctx context.Context, at daemonAt, st *jsonv.Object) error {
	if !s.checksPlatform() {
		return nil
	}
	studio := s.p.StudioHost()
	seen := s.platforms.at(at.id())
	seen.mu.Lock()
	defer seen.mu.Unlock()
	seen.unread, seen.lost = false, nil
	host := platform.NormalPlatformHost(jsonv.Str(jsonv.Path(st, "platformHost")))
	if host == "" && at.own {
		host = s.ownKeyHost(st)
	}
	if host == "" {
		host = s.daemonHost(ctx, at, st, seen)
		// Its status names its platform only where that serves a newer pw.
		if of := platform.NormalPlatformHost(jsonv.Str(jsonv.Path(st, "update", "host"))); host != "" && of != "" {
			host = of
		}
	}
	if host != "" && host == studio {
		seen.wrong = nil
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if seen.lost != nil {
		return droppedError(seen.lost)
	}
	seen.wrong, seen.wrongAt = &PlatformError{Site: at.resource, Daemon: host, Studio: studio, unread: seen.unread}, time.Now()
	return seen.wrong
}

// CheckPlatform is the check on c's daemon with status st; a client that
// is not a daemon of its own (the platform's relay) is not checked here.
func (s *Service) CheckPlatform(ctx context.Context, c Client, st *jsonv.Object) error {
	switch c := c.(type) {
	case *localClient:
		if c.at == endpoints {
			return s.allowedEndpoint(ctx, st)
		}
		return s.allowed(ctx, daemonAt{own: c.at == studios}, st)
	case *remoteClient:
		return s.allowed(ctx, daemonAt{resource: c.resource, key: c.key}, st)
	}
	return nil
}

// CheckMachine is the check on the viewer's daemon on resource, for what
// the platform's relay is about to take to it: the relay reaches whichever
// daemon runs there. One that is not running is started, on the Studio's
// platform, before the relay would have it started on another.
func (s *Service) CheckMachine(ctx context.Context, resource, key string) error {
	if !s.checksPlatform() {
		return nil
	}
	c := s.Remote(resource, key)
	v, err := c.Call(ctx, http.MethodGet, "/v1/status", nil, 0)
	if err != nil {
		return err
	}
	return s.CheckPlatform(ctx, c, jsonv.Obj(v))
}

// LastRefused is the refusal c's daemon met in the last minute, or nil;
// nothing is asked of it.
func (s *Service) LastRefused(c Client) *PlatformError {
	at := daemonAt{}
	if r, ok := c.(*remoteClient); ok {
		at = daemonAt{resource: r.resource, key: r.key}
	}
	seen := s.platforms.at(at.id())
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if seen.wrong == nil || time.Since(seen.wrongAt) > time.Minute {
		return nil
	}
	return seen.wrong
}

// ForgetRefused drops LastRefused's answer for c's daemon.
func (s *Service) ForgetRefused(c Client) {
	at := daemonAt{}
	if r, ok := c.(*remoteClient); ok {
		at = daemonAt{resource: r.resource, key: r.key}
	}
	seen := s.platforms.at(at.id())
	seen.mu.Lock()
	defer seen.mu.Unlock()
	seen.wrong = nil
}

// daemonHost is the platform host of the daemon whose status does not name
// one, read from its process; "" where that does not tell.
func (s *Service) daemonHost(ctx context.Context, at daemonAt, st *jsonv.Object, seen *platformSeen) string {
	n, _ := jsonv.Num(jsonv.Path(st, "pid"))
	pid := int(n)
	if pid <= 1 {
		return ""
	}
	if seen.pid == pid && time.Now().Before(seen.until) {
		return seen.host
	}
	out, err := s.readProcess(ctx, at, pid)
	f := parseProcess(out)
	// A cluster with several login nodes may have answered from another.
	for node, n := jsonv.Str(jsonv.Path(st, "hostname")), 1; err == nil && f.elsewhere(node) && n < nodeTries && ctx.Err() == nil; n++ {
		out, err = s.readProcess(ctx, at, pid)
		f = parseProcess(out)
	}
	if err != nil {
		seen.pid, seen.unread, seen.lost = 0, true, pwssh.Of(err)
		s.logUnknown(at, "its process could not be read: "+err.Error())
		return ""
	}
	if at.resource == "" {
		if f.file == "" {
			f.file = s.p.CredentialsFile()
		}
		f.contexts, f.current = platform.ContextServers(f.file)
	}
	host, fixed := f.platformHost()
	seen.pid, seen.host = pid, host
	switch {
	case host == "":
		s.logUnknown(at, f.unknown(jsonv.Str(jsonv.Path(st, "hostname"))))
		seen.until = time.Now().Add(unknownKeepFor)
	case fixed || at.resource != "":
		seen.until = time.Now().Add(fixedKeep)
	default:
		seen.until = time.Now().Add(currentKeep)
	}
	return host
}

// processScript prints what says which platform the pw code daemon with
// that pid runs on: its command line, the few variables of its environment
// that pick a platform (of a credential, only the part that names its
// platform), when it started, and when the pw CLI's credentials file it
// reads last changed, after a mark that tells its lines from what the
// person's shell says as it starts. pw that names its version in its command
// line writes it over its environment, so for such a daemon the variables are
// the person's login's, which is where it most likely had them from.
const processScript = `p=%d
echo
echo pw-code-process
printf "node %%s\n" "$(uname -n)"
if [ -r /proc/$p/cmdline ]; then
printf "uid %%s\n" "$(stat -c %%u /proc/$p 2>/dev/null)"
printf "args %%s\n" "$(tr "\000" " " </proc/$p/cmdline)"
printf "stat %%s\n" "$(cat /proc/$p/stat)"
grep "^btime " /proc/stat
printf "tck %%s\n" "$(getconf CLK_TCK 2>/dev/null)"
e=$(tr "\000" "\n" </proc/$p/environ 2>/dev/null)
else
printf "uid %%s\n" "$(ps -o uid= -p $p)"
printf "etime %%s\n" "$(ps -o etime= -p $p)"
printf "args %%s\n" "$(ps -ww -o args= -p $p)"
e=$(ps -Eww -o command= -p $p 2>/dev/null | tr " " "\n")
fi
printf "me %%s\n" "$(id -u)"
printf "now %%s\n" "$(date +%%s)"
g() { printf "%%s\n" "$e" | sed -n "s/^$1=//p" | head -n 1; }
h=$(g HOME); d=$(g PW_CREDENTIALS_DIR); x=$(g XDG_CONFIG_HOME)
if [ -n "$h" ]; then echo "env yes"; else e=$(env); h=$HOME; d=$PW_CREDENTIALS_DIR; x=$XDG_CONFIG_HOME; fi
printf "PW_CONTEXT %%s\n" "$(g PW_CONTEXT)"
printf "PW_PLATFORM_HOST %%s\n" "$(g PW_PLATFORM_HOST)"
k=$(g PW_API_KEY)
if [ -n "$k" ]; then
n=$(printf "%%s\n" "$k" | sed -n "s/^\([a-z]*_[A-Za-z0-9+=_-]*\)\..*/\1/p")
printf "PW_API_KEY %%s\n" "${n:-set}"
fi
if [ -n "$d" ]; then f=$d/.credentials; [ -e "$f" ] || f=$d/credentials; else f=${x:-$h/.config}/pw/credentials; [ -e "$f" ] || f=$h/pw/.credentials; fi
printf "file %%s\n" "$f"
printf "mtime %%s\n" "$(stat -c %%Y "$f" 2>/dev/null || stat -f %%m "$f" 2>/dev/null)"
`

// processContexts is processScript's end on another machine, whose
// credentials file the Studio does not read: the contexts, by its own pw.
// What pw there makes of that is not how the script ends.
const processContexts = `echo contexts
c=$(command -v pw || readlink /proc/$p/exe)
HOME="$h" PW_CREDENTIALS_DIR="$d" XDG_CONFIG_HOME="$x" PW_API_KEY= PW_CONTEXT= PW_PLATFORM_HOST= "$c" context ls -o json 2>/dev/null
exit 0
`

// contextsScript is pw's contexts on another machine, between markers of
// the Studio's own, the second with pw's exit status, so what a login file
// prints before it is not taken for pw's answer.
const contextsScript = `echo ` + contextsBegin + `; pw context ls -o json 2>/dev/null; echo "` + contextsEnd + ` $?"`

const (
	contextsBegin = "studio-pw-contexts-begin"
	contextsEnd   = "studio-pw-contexts-end"
)

// contextsEndRe is the end marker and pw's exit status, wherever it is:
// a list printed with no newline at its end runs on into it.
var contextsEndRe = regexp.MustCompile(`(?m)` + contextsEnd + ` (\d+)\r?$`)

// contextsListed is contextsScript's answer: the contexts pw listed (an
// empty map where it has none: pw prints nothing and ends with 0) and its
// current one; or, with no contexts, why they could not be read: pw ended
// with another status (127: no pw there), what it printed is not a list,
// or the answer was cut off.
func contextsListed(out string) (map[string]string, string, string) {
	b := strings.Index(out, contextsBegin+"\n")
	if b < 0 {
		b = strings.Index(out, contextsBegin+"\r\n")
	}
	if b < 0 {
		return nil, "", "its answer was cut off"
	}
	body := out[b+len(contextsBegin):]
	body = body[strings.IndexByte(body, '\n')+1:]
	m := contextsEndRe.FindStringSubmatchIndex(body)
	if m == nil {
		return nil, "", "its answer was cut off"
	}
	code, list := body[m[2]:m[3]], strings.TrimSpace(body[:m[0]])
	switch {
	case code == "127":
		return nil, "", "pw is not on its PATH"
	case code != "0":
		return nil, "", "pw context ls ended with status " + code
	case list == "":
		return map[string]string{}, "", ""
	}
	at := listRe.FindStringIndex(list)
	if at == nil {
		if strings.HasPrefix(list, "[") && strings.TrimSpace(strings.TrimPrefix(list, "[")) == "]" {
			return map[string]string{}, "", ""
		}
		return nil, "", "what it printed is not a list of contexts"
	}
	v, err := platform.FirstJSON(list[at[0]:])
	if err != nil {
		return nil, "", "what it printed is not a list of contexts"
	}
	names, current := listedContexts(v)
	return names, current, ""
}

// readProcess is processScript's output for the daemon at with pid.
func (s *Service) readProcess(ctx context.Context, at daemonAt, pid int) (string, error) {
	if s.processOf != nil {
		return s.processOf(at, pid)
	}
	if at.resource == "" && runtime.GOOS == "windows" {
		return s.readWindowsProcess(ctx, pid)
	}
	script := fmt.Sprintf(processScript, pid)
	if at.resource != "" {
		return s.run(ctx, at, remote.Sh(script+processContexts))
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	out, err := cmd.Output()
	return string(out), err
}

// windowsScript is what Windows tells of a process, as processScript says
// it: its command line and whose it is.
const windowsScript = `$p = Get-CimInstance Win32_Process -Filter "ProcessId=%d"
if ($p) {
"args " + $p.CommandLine
"uid " + (Invoke-CimMethod -InputObject $p -MethodName GetOwnerSid).Sid
"me " + [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
}`

func (s *Service) readWindowsProcess(ctx context.Context, pid int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", fmt.Sprintf(windowsScript, pid)).Output()
	return string(out), err
}

// run is a command's output on another machine, over pw ssh as the viewer.
// It only reads.
func (s *Service) run(ctx context.Context, at daemonAt, command string) (string, error) {
	// Past a request that gave up, so the next one finds the answer kept.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	out := ""
	err := pwssh.Do(ctx, func() (err error) {
		out, err = s.runOnce(ctx, at, command)
		return err
	})
	return out, err
}

func (s *Service) runOnce(ctx context.Context, at daemonAt, command string) (string, error) {
	s.bridges.mu.Lock()
	start := s.bridges.command
	s.bridges.mu.Unlock()
	cmd := start(at.resource, at.key, command)
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			if d := pwssh.Dropped(at.resource, said.String()); d != nil && out.Len() == 0 {
				return "", d
			}
			if l := lastLine(said.String()); l != "" {
				err = errors.New(l)
			}
			return out.String(), err
		}
		return out.String(), nil
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return "", ctx.Err()
	}
}

// process is what processScript said.
type process struct {
	// node is the name of the machine it was looked for on.
	node, uid, me, args, file string
	// started and changed are when the daemon started and its credentials
	// file last changed, in seconds; 0 where not known.
	started, changed int64
	// env is whether its environment could be read; pwContext, pwHost and
	// apiKey are what of it picks a platform, else what of the login's does.
	env                       bool
	pwContext, pwHost, apiKey string
	// contexts is the file's contexts with their hosts.
	contexts map[string]string
	current  string
}

func parseProcess(out string) process {
	var f process
	var btime, tck, now int64
	stat, etime := "", ""
	if _, after, ok := strings.Cut(out, "\npw-code-process\n"); ok {
		out = after
	}
	text, list, more := strings.Cut(out, "\ncontexts\n")
	num := func(s string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return n }
	for _, l := range strings.Split(text, "\n") {
		k, v, _ := strings.Cut(l, " ")
		v = strings.TrimSpace(v)
		switch k {
		case "node":
			f.node = v
		case "uid":
			f.uid = v
		case "me":
			f.me = v
		case "args":
			f.args = v
		case "stat":
			stat = v
		case "btime":
			btime = num(v)
		case "tck":
			tck = num(v)
		case "etime":
			etime = v
		case "now":
			now = num(v)
		case "env":
			f.env = true
		case "PW_CONTEXT":
			f.pwContext = v
		case "PW_PLATFORM_HOST":
			f.pwHost = v
		case "PW_API_KEY":
			f.apiKey = v
		case "file":
			f.file = v
		case "mtime":
			f.changed = num(v)
		}
	}
	// A process's start in /proc is in clock ticks since the machine's,
	// the 22nd of its fields, the 20th after its name.
	if i := strings.LastIndex(stat, ") "); i >= 0 && btime > 0 {
		if tck <= 0 {
			tck = 100
		}
		if fields := strings.Fields(stat[i+2:]); len(fields) > 19 {
			f.started = btime + num(fields[19])/tck
		}
	} else if d, ok := elapsed(etime); ok && now > 0 {
		f.started = now - d
	}
	if more {
		f.contexts, f.current = contextsIn(list)
	}
	return f
}

// listRe starts a list of objects; pw prints its lists indented.
var listRe = regexp.MustCompile(`\[\s*\{`)

// contextsIn is the contexts pw listed among what a machine's shell said.
func contextsIn(out string) (map[string]string, string) {
	at := listRe.FindStringIndex(out)
	if at == nil {
		return nil, ""
	}
	v, err := platform.FirstJSON(out[at[0]:])
	if err != nil {
		return nil, ""
	}
	return listedContexts(v)
}

// listedContexts is `pw context ls -o json` as a process holds contexts.
func listedContexts(v any) (map[string]string, string) {
	out, current := map[string]string{}, ""
	for _, x := range jsonv.Arr(v) {
		name := jsonv.Str(jsonv.Path(x, "name"))
		out[name] = platform.NormalPlatformHost(jsonv.Str(jsonv.Path(x, "server")))
		if jsonv.Path(x, "isCurrent") == true {
			current = name
		}
	}
	return out, current
}

// elapsed is ps's etime, [[days-]hours:]minutes:seconds, in seconds.
func elapsed(s string) (int64, bool) {
	var n int64
	d, rest, ok := strings.Cut(s, "-")
	if !ok {
		d, rest = "0", s
	}
	days, err := strconv.ParseInt(d, 10, 64)
	parts := strings.Split(rest, ":")
	if err != nil || len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	for _, p := range parts {
		v, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return 0, false
		}
		n = n*60 + v
	}
	return days*86400 + n, true
}

var (
	// daemonRe is a piko daemon's command line, started as pw piko or as pw
	// code; pw names its version in it ("pw code[v8.1.2] daemon run").
	daemonRe = regexp.MustCompile(`^(.*\S)\s+(?:code|piko)(?:\[[^\]]*\])? daemon run(?:\s+(.*))?$`)
	flagRe   = regexp.MustCompile(`(?:^|\s)--(context|platform-host)(?:=|\s+)(\S+)`)
)

// daemonFlags is the --context and --platform-host of a daemon's command
// line; not ok for one that is not a daemon's, or is not understood.
func daemonFlags(args string) (pwContext, host string, ok bool) {
	m := daemonRe.FindStringSubmatch(args)
	if m == nil {
		return "", "", false
	}
	set := map[string]string{}
	for _, part := range m[1:] {
		for _, fl := range flagRe.FindAllStringSubmatch(part, -1) {
			if was, dup := set[fl[1]]; dup && was != fl[2] {
				return "", "", false
			}
			set[fl[1]] = fl[2]
		}
	}
	// What is left of the daemon's own flags was not read.
	if strings.TrimSpace(flagRe.ReplaceAllString(m[2], "")) != "" {
		return "", "", false
	}
	return set["context"], set["platform-host"], true
}

// startSlack is how near the credentials file's change and the daemon's
// start, each known to about a second, may be to be told apart.
const startSlack = 2

// onePlatform is the host every one of the file's contexts is on, "" where
// they are on more than one, or there is none.
func (f process) onePlatform() string {
	one := ""
	for _, h := range f.contexts {
		if h == "" || one != "" && h != one {
			return ""
		}
		one = h
	}
	return one
}

// namesAnother is whether the login's environment has what would put a pw
// started in it on another platform than host.
func (f process) namesAnother(host string) bool {
	return f.pwHost != "" && platform.NormalPlatformHost(f.pwHost) != host || f.apiKey != "" && keyHost(f.apiKey) != host
}

// platformHost is the platform host the process's pw resolves, as the pw
// CLI resolves it, and whether what decided it is fixed while the process
// runs. "" where that cannot be told.
func (f process) platformHost() (host string, fixed bool) {
	if f.uid == "" || f.uid != f.me {
		return "", false
	}
	name, flag, ok := daemonFlags(f.args)
	if !ok {
		return "", false
	}
	if flag != "" {
		return platform.NormalPlatformHost(flag), true
	}
	if f.env {
		if f.pwHost != "" {
			return platform.NormalPlatformHost(f.pwHost), true
		}
		if f.apiKey != "" {
			return keyHost(f.apiKey), true
		}
		if name == "" {
			name = f.pwContext
		}
	}
	if name != "" {
		return f.contexts[name], true
	}
	// Its pw follows the CLI's current context, or what its environment says,
	// which every pw since the one that shows its version in the process list
	// hides. Where pw there is signed in to one platform only, it runs on
	// that, however often pw wrote the file since: it does at each renewal of
	// a sign-in, and each time it looks for a newer pw.
	if one := f.onePlatform(); one != "" && !f.namesAnother(one) {
		return one, false
	}
	// Of several, it is the one it started with only while the file that
	// keeps it has not changed.
	if !f.env || f.started == 0 || f.changed == 0 || f.changed+startSlack > f.started {
		return "", false
	}
	return f.contexts[f.current], false
}

// nodeTries is how often a daemon's process is looked for on a machine whose
// pw ssh may reach another of its nodes.
const nodeTries = 4

// elsewhere is whether a process not found was looked for on another node
// than the one its daemon says it is on.
func (f process) elsewhere(node string) bool {
	return f.uid == "" && f.node != "" && node != "" && f.node != node
}

// unknown says why platformHost does not know, for the log.
func (f process) unknown(node string) string {
	name, _, ok := daemonFlags(f.args)
	switch {
	case f.elsewhere(node):
		return "its process is on another node than the one pw ssh reaches"
	case f.uid == "":
		return "its process was not found"
	case f.uid != f.me:
		return "its process is another account's"
	case !ok:
		return "its command line is not one the Studio knows"
	case name != "" || f.env && f.pwContext != "":
		return "pw there has no context of the name it runs on"
	case f.env && f.apiKey != "":
		return "its PW_API_KEY names no platform"
	case len(f.contexts) == 0:
		return "pw there lists no sign-in"
	case f.onePlatform() != "":
		return "PW_PLATFORM_HOST or PW_API_KEY there names another platform than pw is signed in to"
	}
	return "pw there is signed in to more than one platform"
}

// logUnknown says in the Studio's log why a daemon's platform is not known.
func (s *Service) logUnknown(at daemonAt, why string) {
	if s.ownLog != nil {
		s.ownLog.Warn("piko: the platform of the daemon there is not known", "machine", at.resource, "why", why)
	}
}

// KeyHost is the host of the platform an ACTIVATE credential names, or ""
// for one that names none.
func KeyHost(key string) string { return platform.KeyHost(key) }

// keyHost is the platform an ACTIVATE credential names before its first
// dot ("pwt_<host in base64>"), or "".
func keyHost(named string) string {
	_, enc, ok := strings.Cut(named, "_")
	if !ok {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(enc, "="))
	if err != nil {
		if b, err = base64.StdEncoding.DecodeString(enc); err != nil {
			return ""
		}
	}
	h := platform.NormalPlatformHost(string(b))
	if platform.NormalizeHost(h) == "" {
		return ""
	}
	return h
}

// ---- over a connection ----

// statusOn asks the daemon at the other end of a connection for its status
// and leaves the connection ready for the request after it, so what is
// checked is the daemon that request reaches.
func statusOn(w io.Writer, rd *bufio.Reader) (*jsonv.Object, error) {
	req, err := http.NewRequest(http.MethodGet, "http://daemon/v1/status", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if err := req.Write(w); err != nil {
		return nil, err
	}
	res, err := http.ReadResponse(rd, req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.Close || rd.Buffered() > 0 {
		return nil, errors.New("the piko daemon closed the connection it was asked on")
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the piko daemon gave no status (%d)", res.StatusCode)
	}
	v, _ := jsonv.Decode(b)
	if o := jsonv.Obj(v); o != nil {
		return o, nil
	}
	return jsonv.NewObject(), nil
}

// ---- restarting it ----

// SessionsError is a daemon not stopped, since it has live sessions and
// the person has not agreed to end them.
type SessionsError struct{ Sessions int }

func (e *SessionsError) Error() string {
	what := "sessions that would end"
	if e.Sessions == 1 {
		what = "session that would end"
	}
	return "piko has " + strconv.Itoa(e.Sessions) + " live " + what + "."
}

func (e *SessionsError) Unwrap() error { return apierr.New(http.StatusConflict, "%s", e.Error()) }

// LiveSessions is how many sessions a daemon's status says it has.
func LiveSessions(st *jsonv.Object) int {
	n, _ := jsonv.Num(jsonv.Path(st, "sessions"))
	return int(n)
}

// stopLimit bounds a daemon's stop: it ends its sessions first.
var stopLimit = 60 * time.Second

// Restart stops c's daemon and starts one on the Studio's platform. One
// with live sessions is stopped only where the person agreed to end that
// many (agreed), so never without their saying so; otherwise it answers a
// SessionsError.
func (s *Service) Restart(ctx context.Context, c Client, agreed int) (*jsonv.Object, error) {
	rc, isRemote := c.(*remoteClient)
	if isRemote {
		// Asking does not start one.
		c = s.RemoteIfRunning(rc.resource, rc.key)
	} else if !s.IsLocal(c) {
		return nil, apierr.New(http.StatusConflict, "piko there is not restarted from the Studio.")
	} else {
		// The account's is stopped only where the Studio can have none of
		// its own.
		s.retryOwn()
		if st, err := s.EnsureDaemon(ctx); err == nil {
			return st, nil
		}
		c = s.account
	}
	if st := s.Status(ctx, c); st != nil {
		// One that needs no restart, as after a second press, is left.
		if s.checksPlatform() && UnusableReason(st) == "" && s.CheckPlatform(ctx, c, st) == nil {
			return st, nil
		}
		if n := LiveSessions(st); n > agreed {
			return nil, &SessionsError{Sessions: n}
		}
		if _, err := c.Call(ctx, http.MethodPost, "/v1/shutdown", nil, 0); err != nil {
			return nil, err
		}
		pid, _ := jsonv.Num(jsonv.Path(st, "pid"))
		until := time.Now().Add(stopLimit)
		for {
			now := s.Status(ctx, c)
			if now == nil {
				break
			}
			if p, _ := jsonv.Num(jsonv.Path(now, "pid")); p != pid {
				break // Another took its place already.
			}
			if time.Now().After(until) {
				return nil, apierr.New(http.StatusBadGateway, "piko did not stop within a minute. Try again in a moment.")
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	if !isRemote {
		return s.EnsureDaemon(ctx)
	}
	s.dropBridges(rc.resource, rc.key)
	c = s.Remote(rc.resource, rc.key)
	v, err := c.Call(ctx, http.MethodGet, "/v1/status", nil, 0)
	if err != nil {
		return nil, err
	}
	st := jsonv.Obj(v)
	if why := UnusableReason(st); why != "" {
		return nil, &DaemonError{Message: why}
	}
	if err := s.CheckPlatform(ctx, c, st); err != nil {
		return nil, err
	}
	return st, nil
}
