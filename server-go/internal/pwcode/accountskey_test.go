package pwcode

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// keyFor is a made-up ACTIVATE key that names host.
func keyFor(host string) string {
	return "pwt_" + base64.RawURLEncoding.EncodeToString([]byte(host)) + ".made-up-secret-1234"
}

// ownStandIn is the Studio's own daemon as a test runs it: started by the
// stand-in pw (asked), stopped by /v1/shutdown, with one session listed
// with state ("idle" for ""), and busy as its status says.
type ownStandIn struct {
	mu    sync.Mutex
	state string
	busy  bool
	// pid is what its status gives (ownStandInPID for 0).
	pid int
	// noHost: its status names no platform, as pw v8.6.0's does not.
	noHost bool
	// noBusy: its status has no busy at all.
	noBusy bool
	srv    *http.Server
	sock   string
	stops  int
	// sent: for each message it took, how many stops it had seen then.
	sent []int
}

func (o *ownStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case r.URL.Path == "/v1/status":
		pid := o.pid
		if pid == 0 {
			pid = ownStandInPID
		}
		st := map[string]any{"protocolVersion": 2, "version": "v", "pid": pid, "platformHost": studioHost, "busy": o.busy}
		if o.noHost {
			delete(st, "platformHost")
		}
		if o.noBusy {
			delete(st, "busy")
		}
		send(w, 200, st)
	case r.URL.Path == "/v1/shutdown":
		// Gone as it answers, as a daemon whose pid is seen to end: its
		// pid runs nowhere, so nothing waits for it. Its socket goes now
		// and its server after, never the one a start brings up next.
		o.stops++
		srv, sock := o.srv, o.sock
		o.srv, o.sock = nil, ""
		os.Remove(sock)
		w.WriteHeader(204)
		if srv != nil {
			go srv.Close()
		}
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/messages"):
		o.sent = append(o.sent, o.stops)
		send(w, 200, map[string]any{"ok": true})
	case r.Method == "POST" && r.URL.Path == "/v1/sessions":
		send(w, 200, map[string]any{"id": "made-own"})
	case r.URL.Path == "/v1/sessions":
		st := o.state
		if st == "" {
			st = "idle"
		}
		send(w, 200, []any{map[string]any{"id": "made-own", "status": st}})
	default:
		send(w, 200, map[string]any{"id": "made-own", "on": 4343})
	}
}

func (o *ownStandIn) set(state string, busy bool) {
	o.mu.Lock()
	o.state, o.busy = state, busy
	o.mu.Unlock()
}

func (o *ownStandIn) stopped() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.stops
}

func (o *ownStandIn) up(t *testing.T, sock string) {
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Error(err)
		return
	}
	o.mu.Lock()
	o.sock, o.srv = sock, &http.Server{Handler: o}
	srv := o.srv
	o.mu.Unlock()
	go srv.Serve(l)
}

func (o *ownStandIn) down() {
	o.mu.Lock()
	srv, sock := o.srv, o.sock
	o.srv = nil
	o.mu.Unlock()
	if srv != nil {
		srv.Close()
		os.Remove(sock)
	}
}

// ownStandInPID is the pid the own stand-in gives: none that runs, so its
// stop is seen at once.
const ownStandInPID = 4194303

// keyedStudio is a Studio on studioHost without sign-in whose pw has a
// sign-in only for otherHost, whose account's daemon runs there, and whose
// saved ACTIVATE key is *key (none for "").
type keyedStudio struct {
	s     *Service
	own   *ownStandIn
	calls string
	key   *string
	creds string
}

// signInHere signs pw in to the Studio's platform as well, so the own
// daemon is started without a key: with pw signed in only to another
// platform, none is.
func (k *keyedStudio) signInHere() {
	os.WriteFile(k.creds, []byte(`{"currentIdentity":"theirs","identities":{"theirs":{"server":"`+otherHost+`","token":"pwt_x.y"},"mine":{"server":"`+studioHost+`","token":"pwt_x.y"}}}`), 0o600)
}

func (k *keyedStudio) starts() []string {
	v, _ := os.ReadFile(k.calls)
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(v)), " ", "_"))
}

