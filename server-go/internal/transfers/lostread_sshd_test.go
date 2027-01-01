//go:build !windows

package transfers

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// slowOut is Lab disk's sshd running each command through a script that,
// while the file throttle-out is in dir, sends its output at about 640 KB
// a second (a slow link).
func slowOut(t *testing.T, dir string) string {
	w := filepath.Join(dir, "wrap-out.sh")
	script := `#!/bin/sh
d=` + dir + `
if [ -e "$d/throttle-out" ]; then
  t=$(mktemp)
  "${SHELL:-/bin/sh}" -c "$SSH_ORIGINAL_COMMAND" | { while dd bs=65536 count=1 iflag=fullblock status=none of="$t" 2>/dev/null && [ -s "$t" ]; do cat "$t"; sleep 0.1; done; rm -f "$t"; }
  exit 0
fi
exec "${SHELL:-/bin/sh}" -c "$SSH_ORIGINAL_COMMAND"
`
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return "ForceCommand " + w
}

// A studio-copy from Lab disk whose connection is lost partway through a
// file (the sshd's side of it ends, as when the computer goes away): the
// transfer says the connection was lost, as SFTP does, not that the file
// changed while it was copied.
func TestADownloadCutByALostConnectionSaysSo(t *testing.T) {
	dir := t.TempDir()
	r := newSSHDRig(t, slowOut(t, dir))
	big := filepath.Join(r.data, "big")
	os.MkdirAll(big, 0o755)
	if err := os.WriteFile(filepath.Join(big, "data.bin"), make([]byte, 16<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "throttle-out"), nil, 0o644)
	q := req(ActionCopy, "saved:disk", []string{"big"}, "computer:Downloads", "")
	q.Options.Mover = MoverCopy
	p, err := r.s.Plan(press(), single, q)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	tr, err := r.s.Start(press(), single, p.ID, ByUser, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if got, _ := r.s.Get(single, tr.ID); got.Bytes.Done > 1<<20 || finished(got.State) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := r.s.Get(single, tr.ID); finished(got.State) {
		t.Fatalf("the copy ended before the connection was lost: %s %s", got.State, got.Error)
	}
	// The connection's end on Lab disk's side goes.
	for _, pid := range treeOf(r.disk.d.Process.Pid)[1:] {
		syscall.Kill(pid, syscall.SIGKILL)
	}
	var got Transfer
	for i := 0; i < 600; i++ {
		if got, _ = r.s.Get(single, tr.ID); finished(got.State) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !finished(got.State) {
		t.Fatalf("the copy did not end: %s", got.State)
	}
	t.Logf("the copy: %s: %s", got.State, got.Error)
	if got.State == StateSucceeded || strings.Contains(got.Error, "changed while it was copied") || !strings.Contains(got.Error, "was lost before the file was read to its end") {
		t.Fatalf("the copy: %s: %q", got.State, got.Error)
	}
}
