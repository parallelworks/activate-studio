//go:build !windows

package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// deviceMachine is a cluster whose pw takes a device sign-in as the real
// one does with no terminal: the address and code on stderr, then it waits.
// A test approves by writing approve (the account that approved it); pw
// then saves a credential, which whoami there reads. A test that lets the
// code lapse writes expire. pid holds the stand-in's PID, written before
// the code is printed, so a test that has seen the code can read it.
type deviceMachine struct {
	dir                        string
	cred, approve, expire, pid string
	host                       string
}

const devicePrompt = `echo $$ > "$PIDF"
printf '%s\n\n  %s\n\n%s\n\n  %s\n\n%s\n' 'To sign in, open this page in a browser:' "https://$HOST/device" 'and enter this code:' 'WXYZ-1234' 'Waiting for approval...' >&2
while :; do
  if [ -f "$APPROVE" ]; then umask 077; printf '{"user":"%s"}' "$(cat "$APPROVE")" > "$CRED"; echo 'Signed in.' >&2; exit 0; fi
  if [ -f "$EXPIRE" ]; then echo 'Error: the device code expired' >&2; exit 1; fi
  sleep 0.05
done`

func newDeviceMachine(t *testing.T, m *Module, w *clusterWhoami) *deviceMachine {
	t.Helper()
	dir := t.TempDir()
	dm := &deviceMachine{dir: dir, cred: filepath.Join(dir, "credentials"), approve: filepath.Join(dir, "approve"), expire: filepath.Join(dir, "expire"), pid: filepath.Join(dir, "pid")}
	d := pwSites().Daemon
	d.SetDeviceSpawn(func(resource, key, host string) *exec.Cmd {
		dm.host = host
		cmd := exec.Command("sh", "-c", devicePrompt)
		cmd.Env = append(os.Environ(), "HOST="+host, "APPROVE="+dm.approve, "EXPIRE="+dm.expire, "CRED="+dm.cred, "PIDF="+dm.pid)
		return cmd
	})
	// whoami there reads what the sign-in saved.
	d.SetSignInSpawn(func(resource, key string) *exec.Cmd {
		w.mu.Lock()
		w.asked++
		w.mu.Unlock()
		return exec.Command("sh", "-c", `if [ -f "$1" ]; then sed 's/.*"user":"\([^"]*\)".*/\1/' "$1"; echo; echo "@@studio-whoami 0"; else echo "[ERROR] no context configured; use 'pw auth' to authenticate"; echo "@@studio-whoami 1"; fi`, "who", dm.cred)
	})
	return dm
}

func deviceCall(t *testing.T, m *Module, method, path, body string) pwcode.DeviceSignIn {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := m.signInRoutesHandler(t, method+" "+strings.SplitN(path, "?", 2)[0])(rec, as("cy", method, path, body)); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	var st pwcode.DeviceSignIn
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("%s: %s", path, rec.Body.String())
	}
	return st
}

func waitDevice(t *testing.T, m *Module, want string) pwcode.DeviceSignIn {
	t.Helper()
	var st pwcode.DeviceSignIn
	for i := 0; i < 200; i++ {
		st = deviceCall(t, m, http.MethodGet, "/api/chat/pwcode/signin/device?machine=studio", "")
		if st.State == want {
			return st
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("state %q, want %q: %+v", st.State, want, st)
	return st
}

// pidAlive says whether the stand-in whose PID file is file still runs.
// The stand-in prints the code before it writes its PID, so a start that
// has answered may not have written it yet: the file is read until it
// holds a PID.
func pidAlive(t *testing.T, file string) bool {
	t.Helper()
	var b []byte
	var pid int
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		b, _ = os.ReadFile(file)
		if _, err := fmtSscan(strings.TrimSpace(string(b)), &pid); err == nil && pid != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no pid: %q", b)
		}
	}
	return syscall.Kill(pid, 0) == nil
}