func newKeyedStudio(t *testing.T, key string) *keyedStudio {
	t.Helper()
	dir := t.TempDir()
	state, err := os.MkdirTemp("", "pwk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	k := &keyedStudio{own: &ownStandIn{}, calls: filepath.Join(dir, "calls"), key: &key, creds: filepath.Join(dir, "credentials")}
	t.Cleanup(k.own.down)
	pw := filepath.Join(dir, "pw")
	// What pw was started with: its words, and whether a key and which
	// platform reached it, never the key.
	os.WriteFile(pw, []byte("#!/bin/sh\n"+`echo "$* key=${PW_API_KEY:+set} host=$PW_PLATFORM_HOST" >> `+k.calls+"\n"+`mkdir -p "$XDG_STATE_HOME/pw/code-sessions" && touch "$XDG_STATE_HOME/pw/asked"`+"\n"), 0o755)
	os.WriteFile(k.creds, []byte(`{"currentIdentity":"theirs","identities":{"theirs":{"server":"other.example","token":"pwt_x.y"}}}`), 0o600)
	t.Setenv("XDG_STATE_HOME", state)
	p := newPlatform(t, map[string]string{"XDG_STATE_HOME": state, "PW_CREDENTIALS_DIR": dir,
		"PW_GATEWAY_URL": "https://" + studioHost + "/api/openai/v1", "PW_CLI": pw})
	p.OwnKeys = func(_ *http.Request, owner string) (*platform.Cred, *platform.Cred) {
		if owner != platform.SingleOwner || *k.key == "" {
			return nil, nil
		}
		return &platform.Cred{Key: *k.key}, nil
	}
	k.s = New(p)
	k.s.checkPlatform = true
	k.s.processOf = func(daemonAt, int) (string, error) { return "uid 1\nme 1\nargs pw code daemon run\n", nil }
	other := &standDaemon{host: otherHost, pid: 4242, sessions: []string{"theirs"}}
	os.MkdirAll(filepath.Join(state, "pw", "code-sessions"), 0o700)
	(&twoDaemons{state: state, account: other}).begin(t)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		pwDir := filepath.Join(k.s.ownState(), "pw")
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := os.Stat(filepath.Join(pwDir, "asked")); err == nil {
				os.Remove(filepath.Join(pwDir, "asked"))
				k.own.up(t, filepath.Join(pwDir, "code-"+HostKey()+".sock"))
			}
		}
	}()
	return k
}

// A key saved under Settings, Accounts for the Studio's platform starts the
// Studio's own daemon with it in its environment, and the platform pinned:
// never on its command line. New sessions go there.
func TestAnAccountsKeyStartsTheOwnDaemonWithIt(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, keyFor(studioHost))
	if !k.s.AccountsKeyOn() || AccountsKeyElsewhere(k.s.p) != "" {
		t.Fatal("the key is not what turns piko on")
	}
	st, err := k.s.EnsureDaemon(ctx)
	if err != nil || jsonv.Path(st, "pid") != float64(ownStandInPID) {
		t.Fatal(st, err)
	}
	got := strings.Join(k.starts(), "\n")
	if !strings.Contains(got, "key=set_host="+studioHost) || strings.Contains(got, "made-up-secret") {
		t.Fatalf("started with %q", got)
	}
	v, err := CreateSession(ctx, k.s.Local(), jsonv.NewObject("workspace", "/w"))
	if err != nil || jsonv.Str(jsonv.Path(v, "id")) != "made-own" {
		t.Fatal(v, err)
	}
	if b, _ := os.ReadFile(ownMarkFile(k.s.ownState())); string(b) != keyMark(keyFor(studioHost))+" "+strconv.Itoa(ownStandInPID) {
		t.Errorf("mark %q", b)
	}
}

// A key for another platform turns nothing on, and says which.
func TestAnAccountsKeyForAnotherPlatformIsNotUsed(t *testing.T) {
	k := newKeyedStudio(t, keyFor(otherHost))
	if k.s.AccountsKeyOn() || AccountsKeyElsewhere(k.s.p) != otherHost {
		t.Fatalf("on %v, elsewhere %q", k.s.AccountsKeyOn(), AccountsKeyElsewhere(k.s.p))
	}
	env, mark := k.s.ownStartEnv(k.s.ownState())
	if env["PW_API_KEY"] != "" || mark != "" {
		t.Fatal(env, mark)
	}
}

// With a key in the Studio's environment, or pw signed in to the Studio's
// platform, the saved key is not used.
func TestAnAccountsKeyGivesWayToTheStudiosOwn(t *testing.T) {
	k := newKeyedStudio(t, keyFor(studioHost))
	os.WriteFile(k.creds, []byte(`{"currentIdentity":"mine","identities":{"mine":{"server":"`+studioHost+`","apikey":"`+keyFor(studioHost)+`"}}}`), 0o600)
	if k.s.p.GatewayKey() == "" {
		t.Fatal("the stand-in sign-in is not read as one")
	}
	if k.s.AccountsKeyOn() {
		t.Fatal("used beside pw's sign-in for the Studio's platform")
	}
}

