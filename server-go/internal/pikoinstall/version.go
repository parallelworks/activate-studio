package pikoinstall

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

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
