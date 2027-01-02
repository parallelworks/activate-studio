package remote

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/pwhome"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

const (
	idleTimeout = 10 * time.Minute
	stderrTail  = 4000
	// socketName is a socket's name when %C does not fit: 12 hex
	// characters. ssh binds the socket at its path plus 17 characters, and
	// macOS allows 104 bytes, so the whole path stays within 86.
	socketName    = 12
	socketPathMax = 86
	percentC      = 40
	optionsTagLen = 8
)

// readyLine is what the loop says once it runs, before any request: the
// session is open, and the login runs a shell.
const readyLine = "studio-loop-ready"

// loop is the remote end of a session (remoteExec.ts LOOP), with the ready
// line added.
var loop = strings.Join([]string{
	"set -f",
	`d=-d; [ "$(printf eA== | base64 -d 2>/dev/null)" = x ] || d=-D`,
	"os=$(uname -s 2>/dev/null)",
	`t=$(mktemp -d 2>/dev/null) || { t="${TMPDIR:-/tmp}/studio-loop.$$"; mkdir -p "$t"; }`,
	// Requests reach the loop through a fifo. When the session ends, its
	// input closes: the reader stops the command that is running and the
	// loop, so nothing it started runs on after it. The reader is given
	// the input on fd 3, since a background job without job control reads
	// /dev/null unless told otherwise.
	`if mkfifo "$t/q" 2>/dev/null; then`,
	`  exec 3<&0`,
	`  (while IFS= read -r l; do printf '%s\n' "$l"; done; p=$(cat "$t/p" 2>/dev/null); [ -z "$p" ] || kill "$p" 2>/dev/null; kill $$ 2>/dev/null; rm -rf "$t") <&3 >"$t/q" &`,
	`  exec 3<&- <"$t/q"`,
	"fi",
	"echo " + readyLine,
	"while IFS= read -r line; do",
	`  args=(); for a in $line; do args+=("$(printf %s "${a#x}" | base64 $d)"); done`,
	`  if [ "$os" = Darwin ]; then`,
	`    case "${args[0]}" in /*/*/*) case "${args[0]##*/}" in gufi_*) args=(env "DYLD_FALLBACK_LIBRARY_PATH=${args[0]%/*/*}/lib:/usr/local/lib:/usr/lib" "${args[@]}") ;; esac ;; esac`,
	"  fi",
	`  "${args[@]}" </dev/null >"$t/o" 2>"$t/e" & echo $! >"$t/p"; wait $!; rc=$?; : >"$t/p"`,
	"  printf '%s o%s e%s\\n' \"$rc\" \"$(base64 <\"$t/o\" | tr -d '\\n')\" \"$(tail -c " + strconv.Itoa(stderrTail) + " \"$t/e\" | base64 | tr -d '\\n')\"",
	"done",
	`rm -rf "$t"`,
}, "\n")

// personLoop is loop for a person's readings (AsPersonReading), whose
// requests carry an id and may carry hidden values, and whose reader takes
// stop lines. Other sessions keep loop, as Node's.
var personLoop = strings.Join([]string{
	"set -f",
	// Out of POSIX mode (POSIXLY_CORRECT set on the system, for one): there
	// a failed redirection of exec ends the shell before it can say why.
	"set +o posix 2>/dev/null",
	// No cd of a command the loop runs goes by the login's CDPATH.
	"unset CDPATH",
	// The session's folder holds the values a reading is made with: only
	// the person's account may open it. Where mktemp fails, a folder of a
	// name anyone could guess is made new or not at all, and without it
	// there is no session.
	"umask 077",
	`d=-d; [ "$(printf eA== | base64 -d 2>/dev/null)" = x ] || d=-D`,
	"os=$(uname -s 2>/dev/null)",
	// A session killed outright leaves its folder: each new one removes
	// the account's own folders of that name, on this host and in this
	// process space (a container sharing the folder has its own), whose
	// loop is gone. One that lives for days is never touched, nor one
	// that does not say its process space where this one has one. The
	// name carries the folder's format (studio-loop1), so a session of
	// another version never takes one for its own, and only a pid file of
	// exactly this format's fields is read.
	`tb="${TMPDIR:-/tmp}"; h=$(hostname 2>/dev/null || uname -n); ns=$(readlink /proc/self/ns/pid 2>/dev/null)`,
	`set +f; for o in "$tb"/studio-loop1.*; do [ ! -L "$o" ] && [ -d "$o" ] && [ -O "$o" ] && [ ! -L "$o/pid" ] && [ -f "$o/pid" ] || continue; read -r oh op ons more <"$o/pid" 2>/dev/null || continue; case $op in ''|*[!0-9]*) continue ;; esac; [ -z "$more" ] && [ "$oh" = "$h" ] && [ "$ons" = "$ns" ] && ! kill -0 "$op" 2>/dev/null && rm -rf "$o"; done; set -f`,
	`t=$(mktemp -d "$tb/studio-loop1.XXXXXX" 2>/dev/null) || { t="$tb/studio-loop1.$$"; mkdir -m 700 "$t" 2>/dev/null || { echo "a folder for the session could not be made in $tb" >&2; exit 70; }; }`,
	`me="$h $$ $ns"; printf '%s\n' "$me" >"$t/pid"`,
	// A session whose folder is gone (a /tmp cleaner, or a session that
	// took it for a dead one's, or a full one where its pid file could
	// not be written) ends and does not answer: it says so with the
	// folder it was in, stops its reader, which holds the session's
	// stderr, and the Studio makes the reading once more on a new session.
	`rp=; gone() { echo "` + loopGone + `: $tb" >&2; [ -z "$rp" ] || kill "$rp" 2>/dev/null; exit 71; }`,
	`mine() { local got; { IFS= read -r got <"$t/pid"; } 2>/dev/null && [ "$got" = "$me" ]; }`,
	// Requests reach the loop through a fifo. When the session ends, its
	// input closes: the reader stops the command that is running and the
	// loop, so nothing it started runs on after it. The reader is given
	// the input on fd 3, since a background job without job control reads
	// /dev/null unless told otherwise.
	`if mkfifo "$t/q" 2>/dev/null; then`,
	`  exec 3<&0`,
	// A line "!k <id>" is for the reader alone: the request with that id
	// is stopped where it runs, and skipped where it has not started
	// ($t/x), so a reading given up on ends on the host while the session
	// stays. $t/p holds the running request's id and process.
	`  (while IFS= read -r l; do case $l in '!k '*) k=${l#!k }; printf '%s\n' "$k" >>"$t/x"; set -- $(cat "$t/p" 2>/dev/null); [ "$1" != "$k" ] || [ -z "$2" ] || kill "$2" 2>/dev/null ;; *) printf '%s\n' "$l" ;; esac; done; set -- $(cat "$t/p" 2>/dev/null); [ -z "$2" ] || kill "$2" 2>/dev/null; kill $$ 2>/dev/null; rm -rf "$t") <&3 >"$t/q" & rp=$!`,
	`  exec 3<&- <"$t/q"`,
	"fi",
	// The ready line and each answer begin a line of their own, whatever
	// a startup file or a job it left printed without a newline (echo -n,
	// a terminal's title, a prompt).
	"echo; echo " + readyLine,
	"while IFS= read -r line; do",
	// Without the reader (no fifo) a stop line reaches the loop: it is
	// not a request.
	`  case $line in '!'*) continue ;; esac`,
	`  mine || gone`,
	// x: an argument; i: the request's id; h: a value, written to a file
	// in the session's folder, whose path the command reads from
	// STUDIO_HF1, STUDIO_HF2, ...: every account can read a command's
	// arguments, and the environment holds 128 KiB a value. The files go
	// when the command ends, and with the folder when the session does.
	`  args=(); hn=0; id=-; for a in $line; do case $a in i*) id=${a#i} ;; h*) hn=$((hn+1)); printf %s "${a#h}" | base64 $d >"$t/h$hn" ;; *) args+=("$(printf %s "${a#x}" | base64 $d)") ;; esac; done`,
	`  if [ "$os" = Darwin ]; then`,
	`    case "${args[0]}" in /*/*/*) case "${args[0]##*/}" in gufi_*) args=(env "DYLD_FALLBACK_LIBRARY_PATH=${args[0]%/*/*}/lib:/usr/local/lib:/usr/lib" "${args[@]}") ;; esac ;; esac`,
	"  fi",
	`  if [ -f "$t/x" ] && grep -qxF -- "$id" "$t/x" 2>/dev/null; then : >"$t/o"; : >"$t/e"; rc=143; else`,
	`  ( n=0; while [ $n -lt $hn ]; do n=$((n+1)); export "STUDIO_HF$n=$t/h$n"; done; exec "${args[@]}" ) </dev/null >"$t/o" 2>"$t/e" & echo "$id $!" >"$t/p"`,
	`  if [ -f "$t/x" ] && grep -qxF -- "$id" "$t/x" 2>/dev/null; then kill $! 2>/dev/null; fi`,
	`  wait $!; rc=$?; : >"$t/p"; fi`,
	`  n=0; while [ $n -lt $hn ]; do n=$((n+1)); rm -f "$t/h$n"; done`,
	// Both output files are opened before the check and read from there:
	// a cleaner that takes them after it would make an empty answer. A
	// failed open is a folder gone; command keeps it from ending a shell
	// in POSIX mode all the same.
	`  { command exec 4<"$t/o" 5<"$t/e"; } 2>/dev/null || gone`,
	`  mine || gone`,
	"  printf '\\n%s o%s e%s\\n' \"$rc\" \"$(base64 <&4 | tr -d '\\n')\" \"$(tail -c " + strconv.Itoa(stderrTail) + " <&5 | base64 | tr -d '\\n')\"",
	`  exec 4<&- 5<&-`,
	"done",
	`rm -rf "$t"`,
}, "\n")

// loopGone is what a person's session says on stderr as it ends because
// its folder is gone.
const loopGone = "studio-loop-gone: the session's folder is gone"

// errLoopGone is a request on a person's session that ended because its
// folder was gone: it is made again once on a new session.
var errLoopGone = errors.New(loopGone)

// loopGoneError is errLoopGone with the temporary folder the session was
// in, as its loop said it, "" where that was not a plain path.
type loopGoneError struct{ folder string }

func (e loopGoneError) Error() string        { return loopGone }
func (e loopGoneError) Is(target error) bool { return target == errLoopGone }

var goneFolder = regexp.MustCompile(regexp.QuoteMeta(loopGone) + `: (/[A-Za-z0-9._/+-]{0,200})\s*$`)

// ErrLoopFolderGone is a person's reading whose session lost its folder
// twice running.
var ErrLoopFolderGone = errors.New("the session's folder is gone")

// folderError is ErrLoopFolderGone, in the sentence a person is shown,
// with the folder ("" where it is not known).
type folderError struct {
	ae     *apierr.Error
	folder string
}

func (e folderError) Error() string        { return e.ae.Error() }
func (e folderError) Unwrap() error        { return e.ae }
func (e folderError) Is(target error) bool { return target == ErrLoopFolderGone }

// LoopFolderGone is the error of a reading on site whose session lost its
// folder, in the temporary folder folder, twice running.
func LoopFolderGone(site, folder string) error {
	return folderError{apierr.New(502, "Your account's session on %s could not keep its folder in %s", SiteName(site), LoopFolderWords(folder)), folder}
}

// LoopFolderWords is what a sentence of ErrLoopFolderGone says after
// "could not keep its folder in ": the folder, and what to look at.
func LoopFolderWords(folder string) string {
	where := "its temporary folder ($TMPDIR, else /tmp)"
	if folder != "" {
		where = "the temporary folder " + folder
	}
	return where + ": look at whether that folder is full, or is cleaned while it is in use."
}

// GoneFolder is the temporary folder of an ErrLoopFolderGone, "" where it
// is not known.
func GoneFolder(err error) string {
	var fe folderError
	if errors.As(err, &fe) {
		return fe.folder
	}
	return ""
}

// BootstrapCommand is bootstrapCommand: the command that starts the loop.
func BootstrapCommand(site string) string { return bootstrap(site, loop) }

func bootstrap(site, script string) string {
	b64 := base64.StdEncoding.EncodeToString([]byte(script))
	// The whole script is in single quotes, so the login shell expands
	// nothing: csh and tcsh refuse $( with "Illegal variable name".
	if IsSSH(site) {
		return `bash -c 'eval "$(echo ` + b64 + ` | base64 -D 2>/dev/null || echo ` + b64 + ` | base64 -d)"'`
	}
	return `bash -c 'eval "$(echo ` + b64 + ` | base64 -d)"'`
}

// Result is a command's answer (RemoteResult).
type Result struct {
	Code      int
	Stdout    string
	Raw       []byte
	Stderr    string
	StderrCut bool
}