// Removed, or replaced, while the own daemon runs: it is stopped only once
// none of its turns runs, and the next start has the key as it is then.
func TestTheOwnDaemonStartsAgainWithTheKeyOnlyWhenIdle(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, keyFor(studioHost))
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	k.own.set("running", false)
	*k.key = ""
	if k.s.SettleOwnKey(ctx) || k.own.stopped() != 0 {
		t.Fatal("stopped while a turn ran")
	}
	k.own.set("idle", false)
	if k.s.SettleOwnKey(ctx) {
		t.Fatal("asked again at once after it was busy")
	}
	k.s.ownBusyAt = time.Time{}
	if !k.s.SettleOwnKey(ctx) || k.own.stopped() != 1 {
		t.Fatal("not stopped once idle")
	}
	// The key back: the own daemon starts again with it.
	*k.key = keyFor(studioHost)
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(k.starts()); n != 2 {
		t.Fatalf("%d starts: %v", n, k.starts())
	}
	if k.s.SettleOwnKey(ctx) {
		t.Error("stopped though started with the key it has")
	}
}

// pw signed in to the Studio's platform later: new sessions go to the
// account's daemon as before; a session of the own daemon stays there.
func TestASessionOnTheOwnDaemonStaysThereAfterASignIn(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, keyFor(studioHost))
	if _, err := CreateSession(ctx, k.s.Local(), jsonv.NewObject("workspace", "/w")); err != nil {
		t.Fatal(err)
	}
	// What decides it after a sign-in: the key is no longer what turns
	// piko on, and the session is the own daemon's. pw is now signed in to
	// the Studio's platform, so a start without the key is not refused.
	*k.key = ""
	os.WriteFile(k.creds, []byte(`{"currentIdentity":"mine","identities":{"mine":{"server":"`+studioHost+`","token":"pwt_x.y"}}}`), 0o600)
	if k.s.AccountsKeyOn() {
		t.Fatal("still on")
	}
	if !k.s.ownHas("made-own") {
		t.Fatal("the own daemon's session is not known as its")
	}
	conn, at, err := k.s.dialFor(forSession(ctx, "made-own"), "made-own")
	if err != nil || at != studios {
		t.Fatal(at, err)
	}
	conn.Close()
}

// A key saved while the own daemon runs without it, and a message sent at
// once: the message waits for the start with the key, as at any start, and
// is sent once, there.
func TestAMessageSentAsTheKeyIsSavedWaitsForItsStart(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, "")
	// Running without the key, as an earlier Studio left it: with pw
	// signed in only to another platform, none is started without one.
	os.MkdirAll(filepath.Join(k.s.ownState(), "pw"), 0o700)
	k.own.up(t, filepath.Join(k.s.ownState(), "pw", "code-"+HostKey()+".sock"))
	*k.key = keyFor(studioHost)
	settled := make(chan bool)
	go func() { settled <- k.s.SettleOwnKey(ctx) }()
	v, err := CreateSession(ctx, k.s.Local(), jsonv.NewObject("workspace", "/w"))
	if err != nil {
		t.Fatal(v, err)
	}
	if _, err := k.s.Local().Call(ctx, "POST", "/v1/sessions/made-own/messages", jsonv.NewObject("text", "hi"), 0); err != nil {
		t.Fatal(err)
	}
	<-settled
	k.own.mu.Lock()
	sent, stops := k.own.sent, k.own.stops
	k.own.mu.Unlock()
	if stops != 1 || len(sent) != 1 || sent[0] != 1 {
		t.Fatalf("stops %d, sent %v", stops, sent)
	}
	if got := k.starts(); len(got) != 1 || !strings.Contains(got[0], "key=set") {
		t.Fatalf("starts %v", got)
	}
}

