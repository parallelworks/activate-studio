package pwcode

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
// stand-in pw (asked), stopped by /v1/shutdown, with one session whose turn
// runs while running is set.
type ownStandIn struct {
	mu      sync.Mutex
	running bool
	srv     *http.Server
	sock    string
	stops   int
	// sent: for each message it took, how many stops it had seen then.
	sent []int
}

func (o *ownStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case r.URL.Path == "/v1/status":
		send(w, 200, map[string]any{"protocolVersion": 2, "version": "v", "pid": ownStandInPID, "platformHost": studioHost})
	case r.URL.Path == "/v1/shutdown":
		o.stops++
		w.WriteHeader(204)
		go o.down()
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/messages"):
		o.sent = append(o.sent, o.stops)
		send(w, 200, map[string]any{"ok": true})
	case r.Method == "POST" && r.URL.Path == "/v1/sessions":
		send(w, 200, map[string]any{"id": "made-own"})
	case r.URL.Path == "/v1/sessions":
		st := "idle"
		if o.running {
			st = "running"
		}
		send(w, 200, []any{map[string]any{"id": "made-own", "status": st}})
	default:
		send(w, 200, map[string]any{"id": "made-own", "on": 4343})
	}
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
	if b, _ := os.ReadFile(ownMarkFile(k.s.ownState())); string(b) != keyMark(keyFor(studioHost)) {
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
	k.own.mu.Lock()
	k.own.running = true
	k.own.mu.Unlock()
	*k.key = ""
	if k.s.SettleOwnKey(ctx) || k.own.stops != 0 {
		t.Fatal("stopped while a turn ran")
	}
	k.own.mu.Lock()
	k.own.running = false
	k.own.mu.Unlock()
	if k.s.SettleOwnKey(ctx) {
		t.Fatal("asked again at once after it was busy")
	}
	k.s.ownBusyAt = time.Time{}
	if !k.s.SettleOwnKey(ctx) || k.own.stops != 1 {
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
	// piko on, and the session is the own daemon's.
	*k.key = ""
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
	if _, err := k.s.EnsureOwn(ctx); err != nil {
		t.Fatal(err)
	}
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
	got := k.starts()
	if len(got) != 2 || strings.Contains(got[0], "key=set") || !strings.Contains(got[1], "key=set") {
		t.Fatalf("starts %v", got)
	}
}
