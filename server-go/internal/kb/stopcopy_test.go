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
	if _, err := f.takeName(tmp, dst); err == nil || !strings.Contains(err.Error(), "was made while it was copied") {
		t.Fatalf("took the name: %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "made meanwhile" {
		t.Fatalf("plan.md: %q", got)
	}
}

// Where the link answers "exists" for the link it made itself (NFS, its
// first answer lost), the name is the copy's, and the copy is done.
func TestACopyKnowsTheNameItsOwnLinkMade(t *testing.T) {
	dir := t.TempDir()
	tmp, dst := filepath.Join(dir, ".studio-copy-x"), filepath.Join(dir, "plan.md")
	os.WriteFile(tmp, []byte("copy"), 0o644)
	// The first link was made, and its answer lost.
	if err := os.Link(tmp, dst); err != nil {
		t.Skip("no links here:", err)
	}
	f := &Files{Roots: Roots{KBRoot: dir}}
	if left, err := f.takeName(tmp, dst); err != nil || left {
		t.Fatalf("the copy: left %v, %v", left, err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "copy" {
		t.Fatalf("plan.md: %q", got)
	}
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Errorf("its own name is still there: %v", err)
	}
}

// A copy that has its name is done, though the name it was made under
// cannot be removed: the person is told it was copied, and the record
// stays for the next start, which removes that name and leaves the copy.
func TestACopyWhoseOwnNameStaysIsDoneAndClearedAtTheNextStart(t *testing.T) {
	r := newStopRig(t)
	os.MkdirAll(filepath.Join(r.root, "notes"), 0o755)
	os.WriteFile(filepath.Join(r.root, "notes", "a.md"), []byte("words"), 0o644)
	was := removeName
	removeName = func(string) error { return os.ErrPermission }
	t.Cleanup(func() { removeName = was })
	req := httptest.NewRequest("POST", "/api/kb/copy", strings.NewReader(`{"paths":["notes/a.md"],"dest":""}`))
	req.Header.Set("Content-Type", "application/json")
	if code, b := r.serve(req); code != 200 || !strings.Contains(jsonText(b), `"to":"a.md"`) {
		t.Fatalf("the copy: %d %v", code, b)
	}
	if got, _ := os.ReadFile(filepath.Join(r.root, "a.md")); string(got) != "words" {
		t.Fatalf("a.md: %q", got)
	}
	left, _ := filepath.Glob(filepath.Join(r.root, ".studio-copy-*"))
	recs, _ := os.ReadDir(filepath.Join(r.ix, "copies"))
	if len(left) != 1 || len(recs) != 1 {
		t.Fatalf("left %v, records %v", left, recs)
	}
	removeName = was
	r.a.Start(t.Context())
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if recs, _ = os.ReadDir(filepath.Join(r.ix, "copies")); len(recs) == 0 {
			break
		}
	}
	if _, err := os.Lstat(left[0]); !os.IsNotExist(err) {
		t.Errorf("the next start left %s: %v", left[0], err)
	}
	if got, _ := os.ReadFile(filepath.Join(r.root, "a.md")); string(got) != "words" {
		t.Errorf("a.md after the next start: %q", got)
	}
}

// While a copy is made, the name it is made under shows no more than its
// own name will: it is in the same folder (which gives it the folder's
// inherited ACL and group, as the copy would get), has the source's mode,
// and becomes the copy itself, the same file, so nothing of it changes as
// it takes its name.
func TestACopysOwnNameIsTheCopyWithItsModeInItsFolder(t *testing.T) {
	r := newStopRig(t)
	os.MkdirAll(filepath.Join(r.root, "plans"), 0o755)
	src := filepath.Join(r.root, "secret.md")
	os.WriteFile(src, []byte("s"), 0o600)
	os.Chmod(src, 0o600)
	var during os.FileInfo
	var tmp string
	was := beforeName
	beforeName = func(p string) { tmp = p; during, _ = os.Lstat(p) }
	t.Cleanup(func() { beforeName = was })
	req := httptest.NewRequest("POST", "/api/kb/copy", strings.NewReader(`{"paths":["secret.md"],"dest":"plans"}`))
	req.Header.Set("Content-Type", "application/json")
	if code, b := r.serve(req); code != 200 {
		t.Fatalf("copy: %d %v", code, b)
	}
	if during == nil || filepath.Dir(tmp) != filepath.Join(r.root, "plans") {
		t.Fatalf("the copy was made at %q", tmp)
	}
	if during.Mode().Perm() != 0o600 {
		t.Errorf("made with mode %v, the source's is 0600", during.Mode().Perm())
	}
	after, err := os.Lstat(filepath.Join(r.root, "plans", "secret.md"))
	if err != nil || !os.SameFile(during, after) || after.Mode().Perm() != 0o600 {
		t.Errorf("the copy is not the file it was made as: %v %v", after, err)
	}
}