// Options configure a Pool. Zero values take remoteExec.ts's defaults from
// the environment (Getenv).
type Options struct {
	Getenv func(string) string // nil: os.Getenv
	// IndexBase is the data folder; INDEX_BASE/ssh is the last place a
	// socket may go.
	IndexBase string
	// PwCLI is the pw CLI to run (config.ts's PW_CLI, found again at each
	// call); nil: FindPwCLI.
	PwCLI func() string
	// GatewayBase is the model gateway's URL, whose host pw ssh is pointed
	// at (--platform-host); nil: PW_GATEWAY_URL or OPENAI_BASE_URL.
	GatewayBase func() string
	// Context is the pw CLI context a pw ssh without a person's credential
	// signs in with (platform.NoKeyContext): one on the Studio's platform;
	// "" where the CLI has none at all, which leaves it to the CLI; an
	// error where it has contexts and none is on that platform, and
	// nothing is run. nil leaves it to the CLI.
	Context func() (string, error)
	// Spawn starts a session or a direct call; nil: ssh or pw ssh. Tests
	// replace it (remoteExec.ts setRemoteSpawn). STUDIO_REMOTE_SPAWN names
	// a program run as `<program> <site> <command>` with PW_API_KEY set,
	// for tests that run the Go server as a separate process.
	Spawn func(site, key, command string) *exec.Cmd
	// SSHLocal runs ssh on this computer for -G, -O check and -N -f; nil:
	// ssh itself (setSshLocal).
	SSHLocal func(args []string, timeout time.Duration) LocalResult
	// Whoami is the platform account a key acts as (Account); nil: the
	// platform's whoami at GatewayBase's origin.
	Whoami func(ctx context.Context, key string) (name string, ok bool, err error)
}

// LocalResult is a local ssh's exit and output.
type LocalResult struct {
	Code           int
	Stdout, Stderr string
}

// Pool holds the sessions to each host and what is known of the hosts.
type Pool struct {
	o       Options
	poolMax int

	mu       sync.Mutex
	channels map[string][]*channel
	direct   map[string]bool
	cpus     map[string]*cpuEntry
	// cpusUnsaid: the channels whose computer did not say its processors
	// the last time it was asked (the page says so).
	cpusUnsaid map[string]bool
	reached    map[string]reachedEntry
	warming    map[string]*warmEntry
	stop       chan struct{}
	// A person's readings wait their turn here, not on the host: turns is
	// each person's line, and freed is closed (and made again) when one
	// of their sessions may have come free.
	turns map[string][]*turn
	// rests: a person's account on a system resting after a drop
	// (setRest); closes counts Close's calls, and a reading waiting as
	// one is made ends; closed: Shutdown was called, so no reading opens
	// a session and no warm-up starts.
	rests map[string]rest
	// refused counts, for a person's account on a system, its logins in
	// a row that ended before their ready line; one that starts ends it.
	refused map[string]refusals
	// unreached: what the last try to open a session on a system (by
	// gateID) was told, where it could not sign in or reach it
	// (unreached.go).
	unreached map[string]unreached
	// signedIn: whose sign-in (by gateID) has worked since it was last
	// refused, and who is told once it does (OnReached).
	signedIn  map[string]bool
	onReached []func(site, key string, was bool)
	// onUnreached is told of a try that failed (OnUnreached).
	onUnreached []func()
	// tries are the logins under way to systems not answered since they
	// were last tried, and answered the systems that have (by site).
	tries    map[string]chan struct{}
	answered map[string]bool
	// riders: the logins under way on a live master, by site (tryLocked);
	// unshared: sockets whose logins were through and made no master, and
	// when that was seen (try.through).
	riders   map[string]map[*try]bool
	unshared map[string]time.Time
	// allowed: when a call of one kind that may try a system that refused
	// now and then (Every) last did, by system and kind.
	allowed map[string]time.Time
	closes  int
	closed  bool
	freed   chan struct{}
	// warms are the warm-ups under way, which Shutdown waits for.
	warms sync.WaitGroup
	// Where each site's logins share a connection (master.go).
	socksState
	// Shared connections taken for dead after a silence (stale.go).
	staleState
	// computersState: what is kept of each computer (computers.go).
	computersState
}

// turn is a person's reading waiting for a session of theirs, with the
// pool's count of closes as it began (a field also gives each turn an
// address of its own: pointers to values of size zero may all be equal).
type turn struct{ closes int }

type cpuEntry struct {
	done chan struct{}
	n    int
	said bool
}

// New makes a Pool and starts its idle sweeper (every 60 s).
func New(o Options) *Pool {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.PwCLI == nil {
		get := o.Getenv
		o.PwCLI = func() string { return FindPwCLI(get, o.IndexBase) }
	}
	if o.GatewayBase == nil {
		get := o.Getenv
		o.GatewayBase = func() string {
			if v := get("PW_GATEWAY_URL"); v != "" {
				return v
			}
			return get("OPENAI_BASE_URL")
		}
	}
	if o.SSHLocal == nil {
		o.SSHLocal = runSSHLocal
	}
	n, err := strconv.Atoi(o.Getenv("STUDIO_REMOTE_SESSIONS"))
	if err != nil || n == 0 {
		n = 3
	}
	p := &Pool{o: o, poolMax: min(max(n, 1), 8), channels: map[string][]*channel{}, direct: map[string]bool{}, turns: map[string][]*turn{}, rests: map[string]rest{}, refused: map[string]refusals{}, unreached: map[string]unreached{}, signedIn: map[string]bool{}, tries: map[string]chan struct{}{}, answered: map[string]bool{}, riders: map[string]map[*try]bool{}, unshared: map[string]time.Time{}, allowed: map[string]time.Time{}, freed: make(chan struct{}), socksState: socksState{sockCache: map[string]sockEntry{}}, staleState: newStaleState(),
		cpus: map[string]*cpuEntry{}, cpusUnsaid: map[string]bool{}, reached: map[string]reachedEntry{}, warming: map[string]*warmEntry{}, stop: make(chan struct{})}
	p.loadDirect()
	p.loadComputers()
	go p.sweep()
	return p
}

func (p *Pool) sweep() {
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
			p.sweepOnce(idleTimeout)
		}
	}
}

// sweepOnce ends the sessions idle for longer than idle.
func (p *Pool) sweepOnce(idle time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, pool := range p.channels {
		for _, c := range pool {
			c.mu.Lock()
			old := time.Since(c.last) > idle && len(c.queue) == 0 && c.picked == 0
			c.mu.Unlock()
			if old {
				c.kill()
				p.dropLocked(id, c)
			}
		}
	}
}

// Close ends every session and forgets what was learned of the hosts
// (closeRemoteChannels).
func (p *Pool) Close() {
	defer p.signalFree()
	p.mu.Lock()
	// Readings that wait for a session end, and open none. The rests and
	// counts of refused logins go with what was learned of the systems.
	p.closes++
	p.rests, p.refused, p.unreached, p.answered, p.signedIn = map[string]rest{}, map[string]refusals{}, map[string]unreached{}, map[string]bool{}, map[string]bool{}
	for _, pool := range p.channels {
		for _, c := range pool {
			c.kill()
		}
	}
	p.channels = map[string][]*channel{}
	p.cpus, p.cpusUnsaid = map[string]*cpuEntry{}, map[string]bool{}
	p.warming = map[string]*warmEntry{}
	p.mu.Unlock()
}

// Shutdown is Close, stops the sweeper, and waits for the warm-ups under
// way, which open no shared connection once it has begun: when it returns
// nothing of the pool is left to reach a host or write its sockets.
func (p *Pool) Shutdown() {
	p.Cut()
	p.warms.Wait()
}

// Cut is Shutdown's first half, which the Studio's stop runs with the
// other stop hooks (app.OnStopWait): no warm-up opens a shared connection
// any more, the sessions are closed and the sweeper stops.
func (p *Pool) Cut() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.Close()
	select {
	case <-p.stop:
	default:
		close(p.stop)
	}
}

