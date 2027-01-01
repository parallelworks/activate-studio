package pikoinstall

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// LoginShellPath is the PATH a login shell of shell ends with, or "" where
// it cannot be read in three seconds. zsh, bash, sh and fish are asked.
func LoginShellPath(shell, home string) string { return loginShellPath(shell, home, false) }

// loginShellPath is LoginShellPath, with bash interactive too where asked:
// a login over ssh is both, and a ~/.profile that reads ~/.bashrc reaches
// its end only then.
func loginShellPath(shell, home string, interactive bool) string {
	if shell == "" {
		shell = loginShell()
	}
	var args []string
	switch filepath.Base(shell) {
	case "fish":
		args = []string{"-l", "-c", "string join : $PATH"}
	case "zsh", "bash", "sh", "dash", "ksh":
		args = []string{"-l", "-c", `printf '%s' "$PATH"`}
		if interactive && filepath.Base(shell) == "bash" {
			args = []string{"-l", "-i", "-c", `printf '%s' "$PATH"`}
		}
	default:
		return ""
	}
	out, err := bounded(3*time.Second, home, shell, args...)
	if err != nil {
		return ""
	}
	// Start files may print; the PATH is the last line.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return lines[len(lines)-1]
}

// runnable: f is a plain file that may be run.
func runnable(f string) bool {
	fi, err := os.Stat(f)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// WaitDelay is how long a program's output is waited for once it has
// ended, or been ended at its limit: a start file may leave something
// running (ssh-agent, gpg-agent) that holds the output open for good.
const WaitDelay = time.Second

// bounded runs name in a session of its own, ending it, and it alone, at
// limit; what it printed by then counts. What it left running stays.
func bounded(limit time.Duration, dir, name string, args ...string) ([]byte, error) {
	return boundedEnv(limit, dir, nil, name, args...)
}

// boundedEnv is bounded with env as the program's environment (nil: the
// Studio's).
func boundedEnv(limit time.Duration, dir string, env []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = WaitDelay
	ownSession(cmd)
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		// It ended and printed; what it started holds the output.
		err = nil
	}
	return out, err
}

var semverRe = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

