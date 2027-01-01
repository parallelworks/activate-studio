package libapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

// The timed looks of two copy libraries of the same computer that just
// refused the sign-in make no login: the hour counts from the last try of
// any kind (the hourly try itself is in remote's tests). Its card says the
// sign-in was refused and what to press.
func TestTimedLooksOfCopiesWaitAnHourAfterARefusal(t *testing.T) {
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
	if n != 0 {
		t.Fatalf("two timed looks of a computer that just refused: %d logins, want 0", n)
	}
	err := errors.New("Far cannot be reached: ada@far.example.com: Permission denied (publickey).")
	said := copyError(&libraries.CopyOf{Location: "saved:far", Label: "Far", Every: 60}, err)
	if want := "Far refused the sign-in (ada@far.example.com: Permission denied (publickey)). The timed look tries it again at most once an hour; press Update now once the sign-in is put right."; said != want {
		t.Errorf("the card says %q", said)
	}
}

// A Rebuild that failed at the copy (the computer refused the sign-in)
// leaves the index before it, and the card says the last pass failed. An
// Update now that then reaches the location, though it brings nothing,
// ends that: the card says Ready again, without a Rebuild.
func TestUpdateNowThatGoesThroughEndsAFailedCopyOfARebuild(t *testing.T) {
	f := copyFixture(t, "share")
	copyPull = func(b *builds, ctx context.Context, id string, wait, accept bool, look string, progress progressFn) (transfers.PullResult, bool, error) {
		return transfers.PullResult{}, true, errors.New("share cannot be reached: ada@far.example.com: Permission denied (publickey).")
	}
	t.Cleanup(func() { copyPull = (*builds).pull })
	if code := f.press("POST", "/api/libraries/share/rebuild"); code != 200 {
		t.Fatalf("rebuild: %d", code)
	}
	l := f.waitReady("share")
	b, _ := l["build"].(map[string]any)
	if e, _ := b["error"].(string); b["state"] != "ready" || !strings.HasPrefix(e, copyStepFailed) {
		t.Fatalf("the rebuild refused at the copy: %v", b)
	}
	copyPull = (*builds).pull
	checked := f.s.Reg.CopyState("share").CheckedAt
	if code := f.press("POST", "/api/libraries/share/update"); code != 200 {
		t.Fatalf("update now: %d", code)
	}
	end := time.Now().Add(20 * time.Second)
	for {
		st := f.s.Reg.CopyState("share")
		if st.CheckedAt != nil && (checked == nil || *st.CheckedAt != *checked) && !lookingNow(f, "share") {
			if st.Error != nil {
				t.Fatalf("Update now failed: %s", *st.Error)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("Update now did not look")
		}
		time.Sleep(50 * time.Millisecond)
	}
	b, _ = f.library("share")["build"].(map[string]any)
	if b["state"] != "ready" || b["error"] != nil {
		t.Fatalf("after Update now went through, the build says %v %v", b["state"], b["error"])
	}
}

func lookingNow(f *buildFixture, id string) bool {
	on, _ := f.s.builds.copies.runningOf(id)
	return on
}

// A copy library named as its location is says which is which on its card,
// and in what a Rebuild that failed at the copy says.
func TestACopyNamedAsItsLocationSaysWhichIsWhich(t *testing.T) {
	f := copyFixture(t)
	put(t, filepath.Join(f.dir, "Downloads", "seals", "a.md"), "x\n")
	if code, b := f.call("POST", "/api/libraries/copy", map[string]any{"location": "computer:Downloads", "path": "seals", "label": "Downloads", "id": "seals", "every": 60}); code != 200 {
		t.Fatalf("add: %d %v", code, b)
	}
	l := f.waitReady("seals")
	c, _ := l["copyOf"].(map[string]any)
	if c["label"] != "Downloads" || c["which"] != "folder on this computer" {
		t.Fatalf("the card's location: %v", c)
	}
	fails := "no"
	copyPull = func(b *builds, ctx context.Context, id string, wait, accept bool, look string, progress progressFn) (transfers.PullResult, bool, error) {
		return transfers.PullResult{}, true, errors.New(fails)
	}
	t.Cleanup(func() { copyPull = (*builds).pull })
	for _, x := range [][2]string{
		{"no", "copying from Downloads (folder on this computer), seals: no"},
		// Once, where the error says it too.
		{"Downloads (folder on this computer) cannot be reached", "copying from Downloads, seals: Downloads (folder on this computer) cannot be reached"},
	} {
		fails = x[0]
		if code := f.press("POST", "/api/libraries/seals/rebuild"); code != 200 {
			t.Fatalf("rebuild: %d", code)
		}
		l = f.waitReady("seals")
		b, _ := l["build"].(map[string]any)
		if e, _ := b["error"].(string); !strings.HasPrefix(e, x[1]) {
			t.Fatalf("the rebuild's error: %q, not %q", e, x[1])
		}
	}
}
