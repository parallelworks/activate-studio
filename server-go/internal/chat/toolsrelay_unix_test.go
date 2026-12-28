//go:build !windows

package chat

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/testshells"
)

// testMachine is a machine at the other end of pw ssh, as a home directory
// here: the relay's script, the Studio's steps and the entry's shim run in
// it under sh, as they do there.
type testMachine struct {
	t         *testing.T
	home, bin string
	login     string
	mu        sync.Mutex
	// off has pw ssh fail; spawned is each relay's pw ssh, with the key it
	// was opened with.
	off     bool
	spawned []*exec.Cmd
	keys    []string
}

func (f *testMachine) env() []string {
	return []string{"PATH=" + f.bin + ":/usr/bin:/bin:/usr/sbin:/sbin", "HOME=" + f.home, "SHELL=" + f.login, "TMPDIR=" + f.home}
}

func (f *testMachine) pw(site, key, command string) *exec.Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := exec.Command(f.login, "-c", command)
	if f.off {
		cmd = exec.Command("/bin/sh", "-c", "echo 'ssh: connect to host "+site+": no route' >&2; exit 255")
	}
	cmd.Env, cmd.Dir = f.env(), f.home
	return cmd
}

func (f *testMachine) relay(site, key string, argv []string) (*exec.Cmd, error) {
	cmd := f.pw(site, key, remote.DirectCommand(argv))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spawned, f.keys = append(f.spawned, cmd), append(f.keys, key)
	return cmd, nil
}

func (f *testMachine) relays() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.spawned)
}

// drop ends the pw ssh of the last relay opened, as a lost connection does.
func (f *testMachine) drop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = f.spawned[len(f.spawned)-1].Process.Kill()
}

func (f *testMachine) setOff(off bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.off = off
}

// shim is the entry's command as pw code there runs it: say sends it a
// message and answers its next line.
type testShim struct {
	t   *testing.T
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	n   int
}

func (f *testMachine) shim(args ...string) *testShim {
	f.t.Helper()
	cmd := exec.Command("sh", append([]string{"-c", bridgeShim, bridgeShimName}, args...)...)
	cmd.Env, cmd.Dir = f.env(), f.home
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return &testShim{t: f.t, cmd: cmd, in: in, out: bufio.NewReader(out)}
}

func (s *testShim) send(msg string) { fmt.Fprintln(s.in, msg) }

func (s *testShim) read() map[string]any {
	s.t.Helper()
	got := make(chan string, 1)
	go func() { l, _ := s.out.ReadString('\n'); got <- l }()
	select {
	case l := <-got:
		var v map[string]any
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			s.t.Fatalf("the shim wrote %q", l)
		}
		return v
	case <-time.After(100 * time.Second):
		s.t.Fatal("the shim did not answer")
	}
	return nil
}

func (s *testShim) ask(method, params string) map[string]any {
	s.t.Helper()
	s.n++
	s.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, s.n, method, params))
	v := s.read()
	if v["id"] != float64(s.n) {
		s.t.Fatalf("an answer to another message: %v", v)
	}
	return v
}

func toolNames(v map[string]any) []string {
	res, _ := v["result"].(map[string]any)
	list, _ := res["tools"].([]any)
	var out []string
	for _, x := range list {
		out = append(out, x.(map[string]any)["name"].(string))
	}
	return out
}

