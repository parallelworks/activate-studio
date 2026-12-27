package kb

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A copy started before the stop runs on as a job past its request: the
// stop waits for it, and until it is whole nothing is under the copy's
// name, only a name of its own in the same folder that nothing lists.
func TestACopyUnderWayIsWaitedForAndHasNoNameUntilWhole(t *testing.T) {
	r := newStopRig(t)
	os.MkdirAll(filepath.Join(r.root, "notes", "batch"), 0o755)
	os.MkdirAll(filepath.Join(r.root, "plans"), 0o755)
	os.WriteFile(filepath.Join(r.root, "notes", "batch", "a.md"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(r.root, "notes", "batch", "b.md"), []byte("b"), 0o644)
	held, release := make(chan string, 1), make(chan struct{})
	was := beforeName
	beforeName = func(tmp string) { held <- tmp; <-release }
	t.Cleanup(func() { beforeName = was })
	req := httptest.NewRequest("POST", "/api/kb/copy", strings.NewReader(`{"paths":["notes/batch"],"dest":"plans","async":true}`))
	req.Header.Set("Content-Type", "application/json")
	code, started := r.serve(req)
	id, ok := started["id"].(float64)
	if code != 200 || !ok {
		t.Fatalf("start: %d %v", code, started)
	}
	var tmp string
	select {
	case tmp = <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("the copy did not get under way")
	}
	if filepath.Dir(tmp) != filepath.Join(r.root, "plans") || !strings.HasPrefix(filepath.Base(tmp), ".studio-copy-") {
		t.Fatalf("the copy is made at %s", tmp)
	}
	if _, err := os.Lstat(filepath.Join(r.root, "plans", "batch")); err == nil {
		t.Fatal("the copy has its name before it is whole")
	}
	if _, b := r.serve(httptest.NewRequest("GET", "/api/kb/tree?path=plans&hidden=1", nil)); strings.Contains(jsonText(b), ".studio-copy-") {
		t.Errorf("the listing shows the copy under way: %v", b)
	}
	if recs, _ := os.ReadDir(filepath.Join(r.ix, "copies")); len(recs) != 1 {
		t.Errorf("records while it is made: %v", recs)
	}
	stopped := r.drain()
	select {
	case <-stopped:
		t.Fatal("the stop ended while a copy was under way")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the stop did not end once the copy had")
	}
	for _, n := range []string{"a", "b"} {
		if got, err := os.ReadFile(filepath.Join(r.root, "plans", "batch", n+".md")); err != nil || string(got) != n {
			t.Fatalf("the copy's %s.md: %q %v", n, got, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(r.root, "plans", ".studio-copy-*")); len(left) != 0 {
		t.Errorf("left under a name of its own: %v", left)
	}
	if left, _ := os.ReadDir(filepath.Join(r.ix, "copies")); len(left) != 0 {
		t.Errorf("records left: %v", left)
	}
	var job map[string]any
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, job = r.serve(httptest.NewRequest("GET", "/api/jobs/"+strconv.Itoa(int(id)), nil)); job["state"] != "running" {
			break
		}
	}
	if job["state"] != "done" {
		t.Errorf("job: %v", job)
	}
}

// A copy never takes a name made while it was copied: the copy is given
// up, and what was made there is left as it was.
func TestACopyNeverTakesANameMadeMeanwhile(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, ".studio-copy-x")
	dst := filepath.Join(dir, "plan.md")
	os.WriteFile(tmp, []byte("copy"), 0o644)
	os.WriteFile(dst, []byte("made meanwhile"), 0o644)
	f := &Files{Roots: Roots{KBRoot: dir}}
	if err := f.takeName(tmp, dst); err == nil || !strings.Contains(err.Error(), "was made while it was copied") {
		t.Fatalf("took the name: %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "made meanwhile" {
		t.Fatalf("plan.md: %q", got)
	}
}