// WaitWarm is Shutdown's second half, up to d: false where a warm-up
// still ran then (its ssh -N -f may take 30 s).
func (p *Pool) WaitWarm(d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		p.warms.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// shut is whether Shutdown has begun.
func (p *Pool) shut() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

// ---- connection sharing ----

// PersistSeconds is persistSeconds: STUDIO_SSH_PERSIST, default 600, at most a day.
func (p *Pool) PersistSeconds() int {
	v := p.o.Getenv("STUDIO_SSH_PERSIST")
	if v == "" {
		return 600
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || n != math.Trunc(n) || n < 0 {
		return 600
	}
	return int(min(n, 86400))
}

// SocketDirs is socketDirs: where ssh's sockets may go, in order.
func (p *Pool) SocketDirs() []string {
	var out []string
	if xdg := p.o.Getenv("XDG_RUNTIME_DIR"); xdg != "" && filepath.IsAbs(xdg) {
		if _, err := os.Stat(xdg); err == nil {
			out = append(out, filepath.Join(xdg, "activate-studio"))
		}
	}
	out = append(out, "/tmp/activate-studio-"+strconv.Itoa(os.Getuid()))
	return append(out, filepath.Join(p.o.IndexBase, "ssh"))
}

// SocketDir is socketDir: the first of dirs a socket fits in that is the
// user's alone (a directory, not a link, owned by uid, mode 700).
func SocketDir(dirs []string, uid int) string {
	if uid < 0 {
		return ""
	}
	for _, dir := range dirs {
		if len(dir)+1+socketName > socketPathMax || strings.ContainsAny(dir, `"%`) {
			continue
		}
		os.MkdirAll(dir, 0o700)
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if ownedBy(st, uid) && st.Mode().Perm() == 0o700 {
			return dir
		}
	}
	return ""
}

// ControlArgs is controlArgs: ssh's connection sharing for a host.
func (p *Pool) ControlArgs(h SSHHost) []string {
	if p.o.Getenv("STUDIO_SSH_SHARE") == "0" {
		return nil
	}
	dir := SocketDir(p.SocketDirs(), os.Getuid())
	if dir == "" {
		return nil
	}
	port := ""
	if h.Port != 0 {
		port = strconv.Itoa(h.Port)
	}
	id := h.Destination + ":" + port
	if len(h.Options) > 0 {
		id += ":" + strings.Join(h.Options, "\x00")
	}
	tag := OptionsTag(h.Options)
	percent := "%C"
	extra := 0
	if tag != "" {
		percent = "%C-" + tag
		extra = 1 + optionsTagLen
	}
	name := percent
	if len(dir)+1+percentC+extra > socketPathMax {
		sum := sha1.Sum([]byte(id))
		name = hex.EncodeToString(sum[:])[:socketName]
	}
	sock := filepath.Join(dir, name)
	persist := "no"
	if n := p.PersistSeconds(); n > 0 {
		persist = strconv.Itoa(n)
	}
	return []string{"-o", "ControlMaster=auto", "-o", `ControlPath="` + sock + `"`, "-o", "ControlPersist=" + persist}
}

func (p *Pool) sshBase(site string, extra ...string) ([]string, error) {
	return p.sshBaseWith(site, p.ControlArgs, extra...)
}

func (p *Pool) sshBaseWith(site string, control func(SSHHost) []string, extra ...string) ([]string, error) {
	h, err := ParseSSHSite(site)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, apierr.New(400, "%s is not an ssh site", site)
	}
	out := append([]string{"-T"}, h.Options...)
	out = append(out, "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=30", "-o", "Compression=yes")
	out = append(out, control(*h)...)
	out = append(out, extra...)
	if h.Port != 0 {
		out = append(out, "-p", strconv.Itoa(h.Port))
	}
	return append(out, h.Destination), nil
}

// SSHArgv is sshArgv: ssh's arguments for a command on a host.
func (p *Pool) SSHArgv(site, command string) ([]string, error) {
	b, err := p.sshBase(site)
	if err != nil {
		return nil, err
	}
	return append(b, command), nil
}

// personControlArgs is ssh's connection sharing for login, a person's
// login: a connection of its own, named for that login, which ends
// personPersist after the last session on it. Its master is a process of
// its own (ControlPersist), so a download, preview or zip riding on it
// finishes when the session that opened it ends: retired, given up on or
// swept. A new login never rides on an older one (youngLogin gives only
// young logins), so nothing new comes onto a retired login's connection.
func (p *Pool) personControlArgs(h SSHHost, login string) []string {
	shared := p.ControlArgs(h)
	if len(shared) == 0 {
		return []string{"-o", "ControlMaster=no", "-o", "ControlPath=none"}
	}
	dir := SocketDir(p.SocketDirs(), os.Getuid())
	id := h.Destination + ":" + strconv.Itoa(h.Port) + ":" + strings.Join(h.Options, "\x00") + "\x00" + login
	sum := sha1.Sum([]byte(id))
	sock := filepath.Join(dir, "p-"+hex.EncodeToString(sum[:])[:socketName-2])
	return []string{"-o", "ControlMaster=auto", "-o", `ControlPath="` + sock + `"`, "-o", "ControlPersist=" + strconv.Itoa(int(personPersist/time.Second))}
}

// personPersist is how long a person's login's connection outlives its
// last session.
var personPersist = 15 * time.Second

// personSSHArgv is SSHArgv for a reading as a person over login.
func (p *Pool) personSSHArgv(site, command, login string) ([]string, error) {
	b, err := p.sshBaseWith(site, func(h SSHHost) []string { return p.personControlArgs(h, login) })
	if err != nil {
		return nil, err
	}
	return append(b, command), nil
}

// personLoginAge, when set, is a person's login's age in place of
// STUDIO_PERSON_LOGIN_SEC (tests).
var personLoginAge time.Duration

// personAge is how long a login carries readings as a person:
// STUDIO_PERSON_LOGIN_SEC, default 300, from 30 to 3600. The groups a
// person had when they logged in are those of every reading over it, so
// nothing is read over an older one.
func (p *Pool) personAge() time.Duration {
	if personLoginAge > 0 {
		return personLoginAge
	}
	n, err := strconv.Atoi(strings.TrimSpace(p.o.Getenv("STUDIO_PERSON_LOGIN_SEC")))
	if err != nil || n <= 0 {
		n = 300
	}
	return time.Duration(min(max(n, 30), 3600)) * time.Second
}

var loginSeq atomic.Uint64

// newLogin names a new login of a person.
func newLogin() string {
	return strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.FormatUint(loginSeq.Add(1), 36)
}

// ---- spawning ----

func (p *Pool) spawn(site, key, command string) (*exec.Cmd, error) {
	return p.spawnLogin(site, key, command, "")
}

// spawnLogin is spawn, for a reading as a person when login is set: over
// plain ssh on login's own connection (personControlArgs). pw ssh makes a
// login of each call.
func (p *Pool) spawnLogin(site, key, command, login string) (*exec.Cmd, error) {
	if p.o.Spawn != nil {
		return p.o.Spawn(site, key, command), nil
	}
	if prog := p.o.Getenv("STUDIO_REMOTE_SPAWN"); prog != "" {
		cmd := exec.Command(prog, site, command)
		cmd.Env = append(append(os.Environ(), "PW_API_KEY="+key), pwhome.Env(key)...)
		return cmd, nil
	}
	if IsSSH(site) {
		argv, err := p.SSHArgv(site, command)
		if login != "" {
			argv, err = p.personSSHArgv(site, command, login)
		}
		if err != nil {
			return nil, err
		}
		return exec.Command("ssh", argv...), nil
	}
	target, err := p.pwTarget(key)
	if err != nil {
		return nil, err
	}
	args := append([]string{"ssh"}, target...)
	cmd := exec.Command(p.o.PwCLI(), append(args, site, command)...)
	// Without a key of its own the CLI uses its own sign-in.
	if key != "" {
		cmd.Env = append(append(os.Environ(), "PW_API_KEY="+key), pwhome.Env(key)...)
	}
	return cmd, nil
}

// pwTarget is the flags that point pw ssh at the Studio's platform, signed
// in to it: never the CLI's current context, which can be another's.
// Without a key it names the context Options.Context gives; where pw has
// contexts and none is on the Studio's platform, nothing runs, unless
// PW_API_KEY in the Studio's environment, which pw then takes, signs it in.
func (p *Pool) pwTarget(key string) ([]string, error) {
	var args []string
	if h := platform.CLIHost(p.o.GatewayBase()); h != "" {
		args = append(args, "--platform-host", h)
	}
	if key == "" && p.o.Context != nil {
		c, err := p.o.Context()
		if err != nil && p.o.Getenv("PW_API_KEY") == "" {
			return nil, err
		}
		if c != "" {
			args = append(args, "--context", c)
		}
	}
	return args, nil
}

// Command is argv on the site as one ssh (or pw ssh) call, not started,
// for a caller that streams its input or output (a file transfer). Each
// word is quoted as DirectCommand quotes it, so no name passes through the
// remote shell unquoted. The caller starts, waits for and kills it.
func (p *Pool) Command(site, key string, argv []string) (*exec.Cmd, error) {
	if len(argv) == 0 {
		return nil, apierr.New(400, "no command")
	}
	if p.IsDirect(site, key) {
		return nil, apierr.New(409, "%s", NoShell(site))
	}
	cmd, err := p.spawn(site, key, DirectCommand(argv))
	if err != nil {
		return nil, apierr.New(502, "%s", siteSaid(site, err.Error()))
	}
	return cmd, nil
}

// Subsystem is an ssh subsystem (sftp) on a plain ssh site, not started,
// with every option the site's other calls use: its own ssh options, the
// port, batch mode and connection sharing. Sites reached through pw ssh
// have none.
func (p *Pool) Subsystem(site, name string) (*exec.Cmd, error) {
	if !IsSSH(site) {
		return nil, apierr.New(400, "%s is not reached over plain ssh", SiteName(site))
	}
	b, err := p.sshBase(site, "-s")
	if err != nil {
		return nil, err
	}
	return exec.Command("ssh", append(b, name)...), nil
}

// RemoteShell is how another program (rsync's -e) reaches a site: the
// program and its leading arguments, to which the remote command is
// appended as one word, and the environment it needs (a platform key for
// pw ssh). The host name rsync puts first must be dropped by the caller.
func (p *Pool) RemoteShell(site, key string) (argv []string, env []string, err error) {
	if prog := p.o.Getenv("STUDIO_REMOTE_SPAWN"); prog != "" {
		return []string{prog, site}, append([]string{"PW_API_KEY=" + key}, pwhome.Env(key)...), nil
	}
	if IsSSH(site) {
		b, err := p.sshBase(site)
		if err != nil {
			return nil, nil, err
		}
		return append([]string{"ssh"}, b...), nil, nil
	}
	target, err := p.pwTarget(key)
	if err != nil {
		return nil, nil, err
	}
	args := append([]string{p.o.PwCLI(), "ssh"}, target...)
	if key != "" {
		env = append([]string{"PW_API_KEY=" + key}, pwhome.Env(key)...)
	}
	return append(args, site), env, nil
}

// InteractiveCommand is a login shell on a site as one ssh (or pw ssh)
// call, not started, for the Studio's terminal. Unlike Command it asks for
// a tty and never runs in batch mode, so the remote shell reads keys as a
// person types them. A site reached over pw ssh runs with the viewer's own
// platform key in PW_API_KEY; a plain ssh site runs as the Studio's own
// user, with the keys and ~/.ssh/config that user has.
//
// dir, when set, is the folder the shell starts in on an ssh site: the
// login runs a cd there, then the person's own login shell. pw ssh gives a
// command no tty, so a cluster's shell is moved there by TypeCd once it is
// up.
func (p *Pool) InteractiveCommand(site, key, dir string) (*exec.Cmd, error) {
	if prog := p.o.Getenv("STUDIO_REMOTE_SPAWN"); prog != "" {
		args := []string{site}
		if dir != "" {
			args = append(args, dir)
		}
		cmd := exec.Command(prog, args...)
		cmd.Env = append(append(os.Environ(), "PW_API_KEY="+key), pwhome.Env(key)...)
		return cmd, nil
	}
	if IsSSH(site) {
		h, err := ParseSSHSite(site)
		if err != nil {
			return nil, err
		}
		if h == nil {
			return nil, apierr.New(400, "%s is not an ssh site", site)
		}
		argv := append([]string{"-tt"}, h.Options...)
		argv = append(argv, "-o", "ServerAliveInterval=30")
		argv = append(argv, p.ControlArgs(*h)...)
		if h.Port != 0 {
			argv = append(argv, "-p", strconv.Itoa(h.Port))
		}
		argv = append(argv, h.Destination)
		if dir != "" {
			// A cd that fails says why, and the shell starts anyway.
			argv = append(argv, "cd -- "+ShQuote(dir)+`; exec "${SHELL:-/bin/sh}" -l`)
		}
		return exec.Command("ssh", argv...), nil
	}
	// The same flags as any pw ssh: without a key, the context of pw's on
	// the Studio's platform, so the terminal never takes pw's current
	// sign-in to it from another platform.
	target, err := p.pwTarget(key)
	if err != nil {
		return nil, err
	}
	args := append([]string{"ssh"}, target...)
	cmd := exec.Command(p.o.PwCLI(), append(args, site)...)
	// Without a key of its own the CLI uses its own sign-in.
	if key != "" {
		cmd.Env = append(append(os.Environ(), "PW_API_KEY="+key), pwhome.Env(key)...)
	}
	return cmd, nil
}

// TypeCd is what a terminal types into a cluster's shell to move it to
// dir: a leading space keeps it out of a shell's history where HISTCONTROL
// asks for that.
func TypeCd(dir string) []byte {
	return []byte(" cd -- " + ShQuote(dir) + "\r")
}

// ShQuote is s as one word of a POSIX shell.
func ShQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ---- hosts that run only gufi_query ----

// SetDirect marks or clears a site whose login, for the key's account,
// runs nothing but gufi_query. It is the account's login that is limited
// (a forced command in its authorized_keys), so one person's mark says
// nothing about another's session on the same site. The marks are kept in
// the index base (directFile), so after a restart the Studio does not try
// a shell there again: the one refused session is the first contact.
func (p *Pool) SetDirect(site, key string, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id := channelID(site, key)
	if p.direct[id] == on {
		return
	}
	if on {
		p.direct[id] = true
	} else {
		delete(p.direct, id)
	}
	p.saveDirectLocked()
}

// asPersonReadingKey marks a context reading the shared library as the
// person it belongs to.
type asPersonReadingKey struct{}

// AsPersonReading is ctx for a reading of the shared library as the
// person: it runs in sessions of its own, apart from those reading the
// person's own libraries with the same key, and the mark of a login that
// runs only gufi_query is never set or read for it, since a refused
// sign-in could be taken for one and would then be kept.
func AsPersonReading(ctx context.Context) context.Context {
	return context.WithValue(ctx, asPersonReadingKey{}, true)
}

func asPersonReading(ctx context.Context) bool {
	return ctx != nil && ctx.Value(asPersonReadingKey{}) != nil
}

// ReadsAsPerson is whether ctx was made by AsPersonReading.
func ReadsAsPerson(ctx context.Context) bool { return asPersonReading(ctx) }

// personChannel ends the channel id of a reading as the person.
const personChannel = "|as-person"

// IsDirect reports whether the site runs only gufi_query for the key's
// account.
func (p *Pool) IsDirect(site, key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.direct[channelID(site, key)]
}

// directFile keeps the marks: each a key's hash and a site, never a key.
const directFile = "remote-direct.json"

func (p *Pool) loadDirect() {
	if p.o.IndexBase == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(p.o.IndexBase, directFile))
	if err != nil {
		return
	}
	var ids []string
	if json.Unmarshal(b, &ids) != nil {
		return
	}
	for _, id := range ids {
		p.direct[id] = true
	}
}

