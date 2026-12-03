//go:build !windows

package userlibs

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// The Studio's own cluster belongs to whoever deployed it. pw ssh looks a
// bare name up among the clusters of the key it is given, so another person
// reaches it only by its full name, pw://<owner>/<name>.

func TestHomeSiteNames(t *testing.T) {
	t.Setenv("STUDIO_HOME_CLUSTER", "pw://olivia/team-cluster")
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"team-cluster", "pw://olivia/team-cluster", true},
		{"pw://olivia/team-cluster", "pw://olivia/team-cluster", true},
		{"cluster-b", "cluster-b", true},
		// Someone else's cluster by its full name, as one shared with the
		// person is reached; pw ssh decides whether they may.
		{"pw://eve/team-cluster", "pw://eve/team-cluster", true},
		{"pw://eve/cluster-b", "pw://eve/cluster-b", true},
		{"pw://-oProxyCommand=x/b", "", false},
		{"pw://eve/b/c", "", false},
		{"pw://eve/", "", false},
		{"-oProxyCommand=x", "", false},
		{"", "", false},
	} {
		got, ok := clusterSite(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("clusterSite(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if !sameSite("team-cluster", "pw://olivia/team-cluster") || sameSite("cluster-b", "pw://olivia/team-cluster") {
		t.Error("sameSite")
	}

	// Named bare by the operator: nothing to add, and nothing changes.
	t.Setenv("STUDIO_HOME_CLUSTER", "team-cluster")
	if got, ok := clusterSite("team-cluster"); got != "team-cluster" || !ok {
		t.Errorf("bare home: %q %v", got, ok)
	}
	t.Setenv("STUDIO_HOME_CLUSTER", "")
	t.Setenv("PW_USER", "olivia")
	t.Setenv("PW_POOL_NAME", "team-cluster")
	if got, _ := clusterSite("team-cluster"); got != "pw://olivia/team-cluster" {
		t.Errorf("workflow deployment: %q", got)
	}
}

func TestHomeNotSharedSaysWhatToDo(t *testing.T) {
	t.Setenv("STUDIO_HOME_CLUSTER", "pw://olivia/team-cluster")
	said := "team-cluster: 2026-11-30T09:00:00Z [ERROR] Cluster not found"
	match(t, homeNotShared("team-cluster", said), `^team-cluster is the cluster this Studio runs on, and it belongs to olivia on ACTIVATE\. .*Ask olivia to share team-cluster with you on ACTIVATE`, "not shared")
	match(t, homeNotShared("pw://olivia/team-cluster", said), `Ask olivia to share`, "by its full name")
	match(t, pwAdvice(said, "pw://olivia/team-cluster"), `Ask olivia to share team-cluster`, "the connection test's advice")
	eq(t, homeNotShared("cluster-b", "cluster-b: [ERROR] Cluster not found"), "", "another cluster")
	eq(t, homeNotShared("team-cluster", "bash: gufi_query: command not found"), "", "a command missing there")
	eq(t, homeNotShared("team-cluster", "Connection timed out"), "", "something else")
	match(t, pwAdvice("cluster-b: Cluster not found", "cluster-b"), `^cluster-b is not one of your running clusters`, "another cluster's advice is unchanged")
	t.Setenv("STUDIO_HOME_CLUSTER", "team-cluster")
	match(t, homeNotShared("team-cluster", said), `Ask the person who runs this Studio to share team-cluster`, "owner not known")
}

// homeHarness is a Studio with sign-in on olivia's cluster team-cluster,
// where pw ssh finds it by its full name and, with anyone's key but
// olivia's, finds nothing by its bare one.
func homeHarness(t *testing.T, viewer string) (*harness, string) {
	h, _ := buildHarness(t)
	t.Setenv("STUDIO_HOME_CLUSTER", "")
	h.env["PW_USER"], h.env["PW_POOL_NAME"] = "olivia", "team-cluster"
	t.Setenv("PW_USER", "olivia")
	t.Setenv("PW_POOL_NAME", "team-cluster")
	h.m.GufiBin = fakeBundle(t, gufiBinDir())
	home := filepath.Join(h.dir, "team-home")
	os.MkdirAll(home, 0o755)
	h.homes["pw://olivia/team-cluster"] = home
	if viewer != "olivia" {
		h.failing["team-cluster"] = "team-cluster: 2026-11-30T09:00:00Z [ERROR] Cluster not found"
	} else {
		h.homes["team-cluster"] = home
	}
	h.auth = true
	h.user = &auth.User{ID: viewer, Username: viewer}
	h.m.OwnerKey = func(owner, _ string) (string, bool) { return "key-" + owner, true }
	return h, home
}

func TestSomeoneElseReachesTheStudiosClusterByName(t *testing.T) {
	h, home := homeHarness(t, "bob")

	r := h.post("/api/user-libraries/space/test", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/studio"})
	if r.Body["ok"] != true {
		t.Fatalf("check: %v", r.Body)
	}
	if !h.sawSession("pw://olivia/team-cluster", "key-bob") {
		t.Fatal("not reached by its full name with bob's key")
	}
	if h.sawSession("team-cluster", "key-bob") {
		t.Fatal("reached by its bare name")
	}
	os.MkdirAll(filepath.Join(home, "work"), 0o755)
	f := h.do(http.MethodGet, "/api/user-libraries/folders?cluster=team-cluster&path=~", nil)
	eq(t, f.Status, 200, "folders listed")
	c := h.post("/api/user-libraries/space/count", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work"})
	eq(t, c.Status, 200, "counted")

	b := h.post("/api/user-libraries/space", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/studio", "create": true, "depth": "names"})
	if b.Status != 200 || b.Body["site"] != "pw://olivia/team-cluster" {
		t.Fatalf("made: %v", b.Body)
	}
	eq(t, h.waitFor(b.Body["id"].(string))["state"], "ready", "built")
	again := h.post("/api/user-libraries/space", map[string]any{"cluster": "pw://olivia/team-cluster", "sourceRoot": "~/studio", "create": true, "depth": "names"})
	match(t, again.Body["error"], `is already your library`, "one library, however the cluster is named")
}

func TestSomeoneElseIsToldToAskForTheStudiosCluster(t *testing.T) {
	h, _ := homeHarness(t, "bob")
	delete(h.homes, "pw://olivia/team-cluster")
	h.failing["pw://olivia/team-cluster"] = "pw://olivia/team-cluster: 2026-11-30T09:00:00Z [ERROR] Cluster not found"

	for _, r := range []answer{
		h.post("/api/user-libraries/space/test", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/studio"}),
		h.post("/api/user-libraries/space/test", map[string]any{"sourceRoot": "~/studio"}),
		h.do(http.MethodGet, "/api/user-libraries/folders?cluster=team-cluster&path=~", nil),
		h.post("/api/user-libraries/space/count", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work"}),
	} {
		match(t, r.Body["error"], `^team-cluster is the cluster this Studio runs on, and it belongs to olivia on ACTIVATE\. .*Ask olivia to share team-cluster with you`, "what to do")
	}
	h.failing["cluster-b"] = "cluster-b: [ERROR] Cluster not found"
	o := h.post("/api/user-libraries/space/test", map[string]any{"cluster": "cluster-b", "sourceRoot": "~/studio"})
	eq(t, o.Body["error"], "cluster-b is not one of your running clusters. Start it on ACTIVATE, or choose another.", "another cluster: not the Studio's")
}

func TestTheOwnerReachesTheirClusterAsBefore(t *testing.T) {
	h, _ := homeHarness(t, "olivia")
	r := h.post("/api/user-libraries/space/test", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/studio"})
	if r.Body["ok"] != true || !h.sawSession("pw://olivia/team-cluster", "key-olivia") {
		t.Fatalf("owner: %v", r.Body)
	}
	b := h.post("/api/user-libraries/space", map[string]any{"sourceRoot": "~/studio", "create": true, "depth": "names"})
	if b.Status != 200 || b.Body["site"] != "pw://olivia/team-cluster" {
		t.Fatalf("made: %v", b.Body)
	}
	eq(t, h.waitFor(b.Body["id"].(string))["state"], "ready", "built")
}

// A folder the owner shared from a space they named bare is reached by
// another person on the Studio's cluster by its full name.
func TestSharedOnTheStudiosClusterReachedByItsFullName(t *testing.T) {
	h, _ := homeHarness(t, "bob")
	b, _ := json.Marshal([]Share{{ID: "s1", Owner: "olivia", OwnerAccount: "olivia", Site: "team-cluster", Folder: "/home/olivia/studio/a", Kind: "everyone", Access: "read"}})
	if err := os.WriteFile(h.m.sharesFile(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got := h.do(http.MethodGet, "/api/user-libraries/shared-with-me", nil)
	if un, _ := got.Body["unreached"].([]any); len(un) != 0 {
		t.Fatalf("not reached: %v", got.Body)
	}
	if !h.sawSession("pw://olivia/team-cluster", "key-bob") || h.sawSession("team-cluster", "key-bob") {
		t.Fatal("not reached by its full name with bob's key")
	}
}
