//go:build !windows

package userlibs

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// sharedClusterHarness: a Studio with sign-in on olivia's team-cluster,
// where bob signs in. olivia has shared her cluster gpu-b with bob; bob has
// a cluster of his own, own-box. pw ssh finds gpu-b with bob's key only by
// its full name.
func sharedClusterHarness(t *testing.T) (*harness, string) {
	h := newHarness(t, nil)
	t.Setenv("STUDIO_HOME_CLUSTER", "pw://olivia/team-cluster")
	exe(t, filepath.Join(h.dir, "pw"), `#!/bin/sh
case "$*" in
  "auth whoami"*) echo bob ;;
  "clusters ls"*) echo '[{"name":"gpu-b","user":"olivia","status":"active","type":"existing"},{"name":"own-box","user":"bob","status":"active","type":"existing"},{"name":"team-cluster","user":"olivia","status":"active","type":"existing"}]' ;;
  *) exit 1 ;;
esac
`)
	h.env["PW_CLI"] = filepath.Join(h.dir, "pw")
	h.m.P.FindCLI()
	home := filepath.Join(h.dir, "gpu-b-home")
	write(t, filepath.Join(home, "work", "notes.txt"), "notes\n")
	h.homes["pw://olivia/gpu-b"] = home
	h.failing["gpu-b"] = "gpu-b: 2026-11-30T09:00:00Z [ERROR] Cluster not found"
	h.failing["pw://olivia/other"] = "pw://olivia/other: 2026-11-30T09:00:00Z [ERROR] Cluster not found"
	h.auth = true
	h.user = &auth.User{ID: "bob", Username: "bob"}
	h.m.OwnerKey = func(owner, _ string) (string, bool) { return "key-" + owner, true }
	return h, home
}

// A cluster someone shared with the person is listed by its full name, so
// the one picked from the list is reached; the person's own clusters and
// the Studio's keep the names they had.
func TestASharedClusterIsListedAndReachedByItsFullName(t *testing.T) {
	h, _ := sharedClusterHarness(t)
	s := h.do(http.MethodGet, "/api/user-libraries/pw/systems", nil).Body
	var names []any
	for _, x := range s["systems"].([]any) {
		names = append(names, x.(map[string]any)["name"])
	}
	eq(t, names, []any{"pw://olivia/gpu-b", "own-box", "team-cluster"}, "listed")

	r := h.post("/api/user-libraries/space/test", map[string]any{"cluster": "pw://olivia/gpu-b", "sourceRoot": "~/work"})
	// Reached as bob: the steps past the session ran (GUFI there or not).
	if r.Body["error"] != nil || stepOf(r, "account") != true {
		t.Fatalf("check: %v", r.Body)
	}
	if !h.sawSession("pw://olivia/gpu-b", "key-bob") || h.sawSession("gpu-b", "key-bob") {
		t.Fatal("not reached by its full name with bob's key")
	}
	eq(t, h.do(http.MethodGet, "/api/user-libraries/folders?cluster=pw://olivia/gpu-b&path=~", nil).Status, 200, "folders")
	eq(t, h.post("/api/user-libraries/space/count", map[string]any{"cluster": "pw://olivia/gpu-b", "sourceRoot": "~/work"}).Status, 200, "count")
	c := h.post("/api/user-libraries/pw/test", map[string]any{"cluster": "pw://olivia/gpu-b", "indexRoot": "~/work"})
	eq(t, stepOf(c, "ssh"), true, "connect check: the session opened")
}

// One not shared with the person, or not running, says whose it is.
func TestASharedClusterNotFoundSaysWhoseItIs(t *testing.T) {
	h, _ := sharedClusterHarness(t)
	c := h.post("/api/user-libraries/pw/test", map[string]any{"cluster": "pw://olivia/other", "indexRoot": "~/idx"})
	eq(t, stepDetail(c, "ssh"), "other belongs to olivia on ACTIVATE, and it is not shared with your account or not running. Ask olivia to share other with you on ACTIVATE and start it, or choose another.", "not shared")
	for _, bad := range []string{"pw://-oProxyCommand=x/b", "pw://olivia/a/b", "pw://olivia/"} {
		eq(t, h.post("/api/user-libraries/space/test", map[string]any{"cluster": bad, "sourceRoot": "~/work"}).Status, 400, bad)
	}
}

func stepOf(a answer, name string) any {
	steps, _ := a.Body["steps"].([]any)
	for _, s := range steps {
		if m := s.(map[string]any); m["name"] == name {
			return m["ok"]
		}
	}
	return nil
}

// Every step, not only the connect check, says it in those words.
func TestEveryStepSaysAClusterWasNotFoundPlainly(t *testing.T) {
	h, _ := sharedClusterHarness(t)
	full := "other belongs to olivia on ACTIVATE, and it is not shared with your account or not running. Ask olivia to share other with you on ACTIVATE and start it, or choose another."
	bare := "gpu-b is not one of your running clusters. Start it on ACTIVATE, or choose another."
	for cluster, want := range map[string]string{"pw://olivia/other": full, "gpu-b": bare} {
		for what, r := range map[string]answer{
			"check":   h.post("/api/user-libraries/space/test", map[string]any{"cluster": cluster, "sourceRoot": "~/work"}),
			"folders": h.do(http.MethodGet, "/api/user-libraries/folders?cluster="+cluster+"&path=~", nil),
			"count":   h.post("/api/user-libraries/space/count", map[string]any{"cluster": cluster, "sourceRoot": "~/work"}),
			"build":   h.post("/api/user-libraries/space", map[string]any{"cluster": cluster, "sourceRoot": "~/work", "create": true}),
		} {
			eq(t, r.Body["error"], want, cluster+" "+what)
		}
	}
}
