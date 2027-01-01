package pwcode

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// standDaemon is a daemon on one platform with sessions of its own.
type standDaemon struct {
	mu       sync.Mutex
	host     string
	pid      int
	live     int
	sessions []string
	asked    []string
}

func (d *standDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.URL.Path == "/v1/status" {
		send(w, 200, map[string]any{"protocolVersion": 2, "version": "v", "pid": d.pid, "sessions": d.live, "platformHost": d.host})
		return
	}
	d.asked = append(d.asked, r.Method+" "+r.URL.Path)
	switch id := strings.TrimPrefix(r.URL.Path, "/v1/sessions/"); {
	case r.Method == "POST" && r.URL.Path == "/v1/sessions":
		if !slices.Contains(d.sessions, "made-"+d.host) {
			d.sessions = append(d.sessions, "made-"+d.host)
		}
		send(w, 200, map[string]any{"id": "made-" + d.host})
	case r.URL.Path == "/v1/sessions":
		rows := []any{}
		for _, s := range d.sessions {
			rows = append(rows, map[string]any{"id": s})
		}
		send(w, 200, rows)
	default:
		for _, s := range d.sessions {
			if s == id {
				send(w, 200, map[string]any{"id": s, "on": d.pid})
				return
			}
		}
		send(w, 404, map[string]any{"detail": "session not found"})
	}
}

func (d *standDaemon) set(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fn()
}

func (d *standDaemon) took() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.asked
	d.asked = nil
	return out
}

// twoDaemons is a Studio on studioHost whose computer's daemon is account,
// and whose pw, when run, starts own in the state folder it is given.
type twoDaemons struct {
	s            *Service
	account, own *standDaemon
	state, calls string
}

func (b *twoDaemons) starts() string {
	v, _ := os.ReadFile(b.calls)
	return strings.TrimSpace(string(v))
}

// begin has the account's daemon answer from now on.
func (b *twoDaemons) begin(t *testing.T) {
	os.MkdirAll(filepath.Join(b.state, "pw", "code-sessions"), 0o700)
	pwcodetest.Listen(t, filepath.Join(b.state, "pw", "code-"+HostKey()+".sock"), b.account)
}

func newTwoDaemons(t *testing.T, cli string) *twoDaemons {
	t.Helper()
	dir := t.TempDir()
	state, err := os.MkdirTemp("", "pwo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	b := &twoDaemons{state: state, calls: filepath.Join(dir, "calls"),
		account: &standDaemon{host: otherHost, pid: 4242, sessions: []string{"theirs"}}, own: &standDaemon{host: studioHost, pid: 4343}}
	pw := filepath.Join(dir, "pw")
	if cli == "" {
		cli = `echo "$@ state=$XDG_STATE_HOME cache=$XDG_CACHE_HOME" >> ` + b.calls + "\n" + `mkdir -p "$XDG_STATE_HOME/pw/code-sessions" && touch "$XDG_STATE_HOME/pw/asked"`
	}
	os.WriteFile(pw, []byte("#!/bin/sh\n"+cli+"\n"), 0o755)
	creds := filepath.Join(dir, "credentials")
	os.WriteFile(creds, []byte(`{"currentIdentity":"theirs","identities":{"mine":{"server":"https://studio.example"},"theirs":{"server":"https://other.example"}}}`), 0o600)
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("XDG_CACHE_HOME", "/the/account/cache")
	b.s = New(newPlatform(t, map[string]string{"XDG_STATE_HOME": state, "PW_CREDENTIALS_DIR": dir,
		"PW_GATEWAY_URL": "https://" + studioHost + "/api/openai/v1", "PW_CLI": pw}))
	b.s.checkPlatform = true
	b.s.processOf = func(daemonAt, int) (string, error) { return "uid 1\nme 1\nargs pw code daemon run\n", nil }
	leftWait = 100 * time.Millisecond
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		pwDir := filepath.Join(b.s.ownState(), "pw")
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := os.Stat(filepath.Join(pwDir, "asked")); err == nil {
				pwcodetest.Listen(t, filepath.Join(pwDir, "code-"+HostKey()+".sock"), b.own)
				return
			}
		}
	}()
	return b
}

// Account and Own each answer for the daemon they name, and EnsureOwn
// starts the Studio's own and gives its status.
func TestEachDaemonByName(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "")
	b.begin(t)
	s := b.s
	st, err := s.EnsureOwn(ctx)
	if err != nil || jsonv.Path(st, "pid") != 4343.0 {
		t.Fatal(st, err)
	}
	for name, want := range map[string]float64{"Account": 4242, "Own": 4343} {
		c := s.Account()
		if name == "Own" {
			c = s.Own()
		}
		v, err := c.Call(ctx, "GET", "/v1/status", nil, 0)
		if err != nil || jsonv.Path(v, "pid") != want {
			t.Errorf("%s: %v %v", name, v, err)
		}
	}
}

