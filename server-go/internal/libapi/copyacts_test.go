package libapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// refusedComputer is a computer whose sign-in is refused, with the first
// refusal kept: logins is how many logins a context's call makes there.
func refusedComputer(t *testing.T) (logins func(ctx context.Context) int64) {
	t.Helper()
	var n atomic.Int64
	p := remote.New(remote.Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		n.Add(1)
		return exec.Command("bash", "-c", "echo 'me@box: Permission denied (publickey).' >&2; exit 255")
	}})
	t.Cleanup(p.Shutdown)
	site, err := remote.SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.RunOnce(remote.Auto(context.Background()), site, "", []string{"true"}, 10*time.Second, nil)
	return func(ctx context.Context) int64 {
		was := n.Load()
		p.RunOnce(ctx, site, "", []string{"true"}, 10*time.Second, nil)
		return n.Load() - was
	}
}

// press is a request a person made, as the server's dispatch marks it.
func (f *buildFixture) press(method, u string) int {
	r := httptest.NewRequest(method, u, nil)
	r = r.WithContext(remote.ActOfRequest(r.Context(), r.Header))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w.Code
}

// copyFixture is a build fixture with copy libraries of folders here,
// standing in for a computer, built and ready.
func copyFixture(t *testing.T, names ...string) *buildFixture {
	f := newBuildFixture(t)
	saved := copyKinds
	copyKinds = append(slices.Clone(copyKinds), transfers.KindComputer)
	t.Cleanup(func() { copyKinds = saved })
	for _, name := range names {
		put(t, filepath.Join(f.dir, "Downloads", name, "a.md"), "x\n")
		if code, b := f.call("POST", "/api/libraries/copy", map[string]any{"location": "computer:Downloads", "path": name, "every": 60}); code != 200 {
			t.Fatalf("add %s: %d %v", name, code, b)
		}
		f.waitReady(name)
	}
	return f
}

// Update now and Rebuild run on the builds' own context, apart from the
// request: each carries the press, so after a refusal it tries the
// computer once, as the press would, and a second call of the same press
// does not.
func TestUpdateNowOfACopyTriesAsThePress(t *testing.T) {
	f := copyFixture(t, "share")
	logins := refusedComputer(t)
	got := make(chan context.Context, 1)
	copyLook = func(b *builds, ctx context.Context, id string, accept bool, look string) { got <- ctx }
	t.Cleanup(func() { copyLook = (*builds).update })
	if code := f.press("POST", "/api/libraries/share/update"); code != 200 {
		t.Fatalf("update now: %d", code)
	}
	ctx := <-got
	if n := logins(ctx); n != 1 {
		t.Fatalf("Update now's look after a refusal: %d logins, want 1", n)
	}
	if n := logins(ctx); n != 0 {
		t.Fatalf("its second call: %d logins, want 0", n)
	}
}

func TestRebuildOfACopyTriesAsThePress(t *testing.T) {
	f := copyFixture(t, "share")
	logins := refusedComputer(t)
	got := make(chan context.Context, 1)
	var ctx context.Context
	copyPull = func(b *builds, ctx context.Context, id string, wait, accept bool, look string, progress progressFn) (transfers.PullResult, bool, error) {
		got <- ctx
		return transfers.PullResult{}, true, errors.New("held by the test")
	}
	t.Cleanup(func() { copyPull = (*builds).pull })
	if code := f.press("POST", "/api/libraries/share/rebuild"); code != 200 {
		t.Fatalf("rebuild: %d", code)
	}
	select {
	case ctx = <-got:
	case <-time.After(20 * time.Second):
		t.Fatal("the rebuild never pulled")
	}
	if n := logins(ctx); n != 1 {
		t.Fatalf("Rebuild's copy after a refusal: %d logins, want 1", n)
	}
	f.waitReady("share")
}

// The timed looks of two copy libraries of the same computer try it, once
// it refused the sign-in, once in all within the hour; its card says the
// sign-in was refused and what to press.
func TestTimedLooksOfCopiesTryARefusedComputerHourly(t *testing.T) {
	f := copyFixture(t, "share", "notes")
	logins := refusedComputer(t)
	got := make(chan context.Context, 4)
	copyLook = func(b *builds, ctx context.Context, id string, accept bool, look string) { got <- ctx }
	t.Cleanup(func() { copyLook = (*builds).update })
	f.s.builds.lookDue(time.Now().Add(2 * time.Hour))
	var n int64
	for range 2 {
		select {
		case ctx := <-got:
			n += logins(ctx)
		case <-time.After(10 * time.Second):
			t.Fatal("a due look did not start")
		}
	}
	if n != 1 {
		t.Fatalf("two timed looks of the same refused computer: %d logins, want 1", n)
	}
	err := errors.New("Far cannot be reached: ada@far.example.com: Permission denied (publickey).")
	said := copyError(&libraries.CopyOf{Location: "saved:far", Label: "Far"}, err)
	if want := "Far refused the sign-in (ada@far.example.com: Permission denied (publickey)). The timed look tries it again at most once an hour; press Update now once the sign-in is put right."; said != want {
		t.Errorf("the card says %q", said)
	}
}
