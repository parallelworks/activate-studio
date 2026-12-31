//go:build !windows

package transfers

import (
	"context"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A transfer's mover that signs in on its own (a streamed command, an sftp
// subsystem, rsync's -e) does not try a system the pool knows refused the
// sign-in: it is told what that try was told.
func TestAMoverOfItsOwnTriesNoSystemThatRefused(t *testing.T) {
	var logins atomic.Int32
	p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }, Spawn: func(site, key, command string) *exec.Cmd {
		logins.Add(1)
		return exec.Command("bash", "-c", "echo 'ada@far.example.com: Permission denied (publickey).' >&2; exit 255")
	}})
	t.Cleanup(p.Close)
	site, err := remote.SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := PoolRunner{P: p}
	// Before any refusal each starts (nothing is run here).
	if _, err := run.Command(site, "", []string{"true"}); err != nil {
		t.Fatalf("Command before a refusal: %v", err)
	}
	if _, _, err := run.RemoteShell(site, ""); err != nil {
		t.Fatalf("RemoteShell before a refusal: %v", err)
	}
	if _, err := run.RunOnce(remote.Act(context.Background(), time.Now()), site, "", []string{"true"}, 10*time.Second, nil); err == nil {
		t.Fatal("the refused login went through")
	}
	was := logins.Load()
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "Permission denied") {
			t.Errorf("%s after the refusal: %v, want what the try was told", what, err)
		}
	}
	_, err = run.Command(site, "", []string{"true"})
	refused("Command", err)
	_, err = run.Subsystem(site, "", "sftp")
	refused("Subsystem", err)
	_, _, err = run.RemoteShell(site, "")
	refused("RemoteShell", err)
	if n := logins.Load(); n != was {
		t.Errorf("%d more logins", n-was)
	}
}