// With the account's daemon on another platform the Studio runs its own,
// unasked, and leaves that one as it is; both serve at once.
func TestRunsItsOwnDaemon(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "")
	b.begin(t)
	s, c := b.s, b.s.Local()
	st, err := s.EnsureDaemon(ctx)
	if err != nil || jsonv.Path(st, "pid") != 4343.0 {
		t.Fatal(st, err)
	}
	if _, err := s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	// Told where its state is and which platform it is on, once; the cache,
	// which holds the lock of the sign-ins, is the account's.
	want := "code daemon start --context mine --platform-host " + studioHost + " state=" + s.ownState() + " cache=/the/account/cache"
	if got := b.starts(); got != want {
		t.Fatalf("started with\n%q\n%q", got, want)
	}
	// All the person's work goes to it, and nothing to the account's.
	v, err := CreateSession(ctx, c, jsonv.NewObject("workspace", "/w", "prompt", "secret"))
	id := jsonv.Str(jsonv.Path(v, "id"))
	if err != nil || id != "made-"+studioHost {
		t.Fatal(v, err)
	}
	for what, err := range everything(ctx, c) {
		if OnAnotherPlatform(err) != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got := b.account.took(); len(got) != 0 {
		t.Fatalf("the account's daemon was sent %v", got)
	}
	if st := s.Status(ctx, nil); jsonv.Path(st, "pid") != 4343.0 {
		t.Fatal(st)
	}
	// A session left in the account's: the own one says it has none.
	os.WriteFile(filepath.Join(storeOf(b.state), "theirs.jsonl"), nil, 0o600)
	if _, err := GetSession(ctx, c, "theirs"); !NotStored(err) || !s.LeftBehind("theirs") || s.LeftBehind(id) {
		t.Fatal(err)
	}
	if got, want := s.ResumeCommand(id), "XDG_STATE_HOME="+s.ownState()+" pw code --context mine --resume "+id; got != want {
		t.Fatal(got)
	}
	// Once the account's is on the Studio's platform, new sessions go to
	// it, and each other request to the one its session is in.
	b.account.set(func() { b.account.host = "https://" + strings.ToUpper(studioHost) })
	b.own.took()
	if v, err := GetSession(ctx, c, "theirs"); err != nil || jsonv.Path(v, "on") != 4242.0 {
		t.Fatal(v, err)
	}
	if v, err := GetSession(ctx, c, id); err != nil || jsonv.Path(v, "on") != 4343.0 {
		t.Fatal(v, err)
	}
	// A Studio started again finds its session by its file.
	s.ownMu.Lock()
	s.ownMade = nil
	s.ownMu.Unlock()
	os.WriteFile(filepath.Join(storeOf(s.ownState()), id+".jsonl"), nil, 0o600)
	if v, err := GetSession(ctx, c, id); err != nil || jsonv.Path(v, "on") != 4343.0 {
		t.Fatal(v, err)
	}
	conn, at, err := s.dialFor(forSession(ctx, id), id)
	if err != nil || at != studios {
		t.Fatal(at, err)
	}
	conn.Close()
	list, err := ListSessions(ctx, c)
	if out, _ := json.Marshal(list); err != nil || string(out) != `[{"id":"theirs"},{"id":"`+id+`"}]` {
		t.Fatal(string(out), err)
	}
	b.account.took()
	if _, err := CreateSession(ctx, c, jsonv.NewObject("workspace", "/w")); err != nil || len(b.account.took()) != 1 {
		t.Fatal(err)
	}
	if got := s.ResumeCommand("theirs"); got != "pw code --context mine --resume theirs" {
		t.Fatal(got)
	}
}

// A daemon in the Studio's own state folder is checked like any other.
func TestItsOwnDaemonIsChecked(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "")
	b.begin(t)
	b.own.host = otherHost
	_, err := b.s.EnsureDaemon(ctx)
	wantRefused(t, map[string]error{"ensure": err}, otherHost)
	wantRefused(t, everything(ctx, b.s.Local()), otherHost)
	if a, o := b.account.took(), b.own.took(); len(a)+len(o) != 0 {
		t.Fatal(a, o)
	}
}

