package pwcode

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// unreadProcess is the endpoint daemon as pw v8.3.0 and v8.5.0 show it on
// Linux: its environment cleared by its own process title.
const unreadProcess = "uid 1\nme 1\nargs pw code[v8.5.0] daemon run\n"

// kernel is the bed's answers for the socket's peer and each pid's start,
// and the clock: the stand daemon answers as pid, started at its start.
type kernel struct {
	mu     sync.Mutex
	peer   int
	uid    int
	starts map[int]int64
	now    int64
	boot   string
}

func (k *kernel) use(s *Service) {
	k.uid = os.Getuid()
	s.peerOf = func(context.Context) (int, int, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.peer, k.uid, nil
	}
	s.startOf = func(pid int) (int64, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		if st, ok := k.starts[pid]; ok {
			return st, nil
		}
		return 0, errors.New("no such process")
	}
	s.clockOf = func() (int64, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.now, nil
	}
	s.bootOf = func() (string, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.boot == "" {
			return "", errors.New("no boot id")
		}
		return k.boot, nil
	}
}

func (k *kernel) set(fn func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	fn()
}

// unreadBed is an endpoint bed whose daemon's environment cannot be read,
// and whose start the kernel stand-in says is after the start was called.
func unreadBed(t *testing.T) (*endpointBed, *kernel) {
	b := newEndpointBed(t, nil)
	b.s.processOf = func(daemonAt, int) (string, error) { return unreadProcess, nil }
	pid := b.stand.pid
	k := &kernel{peer: pid, starts: map[int]int64{pid: 200}, now: 100, boot: "boot-1"}
	k.use(b.s)
	return b, k
}

func refusedUnread(t *testing.T, err error) {
	t.Helper()
	var ee *EndpointDaemonError
	if !errors.As(err, &ee) || ee.Why != whyUnread {
		t.Fatalf("got %v, want %q", err, whyUnread)
	}
}