// Sign pw code in on the Studio's own cluster: the code pw prints is shown;
// once it is approved as the viewer, whoami there confirms it, the cached
// answer turns signed in, and the viewer's live session there reads the
// sign-in (reauthenticate with no credential). Another tab sees each state.
func TestSignPwCodeInOnTheMachine(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	reauth := []string{}
	f.routes = map[string]http.HandlerFunc{
		"GET /v1/sessions": func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode([]any{map[string]any{"id": "s1", "status": "running"}, map[string]any{"id": "s0", "status": "closed"}})
		},
		"POST /v1/sessions/s1/reauthenticate": func(w http.ResponseWriter, r *http.Request) {
			b := map[string]any{}
			json.NewDecoder(r.Body).Decode(&b)
			f.mu.Lock()
			reauth = append(reauth, "s1 "+strings.TrimSpace(func() string { x, _ := json.Marshal(b); return string(x) }()))
			f.mu.Unlock()
			w.Write([]byte(`{}`))
		},
	}
	w := &clusterWhoami{}
	m := unsignedCluster(t, f, w)
	dm := newDeviceMachine(t, m, w)
	if si := pwSites().Daemon.CheckSignIn(t.Context(), "testcluster", "cy-own-key", "testcluster", true); si.State != pwcode.SignedOut || !strings.Contains(si.Message, "Press Sign pw code in on testcluster") {
		t.Fatalf("before: %+v", si)
	}

	st := deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device", `{"machine":"studio"}`)
	if st.State != pwcode.DeviceWaiting || st.Code != "WXYZ-1234" || st.URL != "https://"+dm.host+"/device" || dm.host == "" {
		t.Fatalf("started: %+v (host %q)", st, dm.host)
	}
	// One at a time: a second start answers the one waiting.
	if again := deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device", `{"machine":"studio"}`); again.Code != st.Code || again.StartedAt != st.StartedAt {
		t.Errorf("a second sign-in started: %+v", again)
	}
	if _, err := os.Stat(dm.cred); err == nil {
		t.Fatal("something was saved before approval")
	}
	// Approved in the browser, in another tab.
	os.WriteFile(dm.approve, []byte("cy"), 0o600)
	done := waitDevice(t, m, pwcode.DeviceDone)
	if done.User != "cy" || !strings.Contains(done.Message, "signed in to ACTIVATE as cy") {
		t.Errorf("done: %+v", done)
	}
	if si, ok := pwSites().Daemon.CachedSignIn("testcluster", "cy-own-key"); !ok || si.State != pwcode.SignedIn {
		t.Errorf("kept: %+v %v", si, ok)
	}
	for i := 0; i < 100; i++ {
		f.mu.Lock()
		n := len(reauth)
		f.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(reauth) != 1 || reauth[0] != "s1 {}" {
		t.Errorf("reauthenticated %v, want the live session with no credential", reauth)
	}
	if info, err := os.Stat(dm.cred); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("credential: %v %v", info, err)
	}
}

// A code nobody approves expires: the sign-in says so and its pw ssh ends.
// Cancel ends it at once by its PID, and nothing is saved.
func TestADeviceSignInExpiresOrIsCanceled(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	w := &clusterWhoami{}
	m := unsignedCluster(t, f, w)
	dm := newDeviceMachine(t, m, w)

	// The Studio's own limit.
	prev := pwcode.DeviceExpiry
	pwcode.DeviceExpiry = 400 * time.Millisecond
	st := deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device", `{"machine":"studio"}`)
	pwcode.DeviceExpiry = prev
	if st.State != pwcode.DeviceWaiting {
		t.Fatalf("%+v", st)
	}
	exp := waitDevice(t, m, pwcode.DeviceExpired)
	if !strings.Contains(exp.Message, "expired") {
		t.Errorf("%+v", exp)
	}
	time.Sleep(200 * time.Millisecond)
	if pidAlive(t, dm.pid) {
		t.Error("the expired sign-in's pw ssh still runs")
	}

	// pw's own code lapsing.
	os.Remove(dm.pid)
	deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device", `{"machine":"studio"}`)
	os.WriteFile(dm.expire, nil, 0o600)
	waitDevice(t, m, pwcode.DeviceExpired)
	os.Remove(dm.expire)

	// Cancel.
	os.Remove(dm.pid)
	if st := deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device", `{"machine":"studio"}`); st.State != pwcode.DeviceWaiting {
		t.Fatalf("restart: %+v", st)
	}
	if !pidAlive(t, dm.pid) {
		t.Fatal("not running")
	}
	c := deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device/cancel", `{"machine":"studio"}`)
	if c.State != pwcode.DeviceCanceled || !strings.Contains(c.Message, "Nothing was saved") {
		t.Errorf("cancel: %+v", c)
	}
	time.Sleep(200 * time.Millisecond)
	if pidAlive(t, dm.pid) {
		t.Error("the canceled pw ssh still runs")
	}
	// Approving afterwards changes nothing.
	os.WriteFile(dm.approve, []byte("cy"), 0o600)
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(dm.cred); err == nil {
		t.Error("a canceled sign-in saved a credential")
	}
	if st := deviceCall(t, m, http.MethodGet, "/api/chat/pwcode/signin/device?machine=studio", ""); st.State != pwcode.DeviceCanceled {
		t.Errorf("after: %+v", st)
	}
}

// A code approved by another account is not the viewer's sign-in: it is
// said, and not counted as done.
func TestADeviceSignInApprovedByAnotherAccountIsNotTheirs(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	w := &clusterWhoami{}
	m := unsignedCluster(t, f, w)
	dm := newDeviceMachine(t, m, w)
	deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device", `{"machine":"studio"}`)
	os.WriteFile(dm.approve, []byte("someone-else"), 0o600)
	st := waitDevice(t, m, pwcode.DeviceFailed)
	if !strings.Contains(st.Message, "signed in as someone-else, not as you (cy)") {
		t.Errorf("%+v", st)
	}
}

func fmtSscan(s string, pid *int) (int, error) { return fmt.Sscan(s, pid) }
