//go:build linux

package pikoinstall

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestRealPikoListSaysAKeyRefused: what the real piko's list says of the
// entry the Studio handed it where the endpoint refuses its key, and where
// it takes the key again, is what the install and the pickers read
// (ListRefused): the entry lists no model with a refused key, and lists
// its model once the key is right, with nothing restarted. PIKO_REAL_PW
// names the pw, or "fetch" with PIKO_REAL_PLATFORM (CI); Linux, in a
// network of its own.
func TestRealPikoListSaysAKeyRefused(t *testing.T) {
	pw := os.Getenv("PIKO_REAL_PW")
	if pw == "" {
		t.Skip("PIKO_REAL_PW names no pw")
	}
	if pw == "fetch" {
		cmd := exec.Command("unshare", "-rmnpf", "--mount-proc", "--", "sh", "-c", `ip link set lo up && exec "$0" -test.run='^TestRealPikoListSaysAKeyRefused$' -test.v -test.count=1`, os.Args[0])
		cmd.Env = append(os.Environ(), "PIKO_REAL_PW="+fetchPW(t))
		out, err := cmd.CombinedOutput()
		for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			t.Log(line)
		}
		if err != nil {
			t.Fatalf("in its own network: %v", err)
		}
		return
	}
	home := t.TempDir()
	m := &Module{Home: home, Base: t.TempDir(), Getenv: func(k string) string {
		return map[string]string{"HOME": home, "PATH": "/usr/bin:/bin", "STUDIO_PIKO_TOKEN": "file"}[k]
	}, FindPW: func() string { return pw }}
	stand := &endpointStand{token: "tok-right"}
	srv := httptest.NewServer(stand)
	defer srv.Close()
	ctx := context.Background()
	name, err := m.Hand(ctx, StudioEndpoint{URL: srv.URL + "/v1", Token: "tok-wrong"}, "trial")
	if err != nil {
		t.Fatal(err)
	}
	models, failed, err := m.Models(ctx)
	t.Logf("refused: models %v, failed %+v, err %v", models, failed, err)
	if len(models) != 0 || len(failed) != 1 || failed[0].Endpoint != name || !ListRefused(failed[0]) {
		t.Errorf("the list's refusal is not one the Studio knows: %v %+v", models, failed)
	}
	if got := m.LearnHandedModel(ctx); got != "" {
		t.Errorf("a model learned with the key refused: %q", got)
	}
	if _, err := m.Hand(ctx, StudioEndpoint{URL: srv.URL + "/v1", Token: "tok-right"}, ""); err != nil {
		t.Fatal(err)
	}
	models, failed, err = m.Models(ctx)
	t.Logf("taken: models %v, failed %+v, err %v", models, failed, err)
	if len(models) != 1 || models[0].Model != "coder" || len(failed) != 0 {
		t.Errorf("the right key lists no model: %v %+v", models, failed)
	}
	if got := m.LearnHandedModel(ctx); got != "inference-server/"+name+"/coder" {
		t.Errorf("the model learned after the key was put right: %q", got)
	}
}