// What a stop would cut off keeps the own daemon as it is when the key
// changes: a turn waiting for an approval, work piko's status counts as
// busy (a command or a monitor in the background) while its sessions read
// idle, a status word not known here. Once it is idle it starts again with
// the key.
func TestTheOwnDaemonWaitsOutWhatAStopWouldCutOff(t *testing.T) {
	for name, c := range map[string]struct {
		state string
		busy  bool
	}{
		"an approval waiting":       {"awaiting_approval", true},
		"background work":           {"idle", true},
		"a word not known here":     {"thinking_hard", false},
		"an approval, status quiet": {"awaiting_approval", false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			k := newKeyedStudio(t, keyFor(studioHost))
			if _, err := k.s.EnsureDaemon(ctx); err != nil {
				t.Fatal(err)
			}
			k.own.set(c.state, c.busy)
			*k.key = ""
			if k.s.SettleOwnKey(ctx) || k.own.stopped() != 0 {
				t.Fatal("stopped under it")
			}
			// The approval answered, the work done: the next request
			// after the pause stops it. With no key, and pw signed in only
			// to another platform, none starts again, and that says why.
			k.own.set("idle", false)
			k.s.ownBusyAt = time.Time{}
			if !k.s.SettleOwnKey(ctx) || k.own.stopped() != 1 {
				t.Fatal("not stopped once idle")
			}
			if _, err := k.s.EnsureOwn(ctx); err == nil || !strings.Contains(err.Error(), "signed in to other.example") {
				t.Fatal(err)
			}
			if got := k.starts(); len(got) != 1 {
				t.Fatalf("starts %v", got)
			}
		})
	}
}

// A daemon the Studio did not start (pw in a terminal started it, with the
// command the Studio showed, so without the key) is started again with the
// key once idle, while the key is what turns piko on, once for that key;
// one asked only for a session's request is not asked its pid.
func TestAnOwnDaemonStartedElsewhereStartsAgainWithTheKey(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, keyFor(studioHost))
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	k.own.mu.Lock()
	k.own.pid = ownStandInPID - 1
	k.own.mu.Unlock()
	if k.s.SettleOwnKey(ctx) || k.own.stopped() != 0 {
		t.Fatal("a request alone asked its pid")
	}
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	if k.own.stopped() != 1 {
		t.Fatal("not started again")
	}
	if got := k.starts(); len(got) != 2 || !strings.Contains(got[1], "key=set") {
		t.Fatalf("starts %v", got)
	}
	// pw in the terminal starts one again: it is left as it is, not
	// stopped under that terminal again for the same key.
	k.own.mu.Lock()
	k.own.pid = ownStandInPID - 2
	k.own.mu.Unlock()
	k.s.EnsureDaemon(ctx)
	if k.own.stopped() != 1 {
		t.Fatal("stopped again")
	}
}

// With no key saved, the mark is an empty field before the pid (" 2794",
// as builds before this one also write it), and it reads back as no key:
// the own daemon is not stale, for the pid it had or another.
func TestNoKeyMarkReadsBackAsNoKey(t *testing.T) {
	k := newKeyedStudio(t, "")
	state := k.s.ownState()
	os.MkdirAll(state, 0o700)
	noteOwnMark(state, "", 2794)
	if b, _ := os.ReadFile(ownMarkFile(state)); string(b) != " 2794" {
		t.Fatalf("mark %q", b)
	}
	for _, pid := range []int{0, 2794, 2795} {
		if stale, other := k.s.ownMarkStaleWhy(pid); stale || other {
			t.Errorf("pid %d: stale %v, other %v", pid, stale, other)
		}
	}
}

// With no key, requests in a row stop nothing: the own daemon was started
// with the key there is, none (pw signed in to the Studio's platform too).
func TestNoKeyStopsNothingRequestAfterRequest(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, "")
	k.signInHere()
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		k.s.ownBusyAt = time.Time{}
		if k.s.SettleOwnKey(ctx) || k.s.settleOwnKey(ctx, true) {
			t.Fatalf("request %d stopped it", i+1)
		}
	}
	if n := k.own.stopped(); n != 0 {
		t.Fatalf("%d stops", n)
	}
}

// No key to a key, and back to none: each change moves the own daemon
// once, and nothing more after it.
func TestEachChangeOfKeyMovesTheOwnDaemonOnce(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, "")
	// Running without the key, as a start without one leaves it: with pw
	// signed in only to another platform, none is started without one.
	state := k.s.ownState()
	os.MkdirAll(filepath.Join(state, "pw"), 0o700)
	k.own.up(t, filepath.Join(state, "pw", "code-"+HostKey()+".sock"))
	noteOwnMark(state, "", ownStandInPID)
	settle := func(want int) {
		t.Helper()
		for i := 0; i < 5; i++ {
			k.s.ownBusyAt = time.Time{}
			k.s.SettleOwnKey(ctx)
		}
		if n := k.own.stopped(); n != want {
			t.Fatalf("%d stops, want %d", n, want)
		}
	}
	*k.key = keyFor(studioHost)
	settle(1)
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	settle(1)
	*k.key = ""
	settle(2)
	// Started again without a key, now that pw is signed in here too.
	k.signInHere()
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	settle(2)
}
