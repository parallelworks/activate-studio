package agentsites

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/testshells"
)

// An agent's workspace is made on the cluster through the account's login
// shell, whichever it is, with ~ and $HOME read as the home folder.
func TestMakeWorkspaceThroughEachLoginShell(t *testing.T) {
	testshells.Each(t, func(t *testing.T, _, login string) {
		home := t.TempDir()
		f := newFixture(t, map[string]string{"PW_CLI": shSSH(t, login, home)})
		for ws, want := range map[string]string{"~/studio-agents/a-b": "studio-agents/a-b", "$HOME/work/x": "work/x"} {
			got, err := f.s.makeWorkspace(context.Background(), "cluster-a", "user-key", ws)
			if err != nil || got != filepath.Join(home, want) {
				t.Errorf("%s: %q %v", ws, got, err)
			}
		}
	})
}
