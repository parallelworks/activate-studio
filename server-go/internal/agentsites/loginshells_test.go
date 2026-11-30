//go:build !windows

package agentsites

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// loginShells is each login shell a cluster account may have that is
// installed here, by name and path. One that is missing is skipped, or
// fails the test when STUDIO_TEST_SHELLS=all (CI's go job installs them).
func loginShells(t *testing.T) [][2]string {
	t.Helper()
	var out [][2]string
	for _, name := range []string{"sh", "bash", "dash", "zsh", "csh", "tcsh"} {
		p, err := exec.LookPath(name)
		if err != nil {
			if os.Getenv("STUDIO_TEST_SHELLS") == "all" {
				t.Fatalf("%s is not installed, and STUDIO_TEST_SHELLS=all", name)
			}
			t.Logf("%s is not installed here", name)
			continue
		}
		out = append(out, [2]string{name, p})
	}
	return out
}

// An agent's workspace is made on the cluster through the account's login
// shell, whichever it is, with ~ and $HOME read as the home folder.
func TestMakeWorkspaceThroughEachLoginShell(t *testing.T) {
	for _, sh := range loginShells(t) {
		t.Run(sh[0], func(t *testing.T) {
			home := t.TempDir()
			f := newFixture(t, map[string]string{"PW_CLI": shSSH(t, sh[1], home)})
			for ws, want := range map[string]string{"~/studio-agents/a-b": "studio-agents/a-b", "$HOME/work/x": "work/x"} {
				got, err := f.s.makeWorkspace(context.Background(), "cluster-a", "user-key", ws)
				if err != nil || got != filepath.Join(home, want) {
					t.Errorf("%s: %q %v", ws, got, err)
				}
			}
		})
	}
}
