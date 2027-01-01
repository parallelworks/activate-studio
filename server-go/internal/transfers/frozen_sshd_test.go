//go:build !windows

package transfers

import (
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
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

// freeze stops the sshd and its live sessions by their numbers, as a
// computer that froze or dropped off the network: the Studio's shared
// connection stays open and nothing answers on it. thaw lets them go on.
func (s *anSSHD) freeze() (thaw func()) {
	s.t.Helper()
	pids := treeOf(s.d.Process.Pid)
	if len(pids) < 2 {
		s.t.Fatalf("no live session under the sshd: %v", pids)
	}
	for _, p := range pids {
		syscall.Kill(p, syscall.SIGSTOP)
	}
	done := false
	thaw = func() {
		if !done {
			done = true
			for _, p := range pids {
				syscall.Kill(p, syscall.SIGCONT)
			}
		}
	}
	s.t.Cleanup(thaw)
	return thaw
}

// timed runs f, failing the test past limit (f is left running then; the
// cleanup's thaw ends it).
func timed(t *testing.T, limit time.Duration, what string, f func()) time.Duration {
	t.Helper()
	began := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
		took := time.Since(began)
		t.Logf("%s: %v", what, took.Round(10*time.Millisecond))
		return took
	case <-time.After(limit):
		t.Fatalf("%s: still waiting after %v", what, limit)
		return 0
	}
}

// A computer that freezes while the Studio holds a shared connection to
// it. Choosing one of its locations says it did not answer once the ask's
// time is up, not once the connection's master gives up (about 100 s);
// a Stop of a copy to it, under way, ends the copy's commands within
// seconds.
func TestAComputerThatFreezesOverRealSSHD(t *testing.T) {
	r := newSSHDRig(t)
	r.s.askWait = 2 * time.Second
	// Lab disk chosen: its computer answers, and a shared connection to it
	// is held open.
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	thaw := r.disk.freeze()
	var err error
	took := timed(t, 20*time.Second, "Scratch chosen, its computer frozen", func() {
		_, err = r.s.Browse(press(), single, "saved:scratch", nil)
	})
	if !strings.Contains(messageOf(err), "did not answer in 2 seconds") || !awayOf(err) {
		t.Errorf("Scratch chosen: %v away=%v", err, awayOf(err))
	}
	if took > 4*time.Second {
		t.Errorf("Scratch chosen took %v, its ask waits 2 s", took)
	}
	thaw()

	// A copy to Lab disk by studio-copy, stopped once its computer froze.
	big := filepath.Join(r.s.d.Home, "Downloads", "big")
	os.MkdirAll(big, 0o755)
	f, _ := os.Create(filepath.Join(big, "data.bin"))
	buf := make([]byte, 1<<20)
	for i := 0; i < 256; i++ {
		rand.Read(buf)
		f.Write(buf)
	}
	f.Close()
	seen := &cleanupSeen{PoolRunner: r.s.d.Runner.(PoolRunner)}
	r.s.d.Runner = seen
	q := req(ActionCopy, "computer:Downloads", []string{"big"}, "saved:disk", "in")
	q.Options.Mover = MoverCopy
	var p *Plan
	for i := 0; i < 50; i++ {
		// The ask of Lab disk after the thaw may still say what it heard.
		if p, err = r.s.Plan(press(), single, q); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	tr, err := r.s.Start(press(), single, p.ID, ByUser, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if got, _ := r.s.Get(single, tr.ID); got.Bytes.Done > 0 || finished(got.State) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	thaw = r.disk.freeze()
	time.Sleep(2 * time.Second)
	if got, _ := r.s.Get(single, tr.ID); finished(got.State) {
		t.Skipf("the copy ended before its computer froze: %s", got.State)
	}
	seen.rmstage.Store(false)
	if ok, why := r.s.Cancel(single, tr.ID); !ok {
		t.Fatalf("stop: %s", why)
	}
	// The copy's own commands let go within about a second, and its
	// cleanup begins: the staging folder is removed with a time of its own
	// (two minutes), which a computer that stays frozen takes up. (A copy
	// still writing is waited for 5 s, then left behind, still writing.)
	if took := timed(t, 30*time.Second, "a copy to it stopped, to its cleanup", func() {
		for !seen.rmstage.Load() {
			time.Sleep(20 * time.Millisecond)
		}
	}); took > 3*time.Second {
		t.Errorf("a Stop took %v to end the copy's commands", took)
	}
	thaw()
	var end Transfer
	timed(t, 30*time.Second, "its computer goes on, to the copy's end", func() {
		for {
			if end, _ = r.s.Get(single, tr.ID); finished(end.State) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	if end.State != StateCancelled {
		t.Errorf("stopped copy: %s %s", end.State, end.Error)
	}
}

// cleanupSeen is the rig's runner, noting the staging folder's removal.
type cleanupSeen struct {
	PoolRunner
	rmstage atomic.Bool
}

func (c *cleanupSeen) RunOnce(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (remote.Result, error) {
	if slices.Contains(argv, "rmstage") {
		c.rmstage.Store(true)
	}
	return c.PoolRunner.RunOnce(ctx, site, key, argv, timeout, input)
}