func errorOf(v map[string]any) string {
	e, _ := v["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

// relayStudio is the desktop app's Studio: sign-in off, one person, with
// machines to set up, each of which is f.
func relayStudio(t *testing.T) (*Module, *testMachine) {
	t.Helper()
	quick(t)
	m := parityModule(t, nil)
	m.Tools = goTools{m}
	f := newTestMachine(t)
	f.on(m)
	machines := map[string]bridgeMach{
		"workspace": {ID: "workspace", Kind: "workspace", Name: "workspace", Owner: "ada", Status: "connected"},
		"m-ada":     {ID: "m-ada", Kind: "cloud", Name: "adas-cluster", Owner: "ada", Status: "connected"},
		"m-laptop":  {ID: "m-laptop", Kind: "local", Name: "adas-laptop", Owner: "ada", Status: "connected"},
	}
	m.bridgeMachineFn = func(r *http.Request, id string) (bridgeMach, error) {
		if mach, ok := machines[id]; ok {
			return mach, nil
		}
		return bridgeMach{}, platform.KbError(404, "not yours")
	}
	m.bridgeMachinesFn = func(*http.Request) ([]bridgeMach, error) {
		return []bridgeMach{machines["workspace"], machines["m-laptop"]}, nil
	}
	m.Convs.AuthEnabled = func() bool { return false }
	addr := m.relayAddress(httptest.NewRequest("GET", "/", nil))
	m.bridgeReachFn = func(*http.Request) (string, string) { return addr, "" }
	return m, f
}

// quick has a relay that drops open again at once.
func quick(t *testing.T) {
	was := toolsRelayBackoff
	toolsRelayBackoff = []time.Duration{50 * time.Millisecond, 200 * time.Millisecond}
	t.Cleanup(func() { toolsRelayBackoff = was })
}

func newTestMachine(t *testing.T) *testMachine {
	dir, err := os.MkdirTemp("", "tr")
	if err != nil {
		t.Fatal(err)
	}
	f := &testMachine{t: t, home: filepath.Join(dir, "home"), bin: filepath.Join(dir, "bin"), login: "/bin/sh"}
	t.Cleanup(func() { os.RemoveAll(dir) })
	os.MkdirAll(f.home, 0o755)
	os.MkdirAll(f.bin, 0o755)
	// pw code there keeps its entries in files.
	pw := `#!/bin/sh
case "$1 $2" in
'auth token') echo tok-123 ;;
'auth whoami') echo ada ;;
'code mcp') case "$3" in
  get) f=$HOME/entry.$4; [ -f "$f" ] || exit 1; cat "$f" ;;
  add) printf '%s\000' "$@" >"$HOME/added.$7"; echo Added ;;
  remove) rm -f "$HOME/added.$6"; echo Removed ;;
  esac ;;
esac
`
	os.WriteFile(filepath.Join(f.bin, "pw"), []byte(pw), 0o755)
	return f
}

// on makes f the machine pw ssh reaches from m's Studio.
func (f *testMachine) on(m *Module) {
	pool := remote.New(remote.Options{Getenv: func(string) string { return "" }, IndexBase: f.t.TempDir(), Spawn: f.pw})
	m.bridgeRunFn = pool.Run
	m.toolsRelaySpawnFn = f.relay
	f.t.Cleanup(func() { m.toolsRelaysClose(); pool.Close() })
}

// added is what pw code there was given for entry: the arguments of pw.
func (f *testMachine) added(entry string) []string {
	b, _ := os.ReadFile(filepath.Join(f.home, "added."+entry))
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func localSetup(t *testing.T, m *Module, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/mcp/bridge/setup", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if err := m.bridgeSetup(w, r); err != nil {
		return 0, map[string]any{"error": apiMessage(err)}
	}
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// The desktop app's Studio (sign-in off) sets its tools up on a machine
// over a relay: the entry has no address of the Studio's, a session there
// lists and calls the tools as the one person, on the Studio's own ACTIVATE
// credential, and the machine is kept under that person's name here.
func TestTheDesktopAppsToolsGoOverARelay(t *testing.T) {
	testshells.Each(t, func(t *testing.T, _, login string) {
		m, f := relayStudio(t)
		f.login = login
		code, out := localSetup(t, m, `{"machineId":"workspace"}`)
		if code != 200 || out["done"] != true || out["worked"] != true || out["relay"] != true || out["tools"].(float64) < 5 {
			t.Fatalf("%d %v", code, out)
		}
		r := httptest.NewRequest("GET", "/", nil)
		addr := m.relayAddress(r)
		args := f.added(relayEntry)
		if i := slices.Index(args, bridgeShimName); i < 0 || args[i+1] != addr || len(args) != i+3 {
			t.Fatalf("piko was given %q", args)
		}
		if p := m.bridgePrefs().get(localViewer, "workspace"); p.URL != addr || !p.Relay || p.Site != "workspace" {
			t.Fatalf("kept %+v", p)
		}
		s := f.shim(addr, filepath.Join(f.bin, "pw"))
		if v := s.ask("initialize", `{}`); v["result"] == nil {
			t.Fatalf("%v", v)
		}
		s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		names := toolNames(s.ask("tools/list", `{}`))
		for _, n := range []string{"search_kb", "list_libraries", "greet", "list_workflows"} {
			if !slices.Contains(names, n) {
				t.Errorf("%s is not listed: %v", n, names)
			}
		}
		if v := s.ask("tools/call", `{"name":"greet","arguments":{}}`); !strings.Contains(fmt.Sprint(v["result"]), "hi") {
			t.Errorf("greet: %v", v)
		}
		if f.keys[0] != "k" {
			t.Errorf("opened with %q", f.keys)
		}
		// The directory is the account's own, and so is what is in it.
		dirs, _ := filepath.Glob(filepath.Join(f.home, ".local/state/studio-mcp/*"))
		if len(dirs) != 1 {
			t.Fatalf("%v", dirs)
		}
		if st, _ := os.Stat(dirs[0]); st.Mode().Perm() != 0o700 {
			t.Errorf("the relay's directory is %v", st.Mode())
		}
		if st, _ := os.Stat(filepath.Join(dirs[0], "in")); st == nil || st.Mode().Perm() != 0o600 || st.Mode()&os.ModeNamedPipe == 0 {
			t.Errorf("its FIFO is %v", st)
		}
		// Nothing is left of the messages once the session ends.
		s.in.Close()
		s.cmd.Wait()
		waitFor(t, func() bool {
			left, _ := filepath.Glob(filepath.Join(dirs[0], "?.*"))
			return len(left) == 0
		})
		if left, _ := filepath.Glob(filepath.Join(dirs[0], "?.*")); len(left) > 0 {
			t.Errorf("left there: %v", left)
		}
	})
}

// A relay whose pw ssh drops opens again by itself, and the session there
// goes on without starting again; so it does after the Studio restarts.
func TestTheRelayOpensAgain(t *testing.T) {
	m, f := relayStudio(t)
	if code, out := localSetup(t, m, `{"machineId":"workspace"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	r := httptest.NewRequest("GET", "/", nil)
	s := f.shim(m.relayAddress(r), "pw")
	s.ask("initialize", `{}`)
	f.drop()
	waitFor(t, func() bool { return f.relays() == 2 })
	if n := toolNames(s.ask("tools/list", `{}`)); !slices.Contains(n, "search_kb") {
		t.Fatalf("after the pw ssh dropped: %v", n)
	}
	// The Studio stops, and while none runs a call waits; the same data
	// folder's next run answers it from the person's first request.
	relaysEnd(m)
	s.n++
	s.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/list"}`, s.n))
	time.Sleep(time.Second)
	m.toolsRelayTouch(r)
	if v := s.read(); !slices.Contains(toolNames(v), "search_kb") {
		t.Fatalf("after the Studio restarted: %v", v)
	}
	if f.relays() != 3 {
		t.Errorf("%d relays opened", f.relays())
	}
}

// A relay of another run of the Studio is that run's from when a session
// there finds it up: a message sent the moment it is, is answered, and not
// said to be lost with the run before.
func TestAMessageSentAsTheRelayComesUpIsAnswered(t *testing.T) {
	m, f := relayStudio(t)
	if code, out := localSetup(t, m, `{"machineId":"workspace"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	r := httptest.NewRequest("GET", "/", nil)
	s := f.shim(m.relayAddress(r), "pw")
	s.ask("initialize", `{}`)
	relaysEnd(m)
	// The relay stays longer than the session's look for it (once a
	// second) at what comes after its first sign of being up.
	mv := "#!/bin/sh\n/bin/mv \"$@\" || exit\ncase \"$*\" in */alive) [ -f \"$HOME/slow\" ] || { : >\"$HOME/slow\"; sleep 1.5; } ;; esac\n"
	if err := os.WriteFile(filepath.Join(f.bin, "mv"), []byte(mv), 0o755); err != nil {
		t.Fatal(err)
	}
	m.toolsRelayTouch(r)
	if v := s.ask("tools/list", `{}`); !slices.Contains(toolNames(v), "search_kb") {
		t.Fatalf("%v", v)
	}
	if _, err := os.Stat(filepath.Join(f.home, "slow")); err != nil {
		t.Error("the relay was not held as it came up")
	}
}

// Two messages at once are each answered, and one the relay took as it
// dropped is said to be lost, not sent again.
func TestAMessageLostWithTheRelayIsNotSentAgain(t *testing.T) {
	m, f := relayStudio(t)
	if code, out := localSetup(t, m, `{"machineId":"workspace"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	r := httptest.NewRequest("GET", "/", nil)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		s := f.shim(m.relayAddress(r), "pw")
		go func() {
			defer wg.Done()
			for range 5 {
				if n := toolNames(s.ask("tools/list", `{}`)); !slices.Contains(n, "search_kb") {
					t.Errorf("%v", n)
				}
			}
		}()
	}
	wg.Wait()
	// The Studio holds the call back, so it is under way as the Studio
	// ends and another run of it opens the relay.
	tr := m.toolsRelayOf(localViewer, "workspace")
	for range toolsCallsMost {
		tr.calls <- struct{}{}
	}
	s := f.shim(m.relayAddress(r), "pw")
	s.send(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"greet","arguments":{}}}`)
	dirs, _ := filepath.Glob(filepath.Join(f.home, ".local/state/studio-mcp/*"))
	waitFor(t, func() bool {
		w, _ := filepath.Glob(filepath.Join(dirs[0], "w.*"))
		p, _ := filepath.Glob(filepath.Join(dirs[0], "p.*"))
		return len(w) == 1 && len(p) == 1
	})
	relaysEnd(m)
	m.toolsRelayTouch(r)
	if v := s.read(); v["id"] != float64(7) || !strings.Contains(errorOf(v), "it may have run") {
		t.Errorf("%v", v)
	}
}

// A message under way as the pw ssh drops is answered once the relay opens
// again, and runs once.
func TestAMessageOutlastsADrop(t *testing.T) {
	m, f := relayStudio(t)
	if code, out := localSetup(t, m, `{"machineId":"workspace"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	r := httptest.NewRequest("GET", "/", nil)
	tr, p := m.toolsRelayOf(localViewer, "workspace"), m.toolsRelays()
	for range toolsCallsMost {
		tr.calls <- struct{}{}
	}
	taken := func() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.taken) }
	n := taken()
	s := f.shim(m.relayAddress(r), "pw")
	s.send(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"greet","arguments":{}}}`)
	waitFor(t, func() bool { return taken() == n+1 })
	f.drop()
	waitFor(t, func() bool { return f.relays() == 2 })
	waitFor(t, func() bool { state, _ := tr.said(); return state == "up" })
	for range toolsCallsMost {
		<-tr.calls
	}
	if v := s.read(); v["id"] != float64(7) || !strings.Contains(fmt.Sprint(v["result"]), "hi") {
		t.Errorf("%v", v)
	}
	if taken() != n+1 {
		t.Errorf("it ran %d times", taken()-n)
	}
	// The Studio closing the relay ends what it ran there.
	m.toolsRelayDrop(localViewer, "workspace")
	dirs, _ := filepath.Glob(filepath.Join(f.home, ".local/state/studio-mcp/*"))
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dirs[0], "alive")); return err != nil })
}

// With no relay there, a session's call says what to do; where the entry
// has the Studio's address too, it goes there.
func TestTheShimWithoutARelay(t *testing.T) {
	noSystemCurl(t)
	f := newTestMachine(t)
	fast := strings.Replace(strings.Replace(bridgeShim, "c=15 ;;", "c=1 ;;", 1), "c=40 ;;", "c=1 ;;", 1)
	cmd := exec.Command("sh", "-c", fast, bridgeShimName, "relay:aa", "pw")
	cmd.Env, cmd.Stdin = f.env(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n")
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "Open ACTIVATE Studio, wait a few seconds, then try again.") {
		t.Errorf("%v %s", err, out)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"over":"https"}}`)
	}))
	defer srv.Close()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	s := f.shim("relay:aa", filepath.Join(f.bin, "pw"), srv.URL+"/api/mcp")
	if v := s.ask("tools/list", `{}`); !strings.Contains(fmt.Sprint(v["result"]), "https") {
		t.Errorf("%v", v)
	}
}

