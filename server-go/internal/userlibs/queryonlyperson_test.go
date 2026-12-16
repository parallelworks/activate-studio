//go:build !windows

package userlibs

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// On a Studio with sign-in, quinn's login on team-cluster runs only
// gufi_query (a forced command in quinn's authorized_keys); dot's runs a
// shell. Once quinn has tried, dot still adds a library there: the mark is
// quinn's, not the cluster's.
func TestOnePersonsQueryOnlyLoginLeavesOthersShells(t *testing.T) {
	h := newHarness(t, nil)
	t.Setenv("STUDIO_HOME_CLUSTER", "pw://olivia/team-cluster")
	homes := map[string]string{"key-quinn": filepath.Join(h.dir, "quinn"), "key-dot": filepath.Join(h.dir, "dot")}
	for _, home := range homes {
		write(t, filepath.Join(home, "work", "notes.txt"), "notes\n")
	}
	h.m.Pool = remote.New(remote.Options{IndexBase: h.m.IndexBase, Getenv: func(k string) string { return h.env[k] },
		SSHLocal: func([]string, time.Duration) remote.LocalResult { return remote.LocalResult{Code: 255} },
		Spawn: func(site, key, command string) *exec.Cmd {
			cmd := exec.Command("bash", "-c", command)
			if key == "key-quinn" {
				cmd = exec.Command("bash", "-c", `case "$CMD" in gufi_query|"gufi_query "*) eval "$CMD" ;; *) echo "This account runs only gufi_query." >&2; exit 1 ;; esac`)
			}
			cmd.Env = append([]string{"HOME=" + homes[key], "PATH=/usr/bin:/bin", "CMD=" + command}, noNetwork...)
			return cmd
		}})
	t.Cleanup(h.m.Pool.Close)
	h.m.eng = nil
	h.m.Runners = &remote.Runners{Pool: h.m.Pool}
	h.auth = true
	h.m.OwnerKey = func(owner, _ string) (string, bool) { return "key-" + owner, true }
	check := map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work"}

	h.user = &auth.User{ID: "quinn", Username: "quinn"}
	// quinn's check reads the folder as an index to connect, with no error.
	q := h.post("/api/user-libraries/space/test", check)
	if q.Body["queryOnly"] != true || q.Body["error"] != nil {
		t.Fatalf("quinn: %v", q.Body)
	}
	match(t, stepDetail(q, "ssh"), `runs only gufi_query`, "quinn")

	h.user = &auth.User{ID: "dot", Username: "dot"}
	// dot's session runs a shell: the steps past it ran (GUFI there or not).
	r := h.post("/api/user-libraries/space/test", check)
	if r.Body["error"] != nil || stepOk(r, "account") != true {
		t.Fatalf("dot, after quinn: %v", r.Body)
	}
	eq(t, h.do("GET", "/api/user-libraries/folders?cluster=team-cluster&path=~", nil).Status, 200, "dot's folder list")
	eq(t, h.post("/api/user-libraries/space/count", check).Status, 200, "dot's count")
}

func stepOk(a answer, name string) any {
	steps, _ := a.Body["steps"].([]any)
	for _, s := range steps {
		if m := s.(map[string]any); m["name"] == name {
			return m["ok"]
		}
	}
	return nil
}