func (p *Pool) saveDirectLocked() {
	if p.o.IndexBase == "" {
		return
	}
	ids := make([]string, 0, len(p.direct))
	for id := range p.direct {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	b, _ := json.Marshal(ids)
	f := filepath.Join(p.o.IndexBase, directFile)
	tmp := f + ".tmp"
	if os.MkdirAll(p.o.IndexBase, 0o755) != nil || os.WriteFile(tmp, b, 0o600) != nil {
		return
	}
	os.Rename(tmp, f)
}

var queryTool = regexp.MustCompile(`(?:^|/)gufi_(?:query|sqlite3)$`)

// NoShell is noShell: why a command other than gufi_query cannot run there.
func NoShell(site string) string {
	return SiteName(site) + " runs only gufi_query for this login (no shell), so this cannot run there."
}

type tailBuf struct {
	b     []byte
	total int
}

func (t *tailBuf) Write(d []byte) (int, error) {
	t.total += len(d)
	t.b = append(t.b, d...)
	if len(t.b) > stderrTail {
		t.b = append([]byte(nil), t.b[len(t.b)-stderrTail:]...)
	}
	return len(d), nil
}

func secs(d time.Duration) int { return int(math.Round(d.Seconds())) }

// unfinished is a command on site that did not finish in timeout, in the
// words of the Studio's other waits (notAnswered): the computer did not
// answer in so many seconds.
func unfinished(site string, timeout time.Duration) error {
	n := secs(timeout)
	unit := "seconds"
	if n == 1 {
		unit = "second"
	}
	return apierr.New(504, "%s did not answer in %d %s", SiteName(site), n, unit)
}

// RunOnce is remoteRunOnce: argv as one ssh (or pw ssh) call with no
// session loop. input, when not nil, is the command's standard input. An
// error is ssh itself failing (exit 255 over plain ssh); a command that ran
// and exited nonzero is a Result with its code.
func (p *Pool) RunOnce(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (Result, error) {
	var out bytes.Buffer
	r, err := p.runOnceTo(ctx, site, key, argv, timeout, input, &out)
	if err == nil {
		r.Stdout = out.String()
		r.Raw = out.Bytes()
	}
	return r, err
}

// RunTo is RunOnce with the command's output written to w as it arrives,
// for a file that must not be held whole here: the same one ssh call,
// timeout and stderr handling, but nothing of the output is kept.
func (p *Pool) RunTo(ctx context.Context, site, key string, argv []string, timeout time.Duration, w io.Writer) (Result, error) {
	return p.runOnceTo(ctx, site, key, argv, timeout, nil, w)
}

func (p *Pool) runOnceTo(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader, w io.Writer) (Result, error) {
	if len(argv) == 0 {
		return Result{}, apierr.New(400, "no command")
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	login := ""
	if asPersonReading(ctx) {
		// On the person's login under way while it is young, else one of
		// its own.
		if login = p.youngLogin(channelID(site, key) + personChannel); login == "" {
			login = newLogin()
		}
	}
	// A wait for another first try there, or a proof of the shared
	// connection, counts in the call's own time.
	began := time.Now()
	wctx, wcancel := context.WithTimeout(ctx, timeout)
	if login == "" {
		p.proveShared(wctx, site, key)
	}
	sock := p.sockFor(site, login)
	t, err := p.startTry(wctx, site, key, sock)
	wcancel()
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return Result{}, unfinished(site, timeout)
		}
		return Result{}, err
	}
	defer t.done()
	if err := ctx.Err(); err != nil {
		// Given up before it started (its time went on what came before):
		// no ssh is started, and nothing is noted of the host.
		return Result{}, err
	}
	if t != nil {
		// The try holds other logins there only until the login is known
		// to be taken: at the first byte the command writes, or once the
		// call has run longer than a refused login can.
		hold := time.AfterFunc(time.Duration(tryHold.Load()), t.done)
		defer hold.Stop()
		w = &firstByte{w: w, f: func() {
			p.noteReached(site, key)
			t.through()
		}}
	}
	// What comes on the shared connection shows it works (stale.go); a
	// call that rode on its live master and heard nothing marks it.
	var heard atomic.Bool
	var hear func()
	shared := ""
	if login == "" {
		shared = sock
	}
	if shared != "" {
		note := p.heardOn(shared)
		hear = func() {
			heard.Store(true)
			note()
		}
		w = &heardWriter{w: w, f: hear}
	}
	least, aw := silentMin, currentAskWaits()
	silent := func(sent time.Time) {
		if t != nil && t.rider && !heard.Load() {
			p.noteSilent(shared, sent, least)
		}
	}
	// What is left of the call's time; it is said as the whole.
	left := max(timeout-time.Since(began), time.Second)
	cmd, err := p.spawnLogin(site, key, DirectCommand(argv), login)
	if err != nil {
		return Result{}, apierr.New(502, "%s", siteSaid(site, err.Error()))
	}
	var errb tailBuf
	// Held: a kill lets go of the streams, which the master of a shared
	// connection to a computer that froze holds for 90 s more.
	h := Hold(cmd)
	h.Stdout, h.Stderr = w, &errb
	if hear != nil {
		h.Stderr = &heardWriter{w: &errb, f: hear}
	}
	if input != nil {
		h.Stdin = input
	}
	sent := time.Now()
	if err := h.Start(); err != nil {
		return Result{}, apierr.New(502, "%s", siteSaid(site, err.Error()))
	}
	done := make(chan error, 1)
	go func() { done <- h.Wait() }()
	// A call still waiting with nothing heard marks the connection as it
	// does at its end, so a press meanwhile proves it (stale.go).
	quiet := time.AfterFunc(least, func() { silent(sent) })
	defer quiet.Stop()
	// A call riding on a live master that hears nothing while the master
	// does not answer ends in a time of its own (answer.go).
	cut := make(chan time.Duration, 1)
	if t != nil && t.rider && shared != "" && aw.worth(left) {
		watching := make(chan struct{})
		defer close(watching)
		go p.watchAnswer(site, shared, sent, aw, watching, func(waited time.Duration) { cut <- waited })
	}
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case <-done:
	case <-cut:
		h.Kill()
		<-done
		silent(sent)
		// Said as the whole wait, a proof before it included.
		return Result{}, notAnswered(site, time.Since(began))
	case <-timer.C:
		h.Kill()
		<-done
		silent(sent)
		return Result{}, unfinished(site, timeout)
	case <-ctx.Done():
		h.Kill()
		<-done
		silent(sent)
		return Result{}, ctx.Err()
	}
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	stderr := QuietStderr(string(errb.b))
	if code == 255 && IsSSH(site) && shared != "" && !heard.Load() && muxLost.MatchString(stderr) {
		// The master it rode on went under it: ended by a proof (stale.go)
		// or by itself. Not a computer that did not answer, so nothing is
		// noted of it, and the person's next press goes over a new one.
		return Result{}, connectionEnded(site)
	}
	if code == 255 && IsSSH(site) {
		last := lastLine(stderr)
		if last == "" {
			last = "the ssh connection failed"
		}
		err := apierr.New(502, "%s", siteSaid(site, last))
		p.noteUnreached(site, key, err)
		return Result{}, err
	}
	if !IsSSH(site) && code != 0 && unreachedSaid(site, code, stderr) {
		p.noteUnreached(site, key, apierr.New(502, "%s", siteSaid(site, lastLine(stderr))))
	} else {
		p.noteReached(site, key)
		t.through()
	}
	return Result{Code: code, Stderr: stderr, StderrCut: errb.total > len(errb.b)}, nil
}

// tryHold is how long a first try at a system holds its other logins at
// most: longer than a refused login takes (ssh's ConnectTimeout is 15 s).
var tryHold atomic.Int64

func init() { tryHold.Store(int64(30 * time.Second)) }

// SetTryHoldForTests sets tryHold, and gives back what puts it back.
func SetTryHoldForTests(d time.Duration) (restore func()) {
	was := tryHold.Swap(int64(d))
	return func() { tryHold.Store(was) }
}

// firstByte is w, calling f once at the first byte written to it.
type firstByte struct {
	w    io.Writer
	f    func()
	once sync.Once
}

func (b *firstByte) Write(p []byte) (int, error) {
	if len(p) > 0 {
		b.once.Do(b.f)
	}
	return b.w.Write(p)
}

// heardWriter is w, calling f at each write.
type heardWriter struct {
	w io.Writer
	f func()
}

func (b *heardWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		b.f()
	}
	return b.w.Write(p)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

var refusedRe = regexp.MustCompile(`(?i)bash[:,]? .*(?:not found|No such file)|command not found|restricted|not allowed|not permitted|only gufi_query`)

func refusedLoop(site string, code int, stderr string) bool {
	if IsSSH(site) {
		return code != -1 && code != 255
	}
	return refusedRe.MatchString(stderr)
}

// ---- sessions ----

type pending struct {
	id uint64
	// began: when the request was asked for, a proof and a session's
	// opening included.
	began   time.Time
	argv    []string
	timeout time.Duration
	ch      chan pendingResult
	timer   *time.Timer
	sent    time.Time
	// wrote is closed once the request is written to the session.
	wrote chan struct{}
	// again: a person's reading made again after its session lost its
	// folder (goneOnceKey); a second loss rests the account.
	again bool
	// acts is what the request may try (Carry), on a context of its own:
	// a request run once instead of in the session tries as it would.
	acts context.Context
}

// carry is a context for the request run on its own, with what it may
// try.
func (pd *pending) carry() context.Context {
	if pd.acts == nil {
		return context.Background()
	}
	return pd.acts
}

// answerSettle is how long an answer to a request waits for the request's
// write to finish: an account that answers what it has not read yet is
// dropped with its session, and a write that has passed into the pipe
// has only to be noted.
var answerSettle = time.Second

// stopAfter is how long a command runs before giving up on it ends its
// session, which stops it on the host. One given up on sooner finishes
// there and its answer is dropped, which costs less than a new session.
var stopAfter = time.Second

// stopGrace is how long a person's reading past its time limit has to end
// on the host after its stop line before its session is dropped.
var stopGrace = 5 * time.Second

// writeGrace is how long a request given up on may still take to be
// written before its session is dropped, as a system that stopped reading
// holds the write; and so for a person's stop line.
var writeGrace = 5 * time.Second

// stopLine is the loop's line that stops pd on the host.
func stopLine(pd *pending) []byte { return []byte("!k " + strconv.FormatUint(pd.id, 10) + "\n") }

type pendingResult struct {
	r   Result
	err error
}

// deliver hands a request its answer once: a timeout and a late answer
// may both try.
func deliver(pd *pending, r pendingResult) {
	select {
	case pd.ch <- r:
	default:
	}
}

type channel struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	outs  []io.Closer // its output and error streams, as kill closes them
	// site and key it was opened for, which an answer says are reached,
	// and the try it is there (tryLocked), ended as it starts or ends.
	site, key string
	try       *try
	// wlock, held by whoever writes, keeps the queue's order and the order
	// requests are written in the same: answers are matched to the queue
	// first in, first out. Its wait can be given up on (lockWrite).
	wlock chan struct{}

	mu    sync.Mutex
	queue []*pending
	// picked counts requests pick has handed this session that Run has
	// not queued yet, so they count as busy (Node picks and queues in one
	// step, so it has no such gap).
	picked  int
	last    time.Time
	stderr  string
	dead    bool
	started bool
	// ready is closed once the session has said it runs (readyLine or an
	// answer) or has ended.
	ready     chan struct{}
	readyOnce sync.Once
	// killed: a command outlived its timeout and the session is being
	// ended; no new request goes to it.
	killed bool
	// unanswered: it was ended because its master found the computer
	// not answering (answer.go); the requests on it are told so.
	unanswered bool
	// renewed: it was ended with its connection, which a proof found
	// dead (stale.go endDead).
	renewed bool
	// loud: a person's session dropped for printing too much of its own
	// (readPersonLine).
	loud bool
	// For a person's session: noise, all it has sent on either stream
	// that is no answer waited for (personNoiseMax); heard, when it last
	// sent anything; rest, its account and system (Pool.rests).
	noise int
	heard time.Time
	rest  string
	// For a person's session: its login, when it began, and retiring once
	// it is past personAge: no new request goes to it, and it ends when
	// the last on it is answered.
	login    string
	born     time.Time
	retiring bool
	// freed, for a person's session, says a reading may now have it.
	freed func()
	// ended, for a person's login that ended on its own before it said it
	// runs, is what the readings on it are told, set before ready is
	// closed: a reading given the session that is queued only after it
	// ended is told the same (sendOn), and opens no second login.
	ended error
	// shared is the socket of the shared connection the session rides
	// on, "" for none (a person's login, logins that share nothing);
	// heardNs, when it last sent anything, in Unix nanoseconds
	// (stale.go).
	shared  string
	heardNs atomic.Int64
}

// silentSince marks the shared connection c rides on silent where c has
// sent nothing since sent, a request's start (stale.go).
func (p *Pool) silentSince(c *channel, sent time.Time, least time.Duration) {
	if c.shared != "" && c.heardNs.Load() < sent.UnixNano() {
		p.noteSilent(c.shared, sent, least)
	}
}

// sessionHeard is a kept session's stream, which marks each time it sends
// anything, for the session and its shared connection.
type sessionHeard struct {
	r    io.Reader
	ch   *channel
	note func()
}

func (h sessionHeard) Read(b []byte) (int, error) {
	n, err := h.r.Read(b)
	if n > 0 {
		h.ch.heardNs.Store(time.Now().UnixNano())
		h.note()
	}
	return n, err
}

// endIfRetiredLocked marks a retiring session with nothing on it killed,
// and says whether to end it; c.mu is held.
func (c *channel) endIfRetiredLocked() bool {
	if c.retiring && !c.killed && !c.dead && len(c.queue) == 0 && c.picked == 0 {
		c.killed = true
		return true
	}
	return false
}

// freeLocked is the channel a person's reading waiting for a session
// waits on; p.mu is held.
func (p *Pool) freeLocked() <-chan struct{} { return p.freed }

// signalFree wakes the person's readings waiting for a session.
func (p *Pool) signalFree() {
	p.mu.Lock()
	close(p.freed)
	p.freed = make(chan struct{})
	p.mu.Unlock()
}

func (c *channel) sayFree() {
	if c.freed != nil {
		c.freed()
	}
}

// retire takes c, a person's session past its login's age, from new
// requests, and ends it now if nothing is on it.
func (c *channel) retire() {
	c.mu.Lock()
	c.retiring = true
	end := c.endIfRetiredLocked()
	c.mu.Unlock()
	if end {
		c.kill()
	}
}

func (c *channel) markReady() {
	c.readyOnce.Do(func() {
		close(c.ready)
		c.sayFree()
	})
}

// lockWrite takes the session's write lock, or gives up when stop is
// closed first.
func (c *channel) lockWrite(stop <-chan struct{}) bool {
	select {
	case c.wlock <- struct{}{}:
		return true
	case <-stop:
		return false
	}
}