// Where a machine does not reach a Studio behind the session proxy over
// HTTPS, its tools go over a relay, with the address kept as the way back;
// what comes over it is the person's, on their own credential.
func TestAMachineThatReachesNoStudioGetsARelay(t *testing.T) {
	quick(t)
	m, _, id := setupStudio(t)
	f := newTestMachine(t)
	f.on(m)
	// Bob's sign-in, which the Studio keeps.
	signIn := "pwt_bobs.key"
	m.pf.SignInKey = func(sub string) string {
		if sub == "bob" {
			return signIn
		}
		return ""
	}
	// curl there opens no connection to the Studio.
	noSystemCurl(t)
	os.WriteFile(filepath.Join(f.bin, "curl"), []byte("#!/bin/sh\necho 'curl: (35) ssl handshake failure' >&2\nprintf 000\nexit 35\n"), 0o755)
	os.WriteFile(filepath.Join(f.bin, "pw"), []byte(strings.Replace(read(t, filepath.Join(f.bin, "pw")), "echo ada", "echo bob", 1)), 0o755)
	code, out := setupAs(t, m, bobProxy, `{"conversationId":"`+id+`"}`)
	if code != 200 || out["worked"] != true || out["relay"] != true {
		t.Fatalf("%d %v", code, out)
	}
	r := setupReq(bobProxy)
	url := "https://platform.example/me/session/ada/studio/api/mcp"
	args := f.added(studioMCPName)
	if i := slices.Index(args, bridgeShimName); i < 0 || args[i+1] != m.relayAddress(r) || args[len(args)-1] != url {
		t.Fatalf("piko was given %q", args)
	}
	if p := m.bridgePrefs().get("bob", "m-bob"); p.URL != url || !p.Relay {
		t.Fatalf("kept %+v", p)
	}
	if f.keys[0] != "pwt_bobs.key" {
		t.Errorf("opened with %q", f.keys)
	}
	if o := m.bridgeOffer(r, bridgeMach{ID: "m-bob", Kind: "cloud", Name: "bobs-cluster", Owner: "bob", Status: "connected"}); o.State != "set" || !o.Relay {
		t.Errorf("%+v", o)
	}
	s := f.shim(m.relayAddress(r), "pw", url)
	if n := toolNames(s.ask("tools/list", `{}`)); !slices.Contains(n, "search_kb") {
		t.Errorf("%v", n)
	}
	// Bob's credential taken back: his relay answers no more.
	signIn = ""
	m.Keys.Clear("bob")
	if v := s.ask("tools/call", `{"name":"greet","arguments":{}}`); !strings.Contains(errorOf(v), "has no ACTIVATE sign-in of yours now") {
		t.Errorf("%v", v)
	}
}

