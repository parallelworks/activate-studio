package pwcode

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// restarted is the Studio started again: a Service of its own, nothing in
// memory, on the same folder and the same kernel.
func restarted(b *endpointBed, k *kernel) *Service {
	s := New(b.s.p)
	s.checkPlatform = true
	s.processOf = b.s.processOf
	k.use(s)
	return s
}

// A daemon proved this Studio's is kept so in the Studio's own folder, for
// a Studio started again: whole, 0600, with its pid, its start and this
// boot.
func TestEndpointProofIsKept(t *testing.T) {
	b, _ := unreadBed(t)
	if _, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(b.s.endpointBase(), proofName)
	fi, err := os.Stat(f)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	var k keptProof
	raw, _ := os.ReadFile(f)
	if json.Unmarshal(raw, &k) != nil || k != (keptProof{PID: b.stand.pid, Start: 200, Boot: "boot-1"}) {
		t.Fatalf("kept %s", raw)
	}
	if left, _ := filepath.Glob(f + ".*"); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

// Started again with a turn running in the daemon, the Studio takes the
// daemon it proved before as its own: it is not stopped, nothing is
// started, and the chat goes on in it.
func TestEndpointRestartKeepsTheDaemon(t *testing.T) {
	b, k := unreadBed(t)
	ctx := context.Background()
	if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	os.Remove(b.ran)
	b.stand.took()
	s := restarted(b, k)
	if _, err := CreateSession(ctx, s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	if b.started() != "" {
		t.Errorf("started again: %q", b.started())
	}
	if took := strings.Join(b.stand.took(), ","); strings.Contains(took, "shutdown") || !strings.Contains(took, "POST /v1/sessions") {
		t.Errorf("the daemon was sent %s", took)
	}
}

// What was kept is believed only all of it: another boot of the system,
// another start of the pid (another process has it), or a pid that is not
// the socket's peer, and the daemon is not taken as the Studio's. (The
// bed's pid has ended, so it is refused and sent nothing; one that runs is
// stopped and started again, below.)
func TestEndpointKeptProofNotBelieved(t *testing.T) {
	for name, change := range map[string]func(k *kernel, f string, pid int){
		"another boot":     func(k *kernel, _ string, _ int) { k.boot = "boot-2" },
		"no boot known":    func(k *kernel, _ string, _ int) { k.boot = "" },
		"another start":    func(_ *kernel, f string, pid int) { writeKept(f, keptProof{PID: pid, Start: 199, Boot: "boot-1"}) },
		"another pid kept": func(_ *kernel, f string, pid int) { writeKept(f, keptProof{PID: pid + 1, Start: 200, Boot: "boot-1"}) },
		"not the peer":     func(k *kernel, _ string, pid int) { k.peer = pid + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			b, k := unreadBed(t)
			ctx := context.Background()
			if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
				t.Fatal(err)
			}
			b.stand.took()
			k.set(func() { change(k, filepath.Join(b.s.endpointBase(), proofName), b.stand.pid) })
			_, err := CreateSession(ctx, restarted(b, k).Endpoint(), endpointSession("inference-server/lab/coder"))
			refusedUnread(t, err)
			if took := b.stand.took(); len(took) != 0 {
				t.Errorf("it was sent %v", took)
			}
		})
	}
}

func writeKept(f string, k keptProof) {
	b, _ := json.Marshal(k)
	os.WriteFile(f, b, 0o600)
}

// A kept file that is missing or cannot be read: the daemon found running
// is stopped and started again, as before.
func TestEndpointKeptProofMissingStartsAgain(t *testing.T) {
	for name, spoil := range map[string]func(f string){
		"missing":     func(f string) { os.Remove(f) },
		"not JSON":    func(f string) { os.WriteFile(f, []byte("{pid"), 0o600) },
		"not allowed": func(f string) { os.Chmod(f, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			if name == "not allowed" && os.Getuid() == 0 {
				t.Skip("root reads it")
			}
			b, k := unreadBed(t)
			old := exec.Command("sleep", "30")
			if err := old.Start(); err != nil {
				t.Skip(err)
			}
			t.Cleanup(func() { old.Process.Kill() })
			ended := make(chan struct{})
			go func() { old.Wait(); close(ended) }()
			// What an earlier run kept of it, then spoiled.
			f := filepath.Join(b.s.endpointBase(), proofName)
			os.MkdirAll(filepath.Dir(f), 0o700)
			writeKept(f, keptProof{PID: old.Process.Pid, Start: 10, Boot: "boot-1"})
			spoil(f)
			t.Cleanup(func() { os.Chmod(f, 0o600) })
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
			k.set(func() { k.starts[old.Process.Pid] = 10; k.peer = old.Process.Pid })
			// The one started again answers as the bed's stand.
			go func() { <-ended; k.set(func() { k.peer = b.stand.pid }) }()
			if _, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
				t.Fatal(err)
			}
			found.mu.Lock()
			defer found.mu.Unlock()
			if !strings.Contains(strings.Join(found.took, ","), "POST /v1/shutdown") || !strings.HasPrefix(b.started(), "args code daemon start\n") {
				t.Errorf("not stopped and started again: %v %q", found.took, b.started())
			}
		})
	}
}