func (c *channel) unlockWrite() { <-c.wlock }

// writeWithin writes b to the session's input, after any request being
// written, and reports whether that was done within d. A system that stops
// reading holds the write; the caller then drops the session, which closes
// the input and so ends the write (and any behind it).
func (c *channel) writeWithin(b []byte, d time.Duration) bool {
	done, stop := make(chan struct{}), make(chan struct{})
	go func() {
		if !c.lockWrite(stop) {
			return
		}
		defer close(done)
		defer c.unlockWrite()
		c.mu.Lock()
		live := !c.dead && !c.killed
		c.mu.Unlock()
		if live {
			c.stdin.Write(b)
		}
	}()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		close(stop)
		return false
	}
}

// kill ends the session. Its input is closed first, which the loop on
// the host reads as the end: it stops the command it runs and exits.
//
// Its output and error streams are closed letGo later, if they have not
// ended by then: the master of a shared connection to a computer that
// froze holds them for 90 s more, and the session's end (fail) waits for
// them.
func (c *channel) kill() {
	if c.stdin != nil {
		c.stdin.Close()
	}
	if c.cmd.Process != nil {
		c.cmd.Process.Kill()
	}
	if outs := c.outs; len(outs) > 0 {
		time.AfterFunc(letGo, func() {
			for _, o := range outs {
				if o != nil {
					o.Close()
				}
			}
		})
	}
}

func (p *Pool) dropLocked(id string, ch *channel) {
	var keep []*channel
	for _, c := range p.channels[id] {
		if c != ch {
			keep = append(keep, c)
		}
	}
	if len(keep) > 0 {
		p.channels[id] = keep
	} else {
		delete(p.channels, id)
	}
}

var answerRe = regexp.MustCompile(`^(\d+) o(\S*) e(\S*)$`)

