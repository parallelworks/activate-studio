package index

import (
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
)

// In a Studio that restarts itself, Check again after a change made while
// the place's disk was away says the Studio restarts by itself (the change
// asked for it), never to restart it by hand; one that cannot restart
// itself says how it is restarted.
func TestARecheckAfterAChangeSaysItRestarts(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	pl := f.place()
	os.Rename(pl, pl+"-away")
	os.Mkdir(pl, 0o755)
	g := f.boot(f.kb).settled()
	if v := g.accessView(); !v.PlaceMissing || v.RestartBy != "server" {
		t.Fatalf("away, started by hand: %+v", v)
	}
	t.Setenv("STUDIO_RESTARTABLE", "1")
	var stops atomic.Int64
	g.a.SetStopper(func(int) { stops.Add(1) })
	g.try(false)
	if !g.ix.movedAway() {
		t.Fatal("turning it off while the disk is away moved nothing")
	}
	os.Remove(pl)
	os.Rename(pl+"-away", pl)
	code, body, raw := g.do("POST", "/api/index/access", map[string]any{"recheck": true})
	r, _ := body["recheck"].(map[string]any)
	if code != 200 || r["restarts"] != true || r["restartBy"] != "" {
		t.Errorf("checked again after the change: %d %s", code, raw)
	}
}
