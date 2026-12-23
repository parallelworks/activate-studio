package pikoinstall

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LoginShellPath is the PATH a login shell of shell ends with, or "" where
// it cannot be read in three seconds. zsh, bash, sh and fish are asked.
func LoginShellPath(shell, home string) string {
	if shell == "" {
		shell = loginShell()
	}
	var args []string
	switch filepath.Base(shell) {
	case "fish":
		args = []string{"-l", "-c", "string join : $PATH"}
	case "zsh", "bash", "sh", "dash", "ksh":
		args = []string{"-l", "-c", `printf '%s' "$PATH"`}
	default:
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Dir = home
	cmd.Stdin = nil
	out, err := cmd.Output()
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

type versionSeen struct {
	mod  time.Time
	size int64
	v    string
}

// versionOf is what `pw --version` says, read again only when the file
// changes.
func versionOf(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if s, ok := versions.Load(path); ok {
		if s := s.(versionSeen); s.mod.Equal(fi.ModTime()) && s.size == fi.Size() {
			return s.v
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	v := ""
	if err == nil {
		if m := semverRe.FindString(strings.TrimSpace(string(out))); m != "" {
			v = "v" + strings.TrimPrefix(m, "v")
		}
	}
	versions.Store(path, versionSeen{mod: fi.ModTime(), size: fi.Size(), v: v})
	return v
}