// OlderThan is whether version v comes before min; a version that cannot
// be read is not called older.
func OlderThan(v, min string) bool {
	a, okA := parts(v)
	b, okB := parts(min)
	if !okA || !okB {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func parts(v string) ([3]int, bool) {
	m := semverRe.FindStringSubmatch(v)
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := range out {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

var pikoVersions sync.Map // path -> versionSeen, of the piko a pw carries

type versionSeen struct {
	// fi is the file it was read from: one put in its place by a rename,
	// as pw upgrade does, is another file even within one clock tick.
	fi   os.FileInfo
	mod  time.Time
	size int64
	v    string
}

// same is whether fi is the file s was read from, unchanged.
func (s versionSeen) same(fi os.FileInfo) bool {
	return s.fi != nil && os.SameFile(s.fi, fi) && s.mod.Equal(fi.ModTime()) && s.size == fi.Size()
}

// versionOf is what `pw --version` says (runPW).
func versionOf(path string) string {
	v, _ := runPW(path)
	return v
}

// pwLimit is how long a read waits for `pw --version` (tests shorten it).
// The run goes on past it, up to pwCap, and a read while it runs does not
// wait again.
var pwLimit = 5 * time.Second

// pwCap is how long one run of `pw --version` may take before it is ended.
var pwCap = time.Minute

// failKept is how long a pw that failed to run is said so without being
// run again: a library or a mount put back since does not change its file.
var failKept = time.Minute

// pwSeen is one run of `pw --version` on a file: the version it printed,
// or why it did not run.
type pwSeen struct {
	fi     os.FileInfo
	v, why string
	at     time.Time
}

// still is whether seen answers for fi now: the same file, and a failure
// for failKept only.
func (s pwSeen) still(fi os.FileInfo) bool {
	return samePW(s.fi, fi) && (s.why == "" || time.Since(s.at) < failKept)
}

// samePW is whether b is the file a was, unchanged and in the same mode
// (a chmod changes the mode only).
func samePW(a, b os.FileInfo) bool {
	return versionSeen{fi: a, mod: a.ModTime(), size: a.Size()}.same(b) && a.Mode() == b.Mode()
}

type pwCall struct {
	done   chan struct{}
	fi     os.FileInfo
	start  time.Time
	v, why string
}

var (
	pwSeenBy sync.Map // path -> pwSeen
	pwMu     sync.Mutex
	pwCalls  = map[string]*pwCall{} // path -> the run under way
)

// runPW is what `pw --version` says of path: its version, or why it does
// not run. "" for both where it runs without a version, or has not
// answered within pwLimit of its run's start, which is not called a
// failure: a first run is often slow. One run answers every read that
// comes while it runs, and a read once its run is past pwLimit does not
// wait. A run that answered is kept until the file changes, a failure for
// failKept, a run ended at pwCap never.
func runPW(path string) (v, why string) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", ""
	}
	if s, ok := pwSeenBy.Load(path); ok && s.(pwSeen).still(fi) {
		return s.(pwSeen).v, s.(pwSeen).why
	}
	pwMu.Lock()
	// A run of another file at path (one Update or Install put in its
	// place since) is not joined.
	c, ok := pwCalls[path]
	if !ok || !samePW(c.fi, fi) {
		c = &pwCall{done: make(chan struct{}), fi: fi, start: time.Now()}
		pwCalls[path] = c
		go func() {
			var slow bool
			c.v, c.why, slow = runPWNow(path)
			if !slow {
				pwSeenBy.Store(path, pwSeen{fi: fi, v: c.v, why: c.why, at: time.Now()})
			}
			pwMu.Lock()
			if pwCalls[path] == c {
				delete(pwCalls, path)
			}
			pwMu.Unlock()
			close(c.done)
		}()
	}
	pwMu.Unlock()
	select {
	case <-c.done:
		return c.v, c.why
	default:
	}
	t := time.NewTimer(time.Until(c.start.Add(pwLimit)))
	defer t.Stop()
	select {
	case <-c.done:
		return c.v, c.why
	case <-t.C:
		return "", ""
	}
}

// runPWNow runs `pw --version` once: the version it printed, why it did
// not run, and whether it was ended at pwCap.
func runPWNow(path string) (v, why string, slow bool) {
	start := time.Now()
	out, err := bounded(pwCap, "", path, "--version")
	if err == nil {
		if m := semverRe.FindString(strings.TrimSpace(string(out))); m != "" {
			return "v" + strings.TrimPrefix(m, "v"), "", false
		}
	}
	// Past the limit with no version is a timeout, even where bounded
	// gives no error (what it started held the output after it ended).
	if time.Since(start) >= pwCap {
		return "", "", true
	}
	if err == nil {
		return "", "", false
	}
	var exit *exec.ExitError
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "", "is not marked as a program this computer may run", false
	case errors.Is(err, syscall.ENOEXEC):
		return "", "is not a program for this computer", false
	case errors.Is(err, fs.ErrNotExist):
		// The file was there a moment ago: what is missing is the program
		// that loads it (a script's first line, a binary's loader for
		// another C library), unless the file went since.
		if _, serr := os.Stat(path); serr != nil {
			return "", "is not there", false
		}
		return "", "needs a program loader this computer does not have", false
	case errors.As(err, &exit):
		if line := firstLine(string(exit.Stderr)); line != "" {
			return "", "stops as it starts: " + line, false
		}
		return "", "stops as it starts (" + exit.ProcessState.String() + ")", false
	}
	return "", "does not start: " + err.Error(), false
}

// firstLine is the first line of s with text, cut at 200 characters.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > 200 {
				l = string(r[:200])
			}
			return l
		}
	}
	return ""
}
