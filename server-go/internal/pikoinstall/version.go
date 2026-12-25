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
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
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

var versions sync.Map // path -> versionSeen

var pikoVersions sync.Map // path -> versionSeen, of the piko a pw carries

type versionSeen struct {
	// fi is the file it was read from: one put in its place by a rename,
	// as pw upgrade does, is another file even within one clock tick.
	fi   os.FileInfo
	mod  time.Time
	size int64
	v    string
}

// versionOf is what `pw --version` says, read again only when the file
// changes.
func (s versionSeen) same(fi os.FileInfo) bool {
	return s.fi != nil && os.SameFile(s.fi, fi) && s.mod.Equal(fi.ModTime()) && s.size == fi.Size()
}

func versionOf(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if s, ok := versions.Load(path); ok {
		if s.(versionSeen).same(fi) {
			return s.(versionSeen).v
		}
	}
	out, err := bounded(5*time.Second, "", path, "--version")
	v := ""
	if err == nil {
		if m := semverRe.FindString(strings.TrimSpace(string(out))); m != "" {
			v = "v" + strings.TrimPrefix(m, "v")
		}
	}
	versions.Store(path, versionSeen{fi: fi, mod: fi.ModTime(), size: fi.Size(), v: v})
	return v
}

// CannotRun says in plain words why the pw at path does not run, as `pw
// --version` finds: "" where it runs (whether or not it prints a version).
// Read again only when the file changes.
func CannotRun(path string) string {
	if path == "" {
		return ""
	}
	fi, err := os.Stat(path)
	if err != nil {
		return "is not there"
	}
	// A chmod changes the mode only, so the mode is compared too.
	if s, ok := cannotRun.Load(path); ok && s.(versionSeen).same(fi) && s.(versionSeen).fi.Mode() == fi.Mode() {
		return s.(versionSeen).v
	}
	why := cannotRunNow(path)
	cannotRun.Store(path, versionSeen{fi: fi, mod: fi.ModTime(), size: fi.Size(), v: why})
	return why
}

var cannotRun sync.Map // path -> versionSeen, v being CannotRun's answer

func cannotRunNow(path string) string {
	start := time.Now()
	_, err := bounded(5*time.Second, "", path, "--version")
	if err == nil {
		return ""
	}
	var exit *exec.ExitError
	switch {
	case time.Since(start) >= 5*time.Second:
		return "did not answer pw --version within 5 seconds"
	case errors.Is(err, fs.ErrPermission):
		return "is not marked as a program this computer may run"
	case errors.Is(err, syscall.ENOEXEC):
		return "is not a program for this computer"
	case errors.Is(err, fs.ErrNotExist):
		return "is not there"
	case errors.As(err, &exit):
		if line := firstLine(string(exit.Stderr)); line != "" {
			return "stops as it starts: " + line
		}
		return "stops as it starts (" + exit.ProcessState.String() + ")"
	}
	return "does not start: " + err.Error()
}

// firstLine is the first line of s with text, cut at 200 characters.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if len(l) > 200 {
				l = l[:200]
			}
			return l
		}
	}
	return ""
}