func (p *Pool) open(id, site, key string, t *try, login string) (*channel, error) {
	boot := BootstrapCommand(site)
	person := strings.HasSuffix(id, personChannel)
	if person {
		boot = bootstrap(site, personLoop)
		if login == "" {
			login = newLogin()
		}
	}
	born := time.Now()
	cmd, err := p.spawnLogin(site, key, boot, login)
	if err != nil {
		return nil, err
	}
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return nil, apierr.New(502, "%s", siteSaid(site, err.Error()))
	}
	ch := &channel{cmd: cmd, stdin: stdin, outs: []io.Closer{stdout, stderr}, site: site, key: key, try: t, last: time.Now(), ready: make(chan struct{}), wlock: make(chan struct{}, 1), login: login, born: born, heard: born}
	if person {
		ch.freed = p.signalFree
		ch.rest = id
	} else if t != nil && login == "" {
		ch.shared = t.sock
	}
	var errIn io.Reader = stderr
	if ch.shared != "" {
		errIn = sessionHeard{stderr, ch, p.heardOn(ch.shared)}
	}
	// tooLoud drops a person's session that has sent too much of its own:
	// every request on it fails, and whatever the login left writing has
	// its next write refused, as neither stream is read further.
	tooLoud := func() {
		ch.kill()
		stdout.Close()
		stderr.Close()
	}
	if person {
		time.AfterFunc(max(p.personAge()-time.Since(born), 0), ch.retire)
	}
	errDone := make(chan struct{})
	go func() {
		defer close(errDone)
		buf := make([]byte, 4096)
		for {
			n, err := errIn.Read(buf)
			if n > 0 {
				ch.mu.Lock()
				ch.stderr += string(buf[:n])
				if len(ch.stderr) > 2000 {
					ch.stderr = ch.stderr[len(ch.stderr)-2000:]
				}
				over := false
				if person {
					ch.heard = time.Now()
					ch.noise += n
					over = ch.noise > personNoiseMax && !ch.killed
					if over {
						ch.killed, ch.loud = true, true
					}
				}
				ch.mu.Unlock()
				if over {
					tooLoud()
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	max := personAnswerMax
	go func() {
		var in io.Reader = stdout
		if person {
			// Whatever comes shows the login is alive, a line or not.
			in = heardReader{stdout, ch}
		} else if ch.shared != "" {
			in = sessionHeard{stdout, ch, p.heardOn(ch.shared)}
		}
		r := bufio.NewReaderSize(in, 64<<10)
		why := ""
		ready := false
		// blank: the length of the line before, where it was empty: the
		// loop's own newline before an answer is not counted.
		blank := 0
		for {
			var line string
			var err error
			if person {
				ch.mu.Lock()
				noise := ch.noise
				ch.mu.Unlock()
				line, err = readPersonLine(r, max, ready, noise)
				if err == nil || err == io.EOF {
					// Everything that is not the first ready line or an
					// answer to a request on the session counts as noise.
					counted := 0
					t := strings.TrimSpace(line)
					switch {
					case line == "":
					case !ready && t == readyLine:
						ready = true
						p.answer(ch, t)
					case ready && t != readyLine && answerRe.MatchString(t) && p.answer(ch, t):
						counted = -blank
					default:
						counted = len(line)
					}
					blank = 0
					if line != "" && t == "" {
						blank = len(line)
					}
					ch.mu.Lock()
					if line != "" {
						ch.heard = time.Now()
					}
					ch.noise += counted
					if ch.noise > personNoiseMax {
						err = errPrintsTooMuch
					}
					ch.mu.Unlock()
				}
			} else {
				line, err = readLine(r, 0)
			}
			if err == errAnswerTooLong || err == errPrintsTooMuch {
				// Not held here: the session is dropped, and every
				// request on it fails.
				why = "an answer larger than the Studio takes"
				ch.mu.Lock()
				ch.killed = true
				// A line past the cap with nothing asked on the session
				// is the login's own, as one that is no answer.
				ch.loud = ch.loud || err == errPrintsTooMuch || (person && len(ch.queue) == 0)
				ch.mu.Unlock()
				tooLoud()
				break
			}
			if !person && line != "" && strings.HasSuffix(line, "\n") {
				p.answer(ch, strings.TrimSpace(line))
			}
			if err != nil {
				break
			}
		}
		<-errDone
		werr := cmd.Wait()
		code := -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		_ = werr
		if why == "" {
			why = fmt.Sprintf("the ssh session ended (%d)", code)
		}
		p.fail(id, site, key, ch, why, code)
	}()
	return ch, nil
}

// heardReader is a person's session's stdout, which marks when it last
// sent anything.
type heardReader struct {
	r  io.Reader
	ch *channel
}

func (h heardReader) Read(b []byte) (int, error) {
	n, err := h.r.Read(b)
	if n > 0 {
		h.ch.mu.Lock()
		h.ch.heard = time.Now()
		h.ch.mu.Unlock()
	}
	return n, err
}

// personAnswerMax is the most one answer of a person's session may hold,
// as sent: the largest honest one is a download of the largest file the
// Studio sends (search.DownloadMax, 50 MB), 66.7 MB as sent. A label walk
// is about 140 bytes a row of it (3,000 labelled files, 416 KB), a listing
// of one folder about 76 bytes an entry (200,000 entries, 15.2 MB).
var personAnswerMax = 68 << 20

var errAnswerTooLong = errors.New("an answer past the most the Studio takes")

// What a person's session may send of its own before it is dropped: at
// most personNoiseMax in all of what is no answer waited for, on either
// stream (a site's banner and what startup files print, of which the
// longest plausible is a few KB and 20 KB at the most; answers nobody
// asked for; the ready line again; a job the startup files left
// printing), and once the loop runs no line that is no answer longer
// than personNoiseLineMax.
const (
	personNoiseLineMax = 64 << 10
	personNoiseMax     = 1 << 20
)

var errPrintsTooMuch = errors.New("the login printed too much")

// ErrLoginPrintsTooMuch is a person's reading whose session was dropped
// because its login printed too much of its own.
var ErrLoginPrintsTooMuch = errors.New("the login prints too much")

// loudError is ErrLoginPrintsTooMuch, in the sentence a person is shown.
type loudError struct{ ae *apierr.Error }

func (e loudError) Error() string        { return e.ae.Error() }
func (e loudError) Unwrap() error        { return e.ae }
func (e loudError) Is(target error) bool { return target == ErrLoginPrintsTooMuch }

func loginTooLoud(site string) error {
	return loudError{apierr.New(502, "Your account's login on %s prints too much for the Studio to read: look at the system's login banner and at startup files, such as .bashrc and .profile, for anything that prints.", SiteName(site))}
}

// answerHead is how an answer begins: a line past personNoiseLineMax is
// one only if its first personNoiseLineMax bytes are the start of one,
// wherever they end: in the code, the output, or the error text.
var answerHead = regexp.MustCompile(`^\d{1,20}( (o[A-Za-z0-9+/=]*( (e[A-Za-z0-9+/=]*)?)?)?)?$`)

// readPersonLine is readLine for a person's session: errPrintsTooMuch
// past personNoiseMax before the ready line (noise, what the session has
// sent of its own so far), or for a line after it that is no answer and
// is longer than personNoiseLineMax, as soon as that shows;
// errAnswerTooLong past max (personAnswerMax as the session opened).
func readPersonLine(r *bufio.Reader, max int, ready bool, noise int) (string, error) {
	var buf []byte
	looked := false
	for {
		frag, err := r.ReadSlice('\n')
		if len(buf)+len(frag) > max {
			return "", errAnswerTooLong
		}
		buf = append(buf, frag...)
		if !ready && noise+len(buf) > personNoiseMax {
			return "", errPrintsTooMuch
		}
		if ready && !looked && len(buf) > personNoiseLineMax {
			looked = true
			if !answerHead.Match(buf[:personNoiseLineMax]) {
				return "", errPrintsTooMuch
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return string(buf), err
	}
}

// readLine is the next line of r, at most max bytes (0: any length).
func readLine(r *bufio.Reader, max int) (string, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if max > 0 && len(buf)+len(frag) > max {
			return "", errAnswerTooLong
		}
		buf = append(buf, frag...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return string(buf), err
	}
}

// answer takes a line of a session: the ready line, or an answer to the
// request first in its queue. It says whether the line was either.
func (p *Pool) answer(ch *channel, line string) bool {
	if line == readyLine {
		ch.mu.Lock()
		ch.started = true
		ch.mu.Unlock()
		p.noteReached(ch.site, ch.key)
		ch.try.through()
		if ch.rest != "" {
			// A login begun since the first refusal of the run ends it;
			// an older one says nothing of whether a login is taken now.
			p.mu.Lock()
			if r, ok := p.refused[ch.rest]; ok && ch.born.After(r.since) {
				delete(p.refused, ch.rest)
			}
			p.mu.Unlock()
		}
		ch.markReady()
		return true
	}
	m := answerRe.FindStringSubmatch(line)
	if m == nil {
		return false // a login banner or motd before the loop starts
	}
	ch.mu.Lock()
	first := !ch.started
	ch.started = true
	defer ch.markReady()
	if first {
		defer ch.try.through()
		defer p.noteReached(ch.site, ch.key)
	}
	if len(ch.queue) == 0 {
		ch.mu.Unlock()
		return false
	}
	pd := ch.queue[0]
	ch.mu.Unlock()
	select {
	case <-pd.wrote:
	case <-time.After(answerSettle):
		// An answer to what it has not read: the session's answers can no
		// longer be matched to its requests, and its write holds the
		// session. Dropped, which ends the write.
		ch.mu.Lock()
		ch.killed = true
		ch.mu.Unlock()
		ch.kill()
		return false
	}
	ch.mu.Lock()
	if len(ch.queue) == 0 || ch.queue[0] != pd {
		ch.mu.Unlock()
		return false
	}
	ch.queue = ch.queue[1:]
	end := ch.endIfRetiredLocked()
	ch.mu.Unlock()
	if end {
		defer ch.kill()
	}
	defer ch.sayFree()
	pd.timer.Stop()
	raw, _ := base64.StdEncoding.DecodeString(m[2])
	e, _ := base64.StdEncoding.DecodeString(m[3])
	code, _ := strconv.Atoi(m[1])
	if ch.rest != "" {
		// A good answer ends the account's rest on the system, from a
		// session whose login began after the rest did: an older one says
		// nothing of whether a new login is taken.
		p.mu.Lock()
		if r, ok := p.rests[ch.rest]; ok && ch.born.After(r.since) {
			delete(p.rests, ch.rest)
		}
		p.mu.Unlock()
	}
	deliver(pd, pendingResult{r: Result{Code: code, Stdout: string(raw), Raw: raw, Stderr: string(e), StderrCut: len(e) >= stderrTail}})
	return true
}

// endHeld, where set, is called with the pool as a session's end is
// noted, before what it means for the account is settled: tests hold the
// end there.
var endHeld atomic.Pointer[func(*Pool)]

// pickHeld, where set, is called with the pool and the session a person's
// reading was given, between the pick and the queue: tests hold the
// reading there.
var pickHeld atomic.Pointer[func(*Pool, *channel)]

func (p *Pool) fail(id, site, key string, ch *channel, why string, code int) {
	// Last, once what the end means is set (noteUnreached), without ch.mu.
	defer ch.try.done()
	ch.mu.Lock()
	if ch.dead {
		ch.mu.Unlock()
		return
	}
	ch.dead = true
	// Requests waiting for the session to open look again once the
	// host's mark is set.
	defer ch.markReady()
	defer ch.sayFree()
	// The session stays among the account's until what its end means is
	// settled (a rest set, or none): a person's reading meanwhile waits
	// for it, and opens no login (pickPerson).
	defer func() {
		p.mu.Lock()
		p.dropLocked(id, ch)
		p.mu.Unlock()
	}()
	waiting := ch.queue
	ch.queue = nil
	started := ch.started
	stderr := ch.stderr
	ch.mu.Unlock()
	if f := endHeld.Load(); f != nil {
		(*f)(p)
	}
	said := ""
	for _, l := range strings.Split(strings.TrimSpace(QuietStderr(stderr)), "\n") {
		if l != "" {
			said = l
		}
	}
	if !started && !strings.HasSuffix(id, personChannel) && refusedLoop(site, code, stderr) {
		// The login was taken (the account runs gufi_query alone): what a
		// try there was told before is over.
		p.noteReached(site, key)
		ch.try.through()
		p.SetDirect(site, key, true)
		for _, pd := range waiting {
			pd.timer.Stop()
			if queryTool.MatchString(pd.argv[0]) {
				go func(pd *pending) {
					r, err := p.RunOnce(pd.carry(), site, key, pd.argv, pd.timeout, nil)
					deliver(pd, pendingResult{r, err})
				}(pd)
			} else {
				deliver(pd, pendingResult{err: apierr.New(409, "%s", NoShell(site))})
			}
		}
		return
	}
	if said == "" {
		said = why
	}
	gone := strings.HasSuffix(id, personChannel) && strings.Contains(stderr, loopGone)
	folder := ""
	if m := goneFolder.FindStringSubmatch(stderr); m != nil {
		folder = m[1]
	}
	ch.mu.Lock()
	loud, killed, unanswered, renewed := ch.loud, ch.killed, ch.unanswered, ch.renewed
	ch.mu.Unlock()
	if loud {
		p.setRest(id, loginTooLoud(site))
	}
	if gone {
		// A reading that lost its session's folder a second time is told
		// to look at the folder (run), and the account rests.
		for _, pd := range waiting {
			if pd.again {
				p.setRest(id, LoopFolderGone(site, folder))
				break
			}
		}
	}
	loginErr := apierr.New(502, "%s", siteSaid(site, said))
	if !started && !killed && !loud && !gone && unreachedSaid(site, code, stderr) {
		// Set before the session's waiters look again (markReady).
		p.noteUnreached(site, key, loginErr)
	}
	if strings.HasSuffix(id, personChannel) && !started && !killed && !loud && !gone {
		// A login that ended on its own before its ready line (refused,
		// or failing): from the second in a row, the account rests on
		// the system, so readings at once do not make one login each
		// where a system locks an account after a few refused logins.
		p.mu.Lock()
		r, ok := p.refused[id]
		if !ok {
			r.since = time.Now()
		}
		r.n++
		p.refused[id] = r
		again := r.n >= 2
		p.mu.Unlock()
		if again {
			p.setRest(id, loginErr)
		}
	}
	if strings.HasSuffix(id, personChannel) && !started && !killed && !loud && !gone && !unanswered && !renewed {
		ch.mu.Lock()
		ch.ended = loginErr
		ch.mu.Unlock()
	}
	for _, pd := range waiting {
		pd.timer.Stop()
		if loud {
			deliver(pd, pendingResult{err: loginTooLoud(site)})
			continue
		}
		if gone {
			deliver(pd, pendingResult{err: loopGoneError{folder}})
			continue
		}
		if unanswered {
			// Behind a request its master found not answering: so was
			// this one, for as long as it waited.
			deliver(pd, pendingResult{err: notAnswered(site, time.Since(pd.began))})
			continue
		}
		if renewed {
			// Its session went with a connection a proof found dead
			// (stale.go): the person's next press goes over the new one.
			deliver(pd, pendingResult{err: connectionEnded(site)})
			continue
		}
		deliver(pd, pendingResult{err: loginErr})
	}
}

func channelID(site, key string) string {
	return KeyID(key) + "|" + site
}

// Live reports whether a session with the site is open, so that a request
// there makes no connection.
func (p *Pool) Live(site, key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.channels[channelID(site, key)] {
		c.mu.Lock()
		dead := c.dead || c.killed
		c.mu.Unlock()
		if !dead {
			return true
		}
	}
	return false
}

// Open reports whether something short may run on site without a try to sign
// in: a session there is open (Live), or over plain ssh the shared
// connection is, which a call run once leaves behind. free is whether no
// session there is busy with something else, which a command now would open
// another beside. It opens nothing.
func (p *Pool) Open(site, key string) (open, free bool) {
	p.mu.Lock()
	for _, c := range p.channels[channelID(site, key)] {
		c.mu.Lock()
		if !c.dead && !c.killed {
			open = true
			free = free || c.started && len(c.queue)+c.picked == 0
		}
		c.mu.Unlock()
	}
	p.mu.Unlock()
	if open {
		return open, free
	}
	if h, err := ParseSSHSite(site); err != nil || h == nil || len(p.ControlArgs(*h)) == 0 {
		return false, false
	}
	check, err := p.sshBase(site, "-O", "check")
	open = err == nil && p.o.SSHLocal(check, 5*time.Second).Code == 0
	return open, open
}

// pick is a session for the next request: an idle one, else a new one
// while the host has fewer than the pool's most, else the shortest queue.
func (p *Pool) pick(ctx context.Context, id, site, key string, limit <-chan time.Time) (*channel, error) {
	if strings.HasSuffix(id, personChannel) {
		return p.pickForPerson(ctx, id, site, key, limit)
	}
	// The socket a new session would ride on, looked up outside the
	// pool's lock (one ssh -G per site now and then).
	sock := p.sockFor(site, "")
	for {
		c, wait, err := p.pickNow(ctx, id, site, key, sock)
		if wait == nil {
			return c, err
		}
		// A request waits for a session still opening no longer than it
		// is asked for, or its time limit.
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-limit:
			return nil, errLimit
		}
		if p.IsDirect(site, key) {
			return nil, errNowDirect
		}
	}
}

// pickForPerson is pick for a person's reading: a session of theirs with
// nothing on it, so each carries one reading at a time. What waits, waits
// here, in the order asked, within its limit and its caller's, and a
// session is picked as the reading starts, so its login's age is looked
// at then; a reading given up on while it waits is never sent.
func (p *Pool) pickForPerson(ctx context.Context, id, site, key string, limit <-chan time.Time) (*channel, error) {
	me := &turn{}
	p.mu.Lock()
	me.closes = p.closes
	p.turns[id] = append(p.turns[id], me)
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		q := p.turns[id]
		for i, x := range q {
			if x == me {
				q = append(q[:i:i], q[i+1:]...)
				break
			}
		}
		if len(q) == 0 {
			delete(p.turns, id)
		} else {
			p.turns[id] = q
		}
		p.mu.Unlock()
		p.signalFree()
	}()
	look := time.NewTicker(50 * time.Millisecond)
	defer look.Stop()
	for {
		c, wait, err := p.pickPerson(ctx, id, site, key, me)
		if wait == nil {
			return c, err
		}
		select {
		case <-wait:
		case <-look.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-limit:
			return nil, errLimit
		}
	}
}

// personOpenLimit is how long a person's login that has not started may
// show nothing at all, on either stream, before it is dropped and another
// may open. A slow login that prints as it goes is bounded by its age and
// by personNoiseMax.
var personOpenLimit = 30 * time.Second

// errPoolClosed is a reading that waited for a session as the pool closed.
var errPoolClosed = apierr.New(503, "the Studio is stopping")

// rest is a pause after a person's session was dropped for printing too
// much or for losing its folder, or after the second login in a row that
// ended before its ready line: until is when it ends, step how long it
// was, since when it began, err what readings meanwhile are told at once.
type rest struct {
	until time.Time
	step  time.Duration
	since time.Time
	err   error
}

// refusals counts a person's logins in a row on a system that ended
// before their ready line, since the first of them.
type refusals struct {
	n     int
	since time.Time
}

// restingError is a reading told the sentence of a rest: err, the reason,
// and when the Studio logs in again.
type restingError struct {
	err  error
	left time.Duration
	ae   *apierr.Error
}

func newRestingError(err error, left time.Duration) restingError {
	status := 502
	var ae *apierr.Error
	if errors.As(err, &ae) {
		status = ae.Status
	}
	return restingError{err, left, apierr.New(status, "%s %s", err.Error(), LogsInAgain(left))}
}

func (e restingError) Error() string   { return e.ae.Message }
func (e restingError) Unwrap() []error { return []error{e.ae, e.err} }

// RestingError is the error of a reading told a rest's sentence: err, the
// reason, and the time left of the rest (for callers' tests).
func RestingError(err error, left time.Duration) error { return newRestingError(err, left) }

// LogsInAgain is the sentence that says when the Studio logs in again,
// after left.
func LogsInAgain(left time.Duration) string {
	n := int(math.Ceil(left.Seconds()))
	if n <= 1 {
		return "The Studio logs in again in 1 second."
	}
	return fmt.Sprintf("The Studio logs in again in %d seconds.", n)
}

// Resting is the reason of a reading told a rest's sentence, and the time
// left of the rest; ok false for any other error.
func Resting(err error) (reason error, left time.Duration, ok bool) {
	var re restingError
	if errors.As(err, &re) {
		return re.err, re.left, true
	}
	return nil, 0, false
}

// setRest starts or lengthens the rest of id's account on its system:
// 1 s, then twice the last, to a minute. A drop while it rests does not
// lengthen it. A good answer ends it (answer).
func (p *Pool) setRest(id string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, now := p.rests[id], time.Now()
	if now.Before(r.until) {
		return
	}
	r.step = min(max(2*r.step, time.Second), time.Minute)
	r.until, r.since, r.err = now.Add(r.step), now, err
	p.rests[id] = r
}

// errNowDirect is a request that waited for the first session to a host,
// which its login refused: Run sends it again as on a host known to run
// only gufi_query.
var errNowDirect = errors.New("the login runs only gufi_query")

// errLimit is a request's time limit reached before it was sent.
var errLimit = errors.New("the time limit was reached")

// pickNow is pick's choice, or a session still opening to wait for: until
// one session to a host has said it runs, no other is opened, so a login
// that runs only gufi_query refuses one session, not one per request.
func (p *Pool) pickNow(ctx context.Context, id, site, key, sock string) (*channel, <-chan struct{}, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var live []*channel
	opening := (*channel)(nil)
	for _, c := range p.channels[id] {
		c.mu.Lock()
		dead := c.dead || c.killed
		started := c.started
		c.mu.Unlock()
		if !dead {
			live = append(live, c)
			if !started && opening == nil {
				opening = c
			}
		}
	}
	take := func(c *channel) *channel {
		c.mu.Lock()
		c.picked++
		c.mu.Unlock()
		return c
	}
	for _, c := range live {
		c.mu.Lock()
		n := len(c.queue) + c.picked
		c.mu.Unlock()
		if n == 0 {
			return take(c), nil, nil
		}
	}
	if onlyOpen(ctx) {
		// Only a session open and started, the least busy; none opened
		// (overopen.go).
		var best *channel
		bestN := -1
		for _, c := range live {
			c.mu.Lock()
			n, started := len(c.queue)+c.picked, c.started
			c.mu.Unlock()
			if started && (bestN < 0 || n < bestN) {
				best, bestN = c, n
			}
		}
		if best == nil {
			return nil, nil, ErrNotOpen
		}
		return take(best), nil, nil
	}
	if opening != nil && len(live) == 1 {
		return nil, opening.ready, nil
	}
	if len(live) < p.poolMax {
		if err := p.mayTryLocked(ctx, gateID(site, key)); err != nil {
			if len(live) > 0 {
				return take(live[0]), nil, nil
			}
			return nil, nil, err
		}
		t, wait := p.tryLocked(site, key, sock)
		if wait != nil {
			if len(live) > 0 {
				return take(live[0]), nil, nil
			}
			return nil, wait, nil
		}
		if err := ctx.Err(); err != nil {
			// Given up: no session is opened for it.
			t.doneLocked()
			return nil, nil, err
		}
		ch, err := p.open(id, site, key, t, "")
		if err != nil {
			t.doneLocked()
			return nil, nil, err
		}
		p.channels[id] = append(live, ch)
		return take(ch), nil, nil
	}
	best, bestN := live[0], -1
	for _, c := range live {
		c.mu.Lock()
		n := len(c.queue) + c.picked
		c.mu.Unlock()
		if bestN < 0 || n < bestN {
			best, bestN = c, n
		}
	}
	return take(best), nil, nil
}

// pickPerson is pickNow for a reading as a person. A session whose login
// is past personAge takes no new reading and ends once what runs on it is
// answered. Past four fifths of it, the next login is opened beside it,
// and readings go to the new one once it is ready, so none waits for a
// login at the change.
func (p *Pool) pickPerson(ctx context.Context, id, site, key string, me *turn) (*channel, <-chan struct{}, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.closes != me.closes {
		return nil, nil, errPoolClosed
	}
	// In a rest no login is opened: a reading takes an idle session that
	// is well, or is told the rest's sentence at once.
	var resting error
	if r, ok := p.rests[id]; ok && time.Now().Before(r.until) {
		resting = newRestingError(r.err, time.Until(r.until))
	}
	// Readings take sessions in the order they were asked for.
	if q := p.turns[id]; resting == nil && len(q) > 0 && q[0] != me {
		return nil, p.freeLocked(), nil
	}
	age := p.personAge()
	var fresh, stale []*channel
	var opening *channel
	young := 0
	// ending: a session ended, or dropped for printing too much, whose
	// end is not settled yet: it may rest the account, so no login is
	// opened until it is (fail). A login that hung, a command past its
	// limit and a retiring session rest nothing: another opens at once.
	ending := false
	for _, c := range p.channels[id] {
		c.mu.Lock()
		ending = ending || c.dead || (c.killed && c.loud)
		gone := c.dead || c.killed || c.retiring
		started, old := c.started, time.Since(c.born)
		hung := !gone && !started && time.Since(c.heard) >= personOpenLimit
		if hung {
			c.killed = true
		}
		c.mu.Unlock()
		switch {
		case hung:
			// A login that does not start within its own limit is
			// dropped, so another may open.
			c.kill()
		case gone:
		case old >= age:
			c.retire()
		case old >= age*4/5:
			if started {
				stale = append(stale, c)
			}
		case !started:
			young++
			if opening == nil {
				opening = c
			}
		default:
			young++
			fresh = append(fresh, c)
		}
	}
	idle := func(c *channel) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.queue) == 0 && c.picked == 0
	}
	take := func(c *channel) *channel {
		c.mu.Lock()
		c.picked++
		c.mu.Unlock()
		return c
	}
	for _, c := range fresh {
		if idle(c) {
			return take(c), nil, nil
		}
	}
	if resting != nil {
		for _, c := range stale {
			if idle(c) {
				return take(c), nil, nil
			}
		}
		if len(fresh)+len(stale) > 0 {
			// Its sessions that are well are busy: it waits for one, and
			// is told the rest's sentence where they end meanwhile.
			return nil, p.freeLocked(), nil
		}
		return nil, nil, resting
	}
	keep := func(ch *channel) {
		var all []*channel
		for _, c := range p.channels[id] {
			c.mu.Lock()
			if !c.dead && !c.killed {
				all = append(all, c)
			}
			c.mu.Unlock()
		}
		p.channels[id] = append(all, ch)
	}
	gate := p.mayTryLocked(ctx, gateID(site, key))
	if gate != nil && opening == nil && len(fresh)+len(stale) == 0 {
		return nil, nil, gate
	}
	var t *try
	mayOpen := gate == nil && opening == nil && young < p.poolMax && !ending
	// A person's new login has a connection of its own, which no master
	// is on yet: it is a try where another try there is under way or
	// none of the system's logins can ride (tryLocked).
	login := ""
	if mayOpen {
		login = newLogin()
		var wait <-chan struct{}
		if t, wait = p.tryLocked(site, key, p.sockFor(site, login)); wait != nil {
			// Another login there is the try: a session of theirs takes
			// the reading meanwhile, or it waits for the try.
			if len(fresh)+len(stale) == 0 {
				return nil, wait, nil
			}
			mayOpen = false
		}
	}
	if mayOpen && ctx.Err() != nil {
		// Given up: no login is opened for it.
		t.doneLocked()
		if len(fresh)+len(stale) == 0 {
			return nil, nil, ctx.Err()
		}
		mayOpen = false
	}
	if mayOpen {
		ch, err := p.open(id, site, key, t, login)
		if err != nil {
			t.doneLocked()
			if len(fresh)+len(stale) == 0 {
				return nil, nil, err
			}
		} else {
			keep(ch)
			if len(stale) == 0 || len(fresh) > 0 {
				// More readings than free sessions: the new one.
				return take(ch), nil, nil
			}
			// A change of login: the old one, up to its age, until the
			// new one has started.
			opening = ch
		}
	}
	for _, c := range stale {
		if idle(c) {
			return take(c), nil, nil
		}
	}
	if opening != nil && len(fresh)+len(stale) == 0 {
		return nil, opening.ready, nil
	}
	return nil, p.freeLocked(), nil
}

// youngLogin is the login of a person's session under way at id that is
// past none of personAge, "" for none.
func (p *Pool) youngLogin(id string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.channels[id] {
		c.mu.Lock()
		ok := !c.dead && !c.killed && !c.retiring && c.started && time.Since(c.born) < p.personAge()*4/5
		login := c.login
		c.mu.Unlock()
		if ok && login != "" {
			return login
		}
	}
	return ""
}

// Run is remoteRun: argv on the site as the key's user (or the ssh login).
// An error is the session failing, not the command exiting nonzero. On a
// host that runs only gufi_query, a query tool runs as its own call and
// anything else is refused.
func (p *Pool) Run(ctx context.Context, site, key string, argv []string, timeout time.Duration) (Result, error) {
	return p.run(ctx, site, key, argv, nil, timeout)
}

// RunHidden is Run for a reading as the person (AsPersonReading) with
// values (bytes) the command reads from files, whose paths are in
// STUDIO_HF1, STUDIO_HF2, ... in its environment: words and paths a person
// reads by, which every account on the host could read in a command's
// arguments. The files are in the session's own folder, which only the
// person's account may open, and are removed when the command ends.
// Given up on, the command is stopped on the host and the session stays.
func (p *Pool) RunHidden(ctx context.Context, site, key string, argv, hidden []string, timeout time.Duration) (Result, error) {
	if !asPersonReading(ctx) {
		return Result{}, apierr.New(500, "hidden values are only for a reading as the person")
	}
	return p.run(ctx, site, key, argv, hidden, timeout)
}

// retireBefore retires id's sessions whose login began before t.
func (p *Pool) retireBefore(id string, t time.Time) {
	p.mu.Lock()
	cs := append([]*channel(nil), p.channels[id]...)
	p.mu.Unlock()
	for _, c := range cs {
		c.mu.Lock()
		old := c.born.Before(t)
		c.mu.Unlock()
		if old {
			c.retire()
		}
	}
}

// goneOnceKey marks a reading made again after its session lost its folder.
type goneOnceKey struct{}

// requestID numbers requests, so a stop names the one it is for.
var requestID atomic.Uint64

func (p *Pool) run(ctx context.Context, site, key string, argv, hidden []string, timeout time.Duration) (Result, error) {
	grace, least, aw := writeGrace, silentMin, currentAskWaits()
	if len(argv) == 0 {
		return Result{}, apierr.New(400, "no command")
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	person := asPersonReading(ctx)
	if !person && p.IsDirect(site, key) {
		if onlyOpen(ctx) {
			return Result{}, ErrNotOpen
		}
		if queryTool.MatchString(argv[0]) {
			return p.RunOnce(ctx, site, key, argv, timeout, nil)
		}
		return Result{}, apierr.New(409, "%s", NoShell(site))
	}
	id := channelID(site, key)
	if person {
		id += personChannel
	}
	// Every wait before the request is sent (a session opening, the
	// session's write lock) ends with the request's limit and its caller.
	start := time.Now()
	limit := time.NewTimer(timeout)
	defer limit.Stop()
	timedOut := func() error {
		return unfinished(site, timeout)
	}
	if !person {
		// A proof of the shared connection counts in the request's time
		// (stale.go).
		pctx, pcancel := context.WithTimeout(ctx, timeout)
		p.proveShared(pctx, site, key)
		pcancel()
	}
	// A session still opening over a live master that does not answer
	// ends the request in the time a request on it would (answer.go).
	pickCtx, pickCut := context.WithCancelCause(ctx)
	if sock := p.sockFor(site, ""); !person && sock != "" && aw.worth(timeout) && masterLive(sock) {
		watching := make(chan struct{})
		go p.watchAnswer(site, sock, start, aw, watching, func(waited time.Duration) {
			pickCut(notAnswered(site, time.Since(start)))
		})
		c, err := p.pick(pickCtx, id, site, key, limit.C)
		close(watching)
		if err != nil && ctx.Err() == nil {
			if cause := context.Cause(pickCtx); cause != nil && cause != context.Canceled {
				pickCut(nil)
				p.noteSilent(sock, start, least)
				return Result{}, cause
			}
		}
		pickCut(nil)
		return p.sendOn(ctx, c, err, id, site, key, argv, hidden, timeout, start, limit, timedOut, person, grace, least, aw)
	}
	c, err := p.pick(pickCtx, id, site, key, limit.C)
	pickCut(nil)
	return p.sendOn(ctx, c, err, id, site, key, argv, hidden, timeout, start, limit, timedOut, person, grace, least, aw)
}

// sendOn is the rest of run: the request sent on c, the session pick gave
// (or err).
func (p *Pool) sendOn(ctx context.Context, c *channel, err error, id, site, key string, argv, hidden []string, timeout time.Duration, start time.Time, limit *time.Timer, timedOut func() error, person bool, grace, least time.Duration, aw askWaits) (Result, error) {
	if err == errNowDirect {
		return p.run(ctx, site, key, argv, hidden, timeout)
	}
	if err == errLimit {
		if !person {
			// A session opening on a live master that never said it
			// runs.
			if sock := p.sockFor(site, ""); sock != "" && masterLive(sock) {
				p.noteSilent(sock, start, least)
			}
		}
		return Result{}, timedOut()
	}
	if err != nil {
		return Result{}, err
	}
	pd := &pending{began: start, argv: argv, timeout: timeout, ch: make(chan pendingResult, 1), id: requestID.Add(1), wrote: make(chan struct{}), again: ctx.Value(goneOnceKey{}) != nil, acts: Carry(context.Background(), ctx)}
	enc := make([]string, 0, len(argv)+len(hidden)+1)
	if person {
		enc = append(enc, "i"+strconv.FormatUint(pd.id, 10))
	}
	for _, a := range argv {
		enc = append(enc, "x"+base64.StdEncoding.EncodeToString([]byte(a)))
	}
	for _, h := range hidden {
		enc = append(enc, "h"+base64.StdEncoding.EncodeToString([]byte(h)))
	}
	stop := make(chan struct{})
	ended := sync.OnceFunc(func() { close(stop) })
	go func() {
		select {
		case <-ctx.Done():
		case <-limit.C:
		case <-stop:
		}
		ended()
	}()
	if f := pickHeld.Load(); f != nil && person {
		(*f)(p, c)
	}
	locked := c.lockWrite(stop)
	ended()
	c.mu.Lock()
	c.picked--
	if !locked {
		if c.endIfRetiredLocked() {
			defer c.kill()
		}
		c.mu.Unlock()
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, timedOut()
	}
	c.last = time.Now()
	if c.dead || c.killed {
		// A person's login that ended on its own before it said it runs:
		// the reading is told what the readings queued on it in time are,
		// once that is settled (fail sets dead first, and closes ready
		// last). A session that had started, was killed, loud or retired
		// is left for another, as before.
		own := person && c.dead && !c.started && !c.killed && !c.loud && !c.retiring
		c.mu.Unlock()
		c.unlockWrite()
		if own {
			select {
			case <-c.ready:
			case <-ctx.Done():
				return Result{}, ctx.Err()
			case <-limit.C:
				return Result{}, timedOut()
			}
			c.mu.Lock()
			err := c.ended
			c.mu.Unlock()
			if err != nil {
				return Result{}, err
			}
		}
		left := timeout - time.Since(start)
		if left <= 0 {
			return Result{}, timedOut()
		}
		return p.run(ctx, site, key, argv, hidden, left)
	}
	drop := func() {
		// A command that hangs leaves the loop busy: drop the session, and
		// every request behind it with it.
		c.mu.Lock()
		for i, x := range c.queue {
			if x == pd {
				c.queue = append(c.queue[:i:i], c.queue[i+1:]...)
				break
			}
		}
		c.killed = true
		c.mu.Unlock()
		deliver(pd, pendingResult{err: unfinished(site, timeout)})
		c.kill()
	}
	// Set before the timer that reads it.
	pd.sent = time.Now()
	pd.timer = time.AfterFunc(max(timeout-time.Since(start), 0), func() {
		if !person {
			p.silentSince(c, pd.sent, least)
			drop()
			return
		}
		// A person's reading is stopped on the host by its stop line:
		// ending the session alone leaves it running where pw ssh carries
		// the session. Its answer still comes and is dropped; a loop that
		// does not give it within stopGrace is dropped with its session.
		deliver(pd, pendingResult{err: unfinished(site, timeout)})
		if !c.writeWithin(stopLine(pd), grace) {
			drop()
			return
		}
		time.AfterFunc(stopGrace, func() {
			c.mu.Lock()
			waiting := false
			for _, x := range c.queue {
				waiting = waiting || x == pd
			}
			c.mu.Unlock()
			if waiting {
				drop()
			}
		})
	})
	c.queue = append(c.queue, pd)
	c.mu.Unlock()
	if c.shared != "" {
		// A request still waiting with nothing heard on its session marks
		// the connection as its end does, so a press meanwhile proves it
		// (stale.go).
		quiet := time.AfterFunc(least, func() {
			c.mu.Lock()
			waiting := slices.Contains(c.queue, pd)
			c.mu.Unlock()
			if waiting {
				p.silentSince(c, pd.sent, least)
			}
		})
		defer quiet.Stop()
		// A request that hears nothing while its master does not answer
		// ends in a time of its own (answer.go), with its session.
		if aw.worth(timeout) {
			watching := make(chan struct{})
			defer close(watching)
			go p.watchAnswer(site, c.shared, pd.sent, aw, watching, func(waited time.Duration) {
				c.mu.Lock()
				i := slices.Index(c.queue, pd)
				if i < 0 {
					c.mu.Unlock()
					return
				}
				c.queue = append(c.queue[:i:i], c.queue[i+1:]...)
				c.killed = true
				c.unanswered = true
				c.mu.Unlock()
				pd.timer.Stop()
				p.silentSince(c, pd.sent, least)
				deliver(pd, pendingResult{err: notAnswered(site, time.Since(start))})
				c.kill()
			})
		}
	}
	// Written beside the wait: a system that stops reading holds the
	// write, never the caller past its time limit or giving up.
	line := []byte(strings.Join(enc, " ") + "\n")
	wrote := pd.wrote
	go func() {
		defer close(wrote)
		defer c.unlockWrite()
		c.stdin.Write(line)
	}()
	select {
	case r := <-pd.ch:
		var lg loopGoneError
		if errors.As(r.err, &lg) {
			// The session ended without answering, its folder gone: the
			// reading is made again once on a new one, within its limit.
			// A second time the folder is said to look at, and the
			// account rests on the system.
			if ctx.Value(goneOnceKey{}) != nil {
				// The account's rest is set as the session's end is
				// settled (fail).
				return Result{}, LoopFolderGone(site, lg.folder)
			}
			left := timeout - time.Since(start)
			if left <= 0 {
				return Result{}, timedOut()
			}
			// A cleaner of the temporary folder takes the folders of
			// every session at once: the reading goes to a login newer
			// than itself, and those older retire.
			p.retireBefore(id, start)
			return p.run(context.WithValue(ctx, goneOnceKey{}, true), site, key, argv, hidden, left)
		}
		return r.r, r.err
	case <-ctx.Done():
		if person {
			// A reading as the person is stopped on the host by the loop's
			// reader, where it runs or before it starts: ending the session
			// would not stop it where pw ssh carries the session, and the
			// person's next reading would wait for a new one. Its answer
			// still comes, and is dropped. Where the stop line cannot be
			// written within writeGrace, the session is dropped.
			go func() {
				if !c.writeWithin(stopLine(pd), grace) {
					drop()
				}
			}()
			return Result{}, ctx.Err()
		}
		// Given up on, as when a search is stopped or passes its time
		// limit. A command that has been running a while is stopped: its
		// session ends, the loop stops what it runs when its input closes,
		// and any request behind it fails as after a timeout. Otherwise the
		// answer still comes and is dropped, and the session stays.
		select {
		case <-wrote:
		default:
			// Still being written, which may be only that the write has
			// not run yet: the caller goes now, and the session is dropped
			// only where the request is not written within the grace, as a
			// system that stopped reading holds it.
			go func() {
				select {
				case <-wrote:
				case <-time.After(grace):
					drop()
				}
			}()
			return Result{}, ctx.Err()
		}
		c.mu.Lock()
		stop := !c.killed && len(c.queue) > 0 && c.queue[0] == pd && time.Since(pd.sent) >= stopAfter
		if stop {
			for i, x := range c.queue {
				if x == pd {
					c.queue = append(c.queue[:i:i], c.queue[i+1:]...)
					break
				}
			}
			c.killed = true
		}
		c.mu.Unlock()
		if stop {
			pd.timer.Stop()
			c.kill()
		}
		p.silentSince(c, pd.sent, least)
		return Result{}, ctx.Err()
	}
}

// ---- the host's processors ----

// CPUs is remoteCpus: nproc, else getconf, else sysctl; 4 when none can be
// read (asked again next time) and on a host that runs only gufi_query.
func (p *Pool) CPUs(ctx context.Context, site, key string) int {
	n, _ := p.cpusSaid(ctx, site, key)
	return n
}

// cpusSaid is CPUs, and whether the computer said it: false for the 4.
func (p *Pool) cpusSaid(ctx context.Context, site, key string) (int, bool) {
	person := asPersonReading(ctx)
	if !person && p.IsDirect(site, key) {
		return 4, false
	}
	id := channelID(site, key)
	bg := context.Background()
	if person {
		// A reading as the person asks no longer than it is asked for:
		// a count not found is asked again next time.
		id += personChannel
		bg = ctx
	}
	p.mu.Lock()
	e := p.cpus[id]
	if e == nil {
		e = &cpuEntry{done: make(chan struct{})}
		p.cpus[id] = e
		p.mu.Unlock()
		r, err := p.Run(bg, site, key, []string{"sh", "-c", "nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null"}, 30*time.Second)
		n := 0
		if err == nil {
			n = leadingInt(strings.Split(strings.TrimSpace(r.Stdout), "\n")[0])
		}
		said := n > 0
		p.mu.Lock()
		if !said {
			if p.cpus[id] == e {
				delete(p.cpus, id)
			}
			n = 4
		}
		p.cpusUnsaid[id] = !said
		p.mu.Unlock()
		e.n, e.said = n, said
		close(e.done)
		return n, said
	}
	p.mu.Unlock()
	select {
	case <-e.done:
		return e.n, e.said
	case <-ctx.Done():
		return 4, false
	}
}

// cpusKnown is what the computer last said of its processors, asking
// nothing: said false with n 4 where it did not say (or runs only
// gufi_query), and n 0 where it has not been asked yet.
func (p *Pool) cpusKnown(site, key string) (n int, said bool) {
	if p.IsDirect(site, key) {
		return 4, false
	}
	id := channelID(site, key)
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.cpus[id]; e != nil {
		select {
		case <-e.done:
			return e.n, e.said
		default:
		}
	}
	if p.cpusUnsaid[id] {
		return 4, false
	}
	return 0, false
}

// leadingInt is parseInt: the digits a string starts with, 0 for none.
func leadingInt(s string) int {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, _ := strconv.Atoi(s[:i])
	return n
}

// ---- ssh on this computer ----

func runSSHLocal(args []string, timeout time.Duration) LocalResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() >= 0 {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return LocalResult{Code: code, Stdout: out.String(), Stderr: errb.String()}
}

func hostArgs(h *SSHHost) []string {
	out := append([]string{"-G"}, h.Options...)
	if h.Port != 0 {
		out = append(out, "-p", strconv.Itoa(h.Port))
	}
	return append(out, h.Destination)
}

// Route is sshRoute: the jump hosts and proxy command ssh would use.
func (p *Pool) Route(site string) (jump string, proxyCommand bool) {
	h, err := ParseSSHSite(site)
	if err != nil || h == nil {
		return "", false
	}
	r := p.o.SSHLocal(hostArgs(h), 5*time.Second)
	line := func(k string) string {
		for _, l := range strings.Split(r.Stdout, "\n") {
			if strings.HasPrefix(strings.ToLower(l), k+" ") {
				return strings.TrimSpace(l[len(k)+1:])
			}
		}
		return ""
	}
	j, proxy := line("proxyjump"), line("proxycommand")
	if j == "" || j == "none" {
		j = JumpOf(h.Options)
	}
	return j, proxy != "" && proxy != "none"
}

// Reached is where a site's connection lands once ssh has read its options
// and the user's ~/.ssh/config.
type Reached struct {
	Label string
	Key   string
	// Computer is the computer reached, whoever logs in to it and with
	// whatever other options: its host name and port, and the jump or
	// proxy command in front of it, where set (two computers behind two
	// jumps can both be node01:22).
	Computer string
}

type reachedEntry struct {
	at time.Time
	v  *Reached
}

const reachedTTL = 10 * time.Minute

// ReachedHost is reachedHost: from `ssh -G`, kept ten minutes; nil when
// ssh cannot say.
func (p *Pool) ReachedHost(site string) *Reached {
	h, err := ParseSSHSite(site)
	if err != nil || h == nil {
		return nil
	}
	p.mu.Lock()
	seen, ok := p.reached[site]
	p.mu.Unlock()
	if ok && time.Since(seen.at) < reachedTTL {
		return seen.v
	}
	r := p.o.SSHLocal(hostArgs(h), 5*time.Second)
	lines := map[string]string{}
	if r.Code == 0 {
		for _, l := range strings.Split(r.Stdout, "\n") {
			i := strings.Index(l, " ")
			if i > 0 {
				k := strings.ToLower(l[:i])
				if _, ok := lines[k]; !ok {
					lines[k] = strings.TrimSpace(l[i+1:])
				}
			}
		}
	}
	none := func(v string) string {
		if v == "none" {
			return ""
		}
		return v
	}
	user, host, port := lines["user"], lines["hostname"], lines["port"]
	if port == "" {
		port = "22"
	}
	var v *Reached
	if user != "" && host != "" {
		route := host + ":" + port + "|" + none(lines["proxyjump"]) + "|" + none(lines["proxycommand"])
		v = &Reached{Label: user + "@" + host, Key: user + "@" + route + "|" + OptionsTag(h.Options), Computer: route}
	}
	p.mu.Lock()
	p.reached[site] = reachedEntry{at: time.Now(), v: v}
	p.mu.Unlock()
	return v
}

// ReachedKnown is reachedKnown: the last answer, without asking ssh.
func (p *Pool) ReachedKnown(site string) *Reached {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reached[site].v
}

type warmEntry struct {
	at   time.Time
	done chan struct{}
	v    string
}

// Warm is warmSsh: opens a site's shared connection ahead of a search,
// at most once a minute per site. "open", "opened", "failed" or "off".
// It returns at once; wait reports the outcome.
// After Shutdown it is "off" and does nothing.
func (p *Pool) Warm(site string) (wait func() string) {
	off := func() string { return "off" }
	if p.shut() {
		return off
	}
	h, err := ParseSSHSite(site)
	if err != nil || h == nil || len(p.ControlArgs(*h)) == 0 || p.PersistSeconds() == 0 {
		return off
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return off
	}
	if e, ok := p.warming[site]; ok && time.Since(e.at) < time.Minute {
		p.mu.Unlock()
		return func() string { <-e.done; return e.v }
	}
	// A warm-up is the Studio's own: a system that refused the sign-in is
	// left alone until a person does something there, and one that did not
	// answer for a rest (unreached.go).
	if p.mayTryLocked(Auto(context.Background()), gateID(site, "")) != nil {
		p.mu.Unlock()
		return func() string { return "unreached" }
	}
	e := &warmEntry{at: time.Now(), done: make(chan struct{})}
	p.warming[site] = e
	// Added under mu, as Shutdown sets closed: none is added once it waits.
	p.warms.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.warms.Done()
		defer close(e.done)
		check, _ := p.sshBase(site, "-O", "check")
		if p.o.SSHLocal(check, 5*time.Second).Code == 0 {
			e.v = "open"
			return
		}
		// A connection opened now would outlive the Studio stopping.
		if p.shut() {
			e.v = "off"
			return
		}
		// A try there under way is waited for: one that failed leaves the
		// system alone.
		t, err := p.startTry(Auto(context.Background()), site, "", p.sockFor(site, ""))
		if err != nil {
			e.v = "unreached"
			return
		}
		defer t.done()
		up, _ := p.sshBase(site, "-N", "-f")
		if r := p.o.SSHLocal(up, 30*time.Second); r.Code == 0 {
			e.v = "opened"
			p.noteReached(site, "")
		} else {
			e.v = "failed"
			// Only where ssh says the sign-in was refused or the host not
			// reached: a shared connection also fails on its own (its
			// socket's folder), where a session would still go through.
			if r.Code == 255 && UnreachedText(r.Stderr) {
				p.noteUnreached(site, "", apierr.New(502, "%s", siteSaid(site, lastLine(QuietStderr(r.Stderr)))))
			}
		}
	}()
	return func() string { <-e.done; return e.v }
}
