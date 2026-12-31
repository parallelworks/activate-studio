//go:build !windows

package transfers

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A transfer's commands started at once where no login can ride on one
// that is through (here a system not yet answered) make one login: the
// others start once it is through, or, where it was refused, are told the
// refusal and make none.
func TestATransfersCommandsStartedAtOnceMakeOneLogin(t *testing.T) {
	for _, refused := range []bool{true, false} {
		// Each login that runs leaves a line: a command made and never
		// started signs in nowhere.
		ran := filepath.Join(t.TempDir(), "logins")
		logins := func() int {
			b, _ := os.ReadFile(ran)
			return strings.Count(string(b), "\n")
		}
		p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }, Spawn: func(site, key, command string) *exec.Cmd {
			if refused {
				return exec.Command("bash", "-c", "echo >> "+ran+"; sleep 0.3; echo 'ada@far.example.com: Permission denied (publickey).' >&2; exit 255")
			}
			return exec.Command("bash", "-c", "echo >> "+ran+"; sleep 0.3; echo up")
		}})
		site, _ := remote.SSHSite("ada@far.example.com", 0, nil)
		run := PoolRunner{P: p}
		a, err := run.Command(site, "", []string{"true"})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := a.StdoutPipe()
		if err := a.Start(); err != nil {
			t.Fatal(err)
		}
		second := make(chan error, 1)
		go func() {
			b, err := run.Command(site, "", []string{"true"})
			if err == nil {
				if err = b.Start(); err == nil {
					err = b.Wait()
				}
			}
			second <- err
		}()
		time.Sleep(100 * time.Millisecond)
		if n := logins(); n != 1 {
			t.Errorf("refused %v: %d logins while the first is under way", refused, n)
		}
		io.Copy(io.Discard, out)
		a.Wait()
		err = <-second
		if refused {
			if err == nil || !strings.Contains(err.Error(), "Permission denied") {
				t.Errorf("the second after a refusal: %v", err)
			}
			if n := logins(); n != 1 {
				t.Errorf("%d logins for a refused system, want 1", n)
			}
		} else if err != nil {
			t.Errorf("the second once the first was through: %v", err)
		}
		p.Close()
	}
}
