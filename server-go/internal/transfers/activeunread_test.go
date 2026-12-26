package transfers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The list of transfers under way is not written over while it cannot be
// read: a new transfer is refused, and once it reads, the transfers it
// holds from before the start are settled as a start settles them, and the
// new one goes.
func TestTransfersUnderWayNotReadAreNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	r := newRig(t)
	write(t, filepath.Join(r.kb, "x.txt"), "x")
	running := Transfer{ID: "abc", State: StateRunning, RequestedAt: iso(time.Now()), Destination: End{Location: "saved:b"}}
	b, _ := json.Marshal(activeFile{[]*rec{{Transfer: running}}})
	file := filepath.Join(r.dir, "ix", "transfers", "active.json")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, b, 0o600)
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600) })

	s := New(r.s.d)
	s.Restore(context.Background())
	r.s = s
	for what, do := range map[string]func(id string) error{
		"start": func(id string) error { _, err := s.Start(context.Background(), single, id, ByUser, ""); return err },
		"hold":  func(id string) error { _, err := s.Hold(context.Background(), single, id, "c1"); return err },
	} {
		p := r.mustPlan(single, req(ActionCopy, "library:kb", []string{"x.txt"}, "saved:a", ""))
		if err := do(p.ID); statusOf(err) != 409 || !strings.Contains(messageOf(err), "active.json") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	os.Chmod(file, 0o600)
	if got, _ := os.ReadFile(file); string(got) != string(b) {
		t.Fatalf("written over: %s", got)
	}
	p := r.mustPlan(single, req(ActionCopy, "library:kb", []string{"x.txt"}, "saved:a", ""))
	tr, err := s.Start(context.Background(), single, p.ID, ByUser, "")
	if err != nil {
		t.Fatalf("read again: %v", err)
	}
	if old, _ := s.Get(single, "abc"); old.State != StateInterrupted {
		t.Errorf("the transfer from before is not settled: %+v", old)
	}
	if tr = r.wait(single, tr.ID); tr.State != StateSucceeded {
		t.Errorf("the new one: %+v", tr)
	}
}