// Where the Studio's own cannot start, the account's is refused as before,
// and stopped only by a restart that agrees to end its sessions.
func TestItsOwnDaemonDoesNotStart(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "echo tried >> $0.tried; exit 1")
	b.begin(t)
	b.account.live = 2
	for range 2 {
		_, err := b.s.EnsureDaemon(ctx)
		wantRefused(t, map[string]error{"ensure": err}, otherHost)
	}
	if v, _ := os.ReadFile(b.s.p.CLI() + ".tried"); string(v) != "tried\n" {
		t.Fatalf("not once: %q", v)
	}
	var live *SessionsError
	if _, err := b.s.Restart(ctx, b.s.Local(), 1); !errors.As(err, &live) || live.Sessions != 2 {
		t.Fatal(err)
	}
	if got := b.account.took(); len(got) != 0 {
		t.Fatal(got)
	}
}

// A Restart asked for once the Studio's own can run leaves the account's.
func TestRestartPrefersItsOwn(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "")
	b.begin(t)
	b.s.ownFailed, b.s.ownFailedAt = errors.New("not then"), time.Now()
	if _, err := b.s.EnsureDaemon(ctx); OnAnotherPlatform(err) == nil {
		t.Fatal(err)
	}
	if st, err := b.s.Restart(ctx, b.s.Local(), 9); err != nil || jsonv.Path(st, "pid") != 4343.0 {
		t.Fatal(st, err)
	}
	if got := b.account.took(); len(got) != 0 {
		t.Fatal(got)
	}
}

// With no daemon running, the one the Studio starts is not where a
// terminal on another platform would find it.
func TestStartsItsOwnWhereTerminalsMayNotBeOnItsPlatform(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "")
	if st, err := b.s.EnsureDaemon(ctx); err != nil || jsonv.Path(st, "pid") != 4343.0 {
		t.Fatal(st, err)
	}
	if !strings.Contains(b.starts(), " state="+b.s.ownState()+" ") {
		t.Fatal(b.starts())
	}
	// Signed in to the Studio's platform alone, it starts the account's.
	b = newTwoDaemons(t, "")
	os.WriteFile(b.s.p.CredentialsFile(), []byte(`{"currentIdentity":"mine","identities":{"mine":{"server":"https://studio.example"}}}`), 0o600)
	if !b.s.sharesStart() {
		t.Fatal("not shared")
	}
}

// A daemon whose process could not be read is refused, and no reason yet
// to run another or to call its sessions gone.
func TestUnreadDaemonStartsNoOther(t *testing.T) {
	ctx := context.Background()
	b := newTwoDaemons(t, "")
	b.begin(t)
	b.account.host = ""
	b.s.processOf = func(daemonAt, int) (string, error) { return "", errors.New("busy") }
	_, err := b.s.EnsureDaemon(ctx)
	if OnAnotherPlatform(err) == nil || b.starts() != "" {
		t.Fatal(err, b.starts())
	}
	if _, err := GetSession(ctx, b.s.Local(), "theirs"); OnAnotherPlatform(err) == nil {
		t.Fatal(err)
	}
}

func TestOwnState(t *testing.T) {
	gw := "https://" + studioHost + "/api/openai/v1"
	mk := func(env map[string]string) *Service {
		env["PW_GATEWAY_URL"] = gw
		s := New(newPlatform(t, env))
		s.checkPlatform = true
		return s
	}
	if got := mk(map[string]string{"PW_CODE_SOCKET": "/x.sock"}).ownState(); got != "" {
		t.Fatal("told which socket to use:", got)
	}
	s := mk(map[string]string{"XDG_STATE_HOME": "/st"})
	dir := s.ownState()
	if filepath.Dir(dir) != filepath.Join(s.p.IndexBase(), "pwcode") && filepath.Dir(dir) != filepath.Clean("/st/pw-studio") {
		t.Fatal(dir)
	}
	if n := len(filepath.Join(dir, "pw", "code-"+HostKey()+".peer-4194304.sock")); n > 103 {
		t.Fatal(n, dir)
	}
	// Room for no socket's path.
	t.Setenv("HOME", "/"+strings.Repeat("h", 100))
	if got := mk(map[string]string{"XDG_STATE_HOME": "/" + strings.Repeat("x", 100)}); len(got.p.IndexBase()) > maxOwnState() && got.ownState() != "" {
		t.Fatal(got.ownState())
	}
	for in, want := range map[string]string{"/a/b-c_1.d": "/a/b-c_1.d", "/a b": "'/a b'", "it's": `'it'\''s'`, "": "''"} {
		if got := shellWord(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

func TestSessionOfRoute(t *testing.T) {
	for in, want := range map[string]string{"/v1/sessions": "", "/v1/sessions/a": "a", "/v1/sessions/a/messages?x=1": "a", "/v1/models": "", "/v1/sessions/a%2Fb/x": "a/b"} {
		if got := sessionOf(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
	if stored("/etc", "../../passwd") {
		t.Error("an id out of the store")
	}
}