func read(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// relaysEnd ends m's run of the relays, so the next use of them is another
// run's. A message the ended run was still taking in may read m.relays as
// it goes, so it is cleared under the lock that guards it.
func relaysEnd(m *Module) {
	m.toolsRelaysClose()
	m.bridgeMu.Lock()
	defer m.bridgeMu.Unlock()
	m.relays, m.toolsStudioID = nil, ""
}

// A chat the desktop app starts on a machine, and one it continues there,
// have the relay up before the message goes, and say why where it is not.
func TestAChatElsewhereWaitsForItsRelay(t *testing.T) {
	m, f := relayStudio(t)
	if code, out := localSetup(t, m, `{"machineId":"workspace"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	relaysEnd(m)
	r := httptest.NewRequest("POST", "/", nil)
	link := &conversations.PWCodeLink{Relay: true, Machine: "workspace", MachineName: "workspace", Session: "s1", HasTools: true}
	if why := m.relayedToolsReady(r.Context(), r, link); why != "" {
		t.Fatal(why)
	}
	if state, _ := m.toolsRelayOf(localViewer, "workspace").said(); state != "up" {
		t.Fatalf("the relay is %s", state)
	}
	relaysEnd(m)
	f.setOff(true)
	why := m.relayedToolsReady(r.Context(), r, link)
	if !strings.Contains(why, "connection to workspace is not up (ssh: connect to host workspace: no route)") {
		t.Errorf("%q", why)
	}
	if o := m.bridgeOffer(r, bridgeMach{ID: "workspace", Kind: "workspace", Name: "workspace", Owner: "ada", Status: "connected"}); o.State != "set" || !strings.Contains(o.RelayDown, "no route") {
		t.Errorf("%+v", o)
	}
	// Taken out, the relay is not opened again.
	f.setOff(false)
	m.toolsRelayDrop(localViewer, "workspace")
	m.bridgePrefs().set(localViewer, "workspace", bridgePref{Declined: true})
	n := f.relays()
	m.relayedToolsReady(r.Context(), r, link)
	m.toolsRelayTouch(r)
	if f.relays() != n {
		t.Error("a relay was opened for a machine without the tools")
	}
}
