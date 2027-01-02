//go:build !windows

package remote

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// treeOf is pid and every process under it, found through /proc.
func treeOf(pid int) []int {
	kids := map[int][]int{}
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...: comm may hold spaces, so from the last ")".
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		if len(f) < 2 {
			continue
		}
		pp, _ := strconv.Atoi(f[1])
		kids[pp] = append(kids[pp], n)
	}
	out := []int{pid}
	for i := 0; i < len(out); i++ {
		out = append(out, kids[out[i]]...)
	}
	return out
}

// freeze stops the sshd and every process under it (its live sessions)
// by their numbers, as a computer that froze or dropped off the network:
// the connection stays open and nothing answers on it. It gives back what
// lets them go on.
func (s *realSSHD) freeze() (thaw func()) {
	s.t.Helper()
	pids := treeOf(s.d.Process.Pid)
	if len(pids) < 2 {
		s.t.Fatalf("no live session under the sshd: %v", pids)
	}
	for _, p := range pids {
		syscall.Kill(p, syscall.SIGSTOP)
	}
	thawed := false
	thaw = func() {
		if thawed {
			return
		}
		thawed = true
		for _, p := range pids {
			syscall.Kill(p, syscall.SIGCONT)
		}
	}
	s.t.Cleanup(thaw)
	return thaw
}

// within runs f and fails the test when it takes longer than d; f is left
// running then (the cleanup's thaw ends it).
func within(t *testing.T, d time.Duration, what string, f func()) time.Duration {
	t.Helper()
	began := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
		return time.Since(began)
	case <-time.After(d):
		t.Fatalf("%s: still waiting after %v", what, d)
		return 0
	}
}

// A computer that freezes while the Studio holds a connection to it: a
// call's own time, and its caller going away, end the call within about a
// second, though the shared connection's master still holds the ssh
// call's pipes.
func TestAFrozenComputerEndsACallInTime(t *testing.T) {
	s := startSSHD(t)
	ctx := context.Background()
	if r, err := s.p.RunOnce(ctx, s.site, "", []string{"echo", "x"}, 20*time.Second, nil); err != nil || strings.TrimSpace(r.Stdout) != "x" {
		t.Fatalf("first call: %+v %v", r, err)
	}
	s.freeze()

	var err error
	took := within(t, 8*time.Second, "a call's own time", func() {
		_, err = s.p.RunOnce(ctx, s.site, "", []string{"echo", "y"}, 2*time.Second, nil)
	})
	if err == nil || !strings.Contains(err.Error(), "did not answer in 2 seconds") {
		t.Fatalf("own time: %v", err)
	}
	if took > 4*time.Second {
		t.Fatalf("own time of 2 s took %v", took)
	}

	// The caller gone, with output written to a writer of its own and
	// input given: nothing writes to either after the call returns.
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var out bytes.Buffer
	took = within(t, 8*time.Second, "the caller gone", func() {
		_, err = s.p.RunTo(cctx, s.site, "", []string{"cat"}, time.Minute, &out)
	})
	if err != context.DeadlineExceeded {
		t.Fatalf("caller gone: %v", err)
	}
	if took > 4*time.Second {
		t.Fatalf("a caller gone after 2 s took %v", took)
	}
	took = within(t, 8*time.Second, "with input", func() {
		_, err = s.p.RunOnce(ctx, s.site, "", []string{"cat"}, 2*time.Second, strings.NewReader("z\n"))
	})
	if err == nil || took > 4*time.Second {
		t.Fatalf("with input: %v after %v", err, took)
	}
}
