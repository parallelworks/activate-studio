package terminal

import (
	"os"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A login shell on a plain ssh site rides on the pool's shared connection,
// so its output shows that connection works; no other shell's does.
func TestOnlyAShellOnAnSSHSiteIsHeardOnItsConnection(t *testing.T) {
	pool := remote.New(remote.Options{Getenv: os.Getenv, PwCLI: func() string { return "/bin/echo" }, GatewayBase: func() string { return "" }})
	s := &Routes{pool: pool}
	site, err := remote.SSHSite("someone@lab-host", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.movedOn(target{site: site}) == nil {
		t.Error("a shell on an ssh site is not heard")
	}
	for name, tg := range map[string]target{
		"this computer":           {local: true},
		"a cluster over pw ssh":   {site: "a-cluster"},
		"piko on an ssh site":     {site: site, piko: "chat-1"},
		"piko there, an ssh site": {site: site, pikoThere: true},
	} {
		if s.movedOn(tg) != nil {
			t.Errorf("%s is heard on the shared connection", name)
		}
	}
	if (&Routes{}).movedOn(target{site: site}) != nil {
		t.Error("heard with no pool")
	}
}
