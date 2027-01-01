//go:build !windows

package pwcode

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// After Remove piko, or pw removed by hand, the endpoint daemon is not
// started and says so in one plain sentence (PikoGone), never what the
// start command's spawn said. Nothing is remembered of it: pw put back,
// at its place, starts it at the next ask, with no restart and no minute
// waited.
func TestTheEndpointDaemonWithPWGoneSaysSoAndStartsOnceItIsBack(t *testing.T) {
	b := newEndpointBed(t, nil)
	pw := b.env["PW_CLI"]
	kept := pw + ".kept"
	if err := os.Rename(pw, kept); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, err := b.s.EnsureEndpoint(context.Background())
		if !IsGone(err) || err.Error() != PikoGone || strings.Contains(err.Error(), "spawn") {
			t.Fatalf("pw gone, ask %d: %v", i+1, err)
		}
	}
	if b.s.EndpointNotStarted() != "" {
		t.Errorf("kept as the endpoint's failed start: %q", b.s.EndpointNotStarted())
	}
	if err := os.Rename(kept, pw); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.EnsureEndpoint(context.Background()); err != nil {
		t.Fatalf("pw back: %v", err)
	}
	if !strings.Contains(b.started(), "args code daemon start") {
		t.Errorf("started with %q", b.started())
	}
}

// The account's daemon the same (and the Studio's own beside it): pw gone
// is PikoGone, not "could not start the piko daemon: spawn ... ENOENT", and
// pw put back is used at the next ask. PW_CLI names the test's pw, so no
// other is looked for.
func TestTheAccountsDaemonWithPWGoneSaysSoAndStartsOnceItIsBack(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "d.sock")
	calls := filepath.Join(dir, "calls")
	cli := filepath.Join(dir, "pw")
	p := newPlatform(t, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli, "PW_CONTEXT": "ctx-a"})
	s := New(p)
	_, err := s.EnsureDaemon(context.Background())
	if !IsGone(err) || err.Error() != PikoGone {
		t.Fatalf("pw gone: %v", err)
	}
	os.WriteFile(cli, []byte("#!/bin/sh\necho \"$@\" >> "+calls+"\n"), 0o755)
	go func() {
		for i := 0; i < 200; i++ {
			if _, err := os.Stat(calls); err == nil {
				pwcodetest.Listen(t, sock, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { status(w, 2) }))
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if _, err := s.EnsureDaemon(context.Background()); err != nil {
		t.Fatalf("pw back: %v", err)
	}
}

// pw gone while the Studio's own daemon still runs and the account's does
// not: the sessions are the own one's, as with pw there, not PikoGone for
// the whole list (the account's is passed over as one not reached).
func TestTheOwnDaemonsSessionsAreListedWithPWGoneAndTheAccountsDown(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "")
	b.begin(t)
	if _, err := b.s.EnsureOwn(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateSession(ctx, b.s.Own(), jsonv.NewObject("workspace", "/w")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(b.state, "pw", "code-"+HostKey()+".sock")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(b.s.p.Getenv("PW_CLI")); err != nil {
		t.Fatal(err)
	}
	list, err := ListSessions(ctx, b.s.Local())
	if err != nil || len(jsonv.Arr(list)) != 1 {
		t.Fatalf("listed %v, %v", list, err)
	}
}