// A daemon this Studio started, proved so, is used though its environment
// cannot be read; its account and command line are still looked at.
func TestEndpointUnreadStartedHereIsUsed(t *testing.T) {
	b, _ := unreadBed(t)
	if _, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.started(), "args code daemon start\n") {
		t.Fatalf("started with %q", b.started())
	}
	for name, process := range map[string]string{
		"another account's":              strings.Replace(unreadProcess, "uid 1", "uid 2", 1),
		"a platform host in its command": strings.Replace(unreadProcess, "daemon run", "daemon run --platform-host other.example", 1),
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := unreadBed(t)
			b.s.processOf = func(daemonAt, int) (string, error) { return process, nil }
			_, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder"))
			var ee *EndpointDaemonError
			if !errors.As(err, &ee) || ee.Why == whyUnread || len(b.stand.took()) != 0 {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// Not proved, not used: a peer that is another process, another
// account's, or a process that started before the start was called (the
// start command found one running and started nothing).
func TestEndpointUnreadNotProvedIsRefused(t *testing.T) {
	for name, change := range map[string]func(k *kernel, pid int){
		"the socket's peer is another process": func(k *kernel, pid int) { k.peer = pid + 1 },
		"the socket's peer is another account": func(k *kernel, _ int) { k.uid++ },
		"it started before the start":          func(k *kernel, pid int) { k.starts[pid] = 50 },
		"it started as the start was called":   func(k *kernel, pid int) { k.starts[pid] = 100 },
		"its start cannot be read":             func(k *kernel, pid int) { delete(k.starts, pid) },
	} {
		t.Run(name, func(t *testing.T) {
			b, k := unreadBed(t)
			k.set(func() { change(k, b.stand.pid) })
			_, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder"))
			refusedUnread(t, err)
			// Its pid is of a process that has ended: it is sent nothing.
			if took := b.stand.took(); len(took) != 0 {
				t.Errorf("it was sent %v", took)
			}
		})
	}
}

// listenFound has d answer on the endpoint daemon's socket before the
// Studio comes to it.
func listenFound(t *testing.T, b *endpointBed, d http.Handler) {
	t.Helper()
	sock := filepath.Join(b.s.endpointState(), "pw", "code-"+HostKey()+".sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	pwcodetest.Listen(t, sock, d)
}

// A daemon already running when the Studio comes to it is not taken as
// its own: one whose pid is gone but that still answers is refused as
// before, sent nothing, the start command never run.
func TestEndpointUnreadAlreadyRunningIsNotTaken(t *testing.T) {
	b, _ := unreadBed(t)
	listenFound(t, b, b.stand)
	_, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder"))
	refusedUnread(t, err)
	if b.started() != "" {
		t.Errorf("the start command ran: %q", b.started())
	}
	if took := b.stand.took(); len(took) != 0 {
		t.Errorf("it was sent %v", took)
	}
}

// Once proved, a pid that is another process's now (its start not the one
// kept) is refused.
func TestEndpointUnreadPidUsedAgainIsRefused(t *testing.T) {
	b, k := unreadBed(t)
	ctx := context.Background()
	if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	k.set(func() { k.starts[b.stand.pid] = 300 })
	b.s.platforms.at(daemonAt{endpoint: true}.id()).forget()
	_, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder"))
	refusedUnread(t, err)
}

// stoppingStand is a daemon found running, pid a live process of the test's:
// asked to stop, it stops listening and its process ends.
type stoppingStand struct {
	pid  int
	stop func()
	mu   sync.Mutex
	took []string
}

func (d *stoppingStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.took = append(d.took, r.Method+" "+r.URL.Path)
	d.mu.Unlock()
	if r.URL.Path == "/v1/status" {
		send(w, 200, map[string]any{"protocolVersion": 2, "version": "v", "pid": d.pid, "sessions": 1})
		return
	}
	send(w, 200, map[string]any{})
	if r.URL.Path == "/v1/shutdown" {
		// Once its answer is sent, as pw stops.
		go func() { time.Sleep(50 * time.Millisecond); d.stop() }()
	}
}

// Found running with an environment that cannot be read: it is stopped and
// started again, and the one this Studio started is used.
func TestEndpointUnreadFoundRunningStartsAgain(t *testing.T) {
	b, k := unreadBed(t)
	old := exec.Command("sleep", "30")
	if err := old.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { old.Process.Kill() })
	ended := make(chan struct{})
	go func() { old.Wait(); close(ended) }()
	sock := filepath.Join(b.s.endpointState(), "pw", "code-"+HostKey()+".sock")
	os.MkdirAll(filepath.Dir(sock), 0o700)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{}
	found := &stoppingStand{pid: old.Process.Pid}
	found.stop = func() { srv.Close(); old.Process.Kill(); <-ended }
	srv.Handler = found
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	k.set(func() { k.starts[old.Process.Pid] = 10 })
	if _, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.started(), "args code daemon start\n") {
		t.Fatalf("not started again: %q", b.started())
	}
	found.mu.Lock()
	defer found.mu.Unlock()
	if !strings.Contains(strings.Join(found.took, ","), "POST /v1/shutdown") {
		t.Errorf("the one found was sent %v", found.took)
	}
	if took := b.stand.took(); len(took) == 0 || took[0] != "POST /v1/sessions" {
		t.Errorf("the one started was sent %v", took)
	}
}

// One found running that does not stop is refused as before.
func TestEndpointUnreadFoundRunningThatDoesNotStop(t *testing.T) {
	was := stopLimit
	stopLimit = 300 * time.Millisecond
	t.Cleanup(func() { stopLimit = was })
	b, k := unreadBed(t)
	old := exec.Command("sleep", "30")
	if err := old.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { old.Process.Kill(); old.Wait() })
	found := &stoppingStand{pid: old.Process.Pid, stop: func() {}}
	listenFound(t, b, found)
	k.set(func() { k.starts[old.Process.Pid] = 10 })
	_, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder"))
	refusedUnread(t, err)
	if b.started() != "" {
		t.Errorf("started while the old one ran: %q", b.started())
	}
}

// The kernel's own answers: the socket's peer is this process, of this
// account, and a process started after the clock was read started later.
func TestSocketPeerAndStart(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("not used here")
	}
	dir, err := os.MkdirTemp("", "pp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		if c, err := l.Accept(); err == nil {
			time.Sleep(time.Second)
			c.Close()
		}
	}()
	c, err := net.Dial("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	pid, uid, err := socketPeer(c)
	if err != nil || pid != os.Getpid() || uid != os.Getuid() {
		t.Fatalf("peer %d %d %v, want %d %d", pid, uid, err, os.Getpid(), os.Getuid())
	}
	before, err := startClock()
	if err != nil {
		t.Fatal(err)
	}
	if me, err := processStart(os.Getpid()); err != nil || me <= 0 || me > before {
		t.Fatalf("this process started at %d (%v), the clock says %d", me, err, before)
	}
	time.Sleep(30 * time.Millisecond)
	child := exec.Command("sleep", "5")
	if err := child.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { child.Process.Kill(); child.Wait() }()
	if st, err := processStart(child.Process.Pid); err != nil || st <= before {
		t.Fatalf("a process started after %d says %d (%v)", before, st, err)
	}
}
