// Package memlimit keeps the Studio, its server and every program it
// starts, inside one memory limit (STUDIO_MEMORY_LIMIT), so a Studio
// shared on a cluster's node never takes the node down with it.
//
// Nodes built from hardened images run without swap and reserve a large
// share of memory for the kernel, so when a program outgrows the rest the
// node does not kill it: it stalls, reclaiming file pages, for as long as
// the program keeps asking. The Studio therefore keeps under its own limit
// instead of waiting for the kernel: workers take new files only while
// there is room (Room), the index runs fewer of them (Jobs), and the
// Governor stops a program the server started when the whole of it is
// over the limit all the same, the indexing programs first (pick).
package memlimit

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Env names the setting: a share of the computer's memory ("50%"), an
// amount ("6G", "512M", or bytes), or "off".
const Env = "STUDIO_MEMORY_LIMIT"

// Default is the limit where Env is not set on a cluster (Shared): half
// the computer's memory leaves the other half to whatever else the
// computer runs, which on a cluster's node is other people's work and the
// platform's own agent. Elsewhere, on a person's own computer, there is no
// limit unless Env sets one.
const Default = "50%"

// Shared reports whether the Studio runs where others share the memory: a
// deployment the workflow launched on a cluster (it sets
// STUDIO_CLUSTER_PROVIDER), or inside a control group with a memory limit
// (a scheduler job, a container).
func Shared() bool { return os.Getenv("STUDIO_CLUSTER_PROVIDER") != "" || bounded() }

// Parse is the limit s names, in bytes, on a computer with total bytes of
// memory; 0 is no limit.
func Parse(s string, total uint64) (uint64, error) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "", "0", "off", "none", "unlimited":
		return 0, nil
	}
	if p, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || f <= 0 || f > 100 || math.IsNaN(f) {
			return 0, fmt.Errorf("%s: %q is not a share of memory between 0%% and 100%%", Env, s)
		}
		if total == 0 {
			return 0, fmt.Errorf("%s: %q is a share of memory, but this computer's memory is not known", Env, s)
		}
		return uint64(float64(total) * f / 100), nil
	}
	num := strings.TrimRight(s, "bBiI")
	mult := uint64(1)
	if n := len(num); n > 0 {
		switch num[n-1] {
		case 'k', 'K':
			mult, num = 1<<10, num[:n-1]
		case 'm', 'M':
			mult, num = 1<<20, num[:n-1]
		case 'g', 'G':
			mult, num = 1<<30, num[:n-1]
		case 't', 'T':
			mult, num = 1<<40, num[:n-1]
		}
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if err != nil || f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s: %q is neither a share (50%%) nor an amount (6G, 512M) of memory", Env, s)
	}
	return uint64(f * float64(mult)), nil
}

var (
	once    sync.Once
	limit   uint64
	limitOf string
	limitEr error
)

// Limit is the Studio's limit in bytes, from Env, 0 for none. A limit Env
// cannot be read as is no limit, with the reason in Err.
func Limit() uint64 {
	once.Do(func() {
		v, set := os.LookupEnv(Env)
		if !set {
			v = "off"
			if Shared() {
				v = Default
			}
		}
		limitOf = v
		limit, limitEr = Parse(v, Total())
		if limitEr != nil {
			limit = 0
		}
	})
	return limit
}

// Err is why Env was not used, nil when it was.
func Err() error { Limit(); return limitEr }

// Describe is the limit for a log line or a page: "6.0 GiB (50% of 12.0
// GiB)", or "none".
func Describe() string {
	l := Limit()
	if l == 0 {
		return "none"
	}
	t := Total()
	if strings.HasSuffix(strings.TrimSpace(limitOf), "%") && t > 0 {
		return fmt.Sprintf("%s (%s of %s)", Bytes(l), strings.TrimSpace(limitOf), Bytes(t))
	}
	return Bytes(l)
}

// Bytes is n for people: "1.5 GiB", "300 MiB".
func Bytes(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	default:
		return fmt.Sprintf("%d KiB", n>>10)
	}
}

// ToolEnv names the limit the server gives a program it starts: the
// program keeps under it (Room) and its Go runtime collects garbage before
// reaching it.
const ToolEnv = "STUDIO_TOOL_MEMORY_LIMIT"

// Tool is the limit the server gave this program, 0 for none.
func Tool() uint64 {
	n, err := strconv.ParseUint(strings.TrimSpace(os.Getenv(ToolEnv)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// PerExtractJob is about what one document worker holds at most while it
// reads a large PDF: Federal Register issues of 1,000 pages took 0.8 to
// 1.5 GiB each on a cluster's node.
const PerExtractJob = 1 << 30

// Jobs is how many workers of per bytes each fit in share, at least one
// and at most want.
func Jobs(want int, share, per uint64) int {
	if share == 0 || per == 0 {
		return want
	}
	return max(1, min(want, int(share/per)))
}
