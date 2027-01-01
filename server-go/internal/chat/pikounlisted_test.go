package chat

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A cluster whose pw could not list its sign-ins: nothing is sent there,
// and the chat says why in the words the window shows. Its piko running
// is refused as it does not say its platform; with none running, none is
// started, and the chat says pw did not list its sign-ins and what to run.
func TestAMachineWhosePwCannotListItsSignInsSaysSo(t *testing.T) {
	for name, want := range map[string]string{
		"running":      "piko on testcluster does not say which ACTIVATE platform it runs on",
		"none running": "pw on testcluster did not list its sign-ins: pw context ls ended with status 1. Run pw context ls there to see why.",
	} {
		t.Run(name, func(t *testing.T) {
			pwcode.TestPlatformCheck(true)
			t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
			f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
			m := unsignedCluster(t, f, &clusterWhoami{said: "cy", code: 0})
			d := pwSites().Daemon
			d.SetContextsSpawn(func(resource, key, remote string) *exec.Cmd {
				return exec.Command("printf", "%s", "Welcome to the cluster\nstudio-pw-contexts-begin\n\nstudio-pw-contexts-end 1\n")
			})
			if name == "none running" {
				// What pw's read-only proxy says with no daemon there.
				d.SetBridgeSpawnRead(func(resource, key string) *exec.Cmd {
					return exec.Command("sh", "-c", "echo 'Error: dial daemon socket: connect: no such file or directory' >&2; exit 1")
				})
			}
			c := m.Conv.CreateWith(nil, "cy", nil, nil)
			if sse := sendAs(t, m, "cy", c.ID, "u1", "", ""); !strings.Contains(sse, want) {
				t.Errorf("missing %q in\n%s", want, sse)
			}
			f.mu.Lock()
			sent := len(f.messages)
			f.mu.Unlock()
			if sent != 0 {
				t.Fatalf("sent: %d", sent)
			}
		})
	}
}
