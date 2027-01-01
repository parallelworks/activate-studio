package remote

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A call whose time is up before it starts starts no ssh: after a `true`
// that used the whole of it on a host that does not answer, the next call
// with the same time, a kept session, a login for a program the pool
// does not start (an sftp session) and a press's proof of a silent
// connection start nothing, and nothing is noted of the host: no
// refusal or silence on the gate, no rest, the connection's silence left
// for the next press, and the next call goes as it would have.
func TestACallWhoseTimeIsUpStartsNoSSH(t *testing.T) {
	var spawns atomic.Int32
	var hang atomic.Bool
	hang.Store(true)
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		spawns.Add(1)
		if hang.Load() {
			// A host that takes the connection and says nothing.
			return exec.Command("sleep", "30")
		}
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	site, key := "a-cluster", "k"
	ctx, cancel := context.WithTimeout(Act(context.Background(), time.Now()), 300*time.Millisecond)
	defer cancel()
	if _, err := p.RunOnce(ctx, site, key, []string{"true"}, 20*time.Second, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the true: %v", err)
	}
	if n := spawns.Load(); n != 1 {
		t.Fatalf("%d started for the true", n)
	}
	if _, err := p.RunOnce(ctx, site, key, []string{"echo", "list"}, 20*time.Second, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the call run once after it: %v", err)
	}
	if _, err := p.Run(ctx, site, key, []string{"echo", "list"}, 20*time.Second); err == nil {
		t.Fatal("a kept session's call after it went through")
	}
	if l, err := p.BeginLogin(ctx, site, key); !errors.Is(err, context.DeadlineExceeded) {
		l.End()
		t.Fatalf("a login after it: %v", err)
	}
	if n := spawns.Load(); n != 1 {
		t.Fatalf("%d started in all, want the true's one", n)
	}
	if err := p.mayTry(Auto(context.Background()), site, key); err != nil {
		t.Fatalf("the gate after: %v", err)
	}
	hang.Store(false)
	r, err := p.RunOnce(Auto(context.Background()), site, key, []string{"echo", "x"}, 10*time.Second, nil)
	if err != nil || strings.TrimSpace(r.Stdout) != "x" {
		t.Fatalf("the next call, the Studio's own: %+v %v", r, err)
	}

	// A press's proof of a silent shared connection, its time up: nothing
	// is proved, nothing started, and the silence stays.
	q := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir()})
	t.Cleanup(q.Shutdown)
	sock := filepath.Join(t.TempDir(), "m")
	q.socks = func(string, string) string { return sock }
	ssite, err := SSHSite("me@127.0.0.1", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	q.noteSilent(sock, time.Now().Add(-time.Minute), 0)
	done, cancel2 := context.WithCancel(Act(context.Background(), time.Now()))
	cancel2()
	q.proveShared(done, ssite, "")
	q.staleMu.Lock()
	_, silent := q.silent[sock]
	_, proved := q.proved[sock]
	q.staleMu.Unlock()
	if !silent || proved {
		t.Fatalf("after a press given up: silent %v, proved %v", silent, proved)
	}
}
