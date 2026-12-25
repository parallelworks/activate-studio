//go:build linux

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/tryagain"
)

// TestRealPikoTurnIsInTheChat: with the real pw's piko, a chat's first
// message, one steered into its reply from the chat and one sent as
// direction from the session's view: the Studio's copy of the chat has the
// three in order and the reply after them, as the session's history has
// them, and the same read again after a restart. piko's history names no
// turn on a message of the person's; the stand-in daemon is checked against
// it here. PIKO_REAL_PW names the pw, or "fetch" with PIKO_REAL_PLATFORM
// (CI): pw as the Studio installs it from that platform's manifest, then
// the test again in a network of its own, loopback only. No sign-in is
// used or made: the session's model is an inference server of the test's
// own, in its home of its own.
func TestRealPikoTurnIsInTheChat(t *testing.T) {
	pw := os.Getenv("PIKO_REAL_PW")
	if pw == "" {
		t.Skip("PIKO_REAL_PW names no pw")
	}
	if pw == "fetch" {
		host := os.Getenv("PIKO_REAL_PLATFORM")
		if host == "" {
			t.Fatal("PIKO_REAL_PW=fetch needs PIKO_REAL_PLATFORM")
		}
		src, err := pikoinstall.PlatformSource(host)
		if err != nil {
			t.Fatal(err)
		}
		// Each read tried again where the platform fails for a moment
		// (internal/tryagain).
		man := tryagain.Read(t, "the manifest", func() (*pikoinstall.Manifest, error) { return src.Manifest(context.Background()) })
		in := tryagain.Read(t, "the install", func() (*pikoinstall.Installed, error) {
			return pikoinstall.Install(context.Background(), src, man, t.TempDir(), func(pikoinstall.Progress) {})
		})
		cmd := exec.Command("unshare", "-rmnpf", "--mount-proc", "--", "sh", "-c", `ip link set lo up && exec "$0" -test.run='^TestRealPikoTurnIsInTheChat$' -test.v -test.count=1`, os.Args[0])
		cmd.Env = append(os.Environ(), "PIKO_REAL_PW="+in.PW)
		out, err := cmd.CombinedOutput()
		for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			t.Log(line)
		}
		if err != nil {
			t.Fatalf("in its own network: %v", err)
		}
		return
	}
	v, _ := exec.Command(pw, "--version").CombinedOutput()
	t.Logf("pw: %s", strings.TrimSpace(string(v)))
	b := newRealBed(t, pw)

	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 3s alpha one"})
	within(t, 30*time.Second, "the turn to run", func() bool { return b.status(t) == "running" })
	b.steer(t, "bravo two")
	time.Sleep(300 * time.Millisecond)
	b.steer(t, "charlie three")
	within(t, 60*time.Second, "the turn to end", func() bool { return b.status(t) == "idle" && !b.m.following(b.conv) })
	for _, x := range b.history(t) {
		o := jsonv.Obj(x)
		t.Logf("history: %s turnId=%q messageId=%q %.60q", jsonv.String(jsonv.Path(o, "kind")), jsonv.String(jsonv.Path(o, "turnId")), jsonv.String(jsonv.Path(o, "messageId")), jsonv.String(jsonv.Path(o, "text")))
	}
	check := func(when string) {
		t.Helper()
		got, beside := thread(b.m, b.conv)
		if !strings.HasPrefix(got, "take 3s alpha one | bravo two | charlie three | ") || strings.Count(got, " | ") != 3 || beside != 0 {
			t.Fatalf("%s: chat %q (%d beside it)", when, got, beside)
		}
		c := b.m.Conv.Get(b.conv)
		if last := c.Messages[len(c.Messages)-1]; last.Role != "assistant" || len(c.Messages) != 4 {
			t.Fatalf("%s: the reply is not after the three: %+v", when, c.Messages)
		}
		t.Logf("%s: %q", when, got)
	}
	check("as the turn ended")
	b.restart()
	b.opened(t)
	b.opened(t)
	check("after a restart, opened twice")
}

// newRealBed is a chat whose session is on the real pw's piko daemon,
// started in a home of the test's own with no sign-in, its model an
// inference server of the test's (realModel).
func newRealBed(t *testing.T, pw string) *standBed {
	t.Helper()
	// Short paths: the daemon's socket must fit in 108 bytes.
	dir, err := os.MkdirTemp("/tmp", "rh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
			if err == nil && fi.IsDir() {
				os.Chmod(p, 0o700)
			}
			return nil
		})
		os.RemoveAll(dir)
	})
	home, ws := filepath.Join(dir, "h"), filepath.Join(dir, "w")
	for _, d := range []string{filepath.Join(home, ".config", "pw"), ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	model := httptest.NewServer(realModel())
	t.Cleanup(model.Close)
	servers, _ := json.Marshal(map[string]any{"stand": map[string]any{"url": model.URL + "/v1", "apiKeyEnv": "PIKO_KEY", "models": []any{map[string]any{"id": "bed-coder"}}}})
	if err := os.WriteFile(filepath.Join(home, ".config", "pw", "inference-servers.json"), servers, 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "PIKO_KEY=tok-bed"}
	run := func(args ...string) error {
		cmd := exec.Command(pw, args...)
		cmd.Env, cmd.Dir = env, home
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, out)
		}
		return nil
	}
	if err := run("code", "daemon", "start"); err != nil {
		t.Fatalf("the daemon: %v", err)
	}
	t.Cleanup(func() { run("code", "daemon", "stop") })
	socks, _ := filepath.Glob(filepath.Join(home, ".local", "state", "pw", "code-*.sock"))
	if len(socks) != 1 {
		t.Fatalf("the daemon's socket: %v", socks)
	}
	sock := socks[0]
	daemon := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.Out.URL.Scheme, r.Out.URL.Host = "http", "daemon" },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}},
		FlushInterval: -1,
	}
	m, base, _ := pwModuleOn(t, daemon, nil)
	b := &standBed{m: m, base: base, pw: pwSites().Daemon.Local()}
	const name = "inference-server/stand/bed-coder"
	s, err := b.pw.Call(context.Background(), http.MethodPost, "/v1/sessions", map[string]any{"workspace": ws, "model": name, "remoteControl": false}, 0)
	if err != nil {
		t.Fatal(err)
	}
	b.session = jsonv.String(jsonv.Path(s, "id"))
	b.conv = m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: b.session, Workspace: ws, Model: name}).ID
	return b
}

// realModel is an OpenAI-compatible model that answers "Answer to: " and
// the person's messages since its last answer; one that says "take Ns"
// waits N seconds first, so that a turn runs while the test steers it.
func realModel() http.Handler {
	take := regexp.MustCompile(`\btake (\d{1,2})s\b`)
	text := func(c any) string {
		switch c := c.(type) {
		case string:
			return c
		case []any:
			var s []string
			for _, p := range c {
				if o, ok := p.(map[string]any); ok {
					t, _ := o["text"].(string)
					s = append(s, t)
				}
			}
			return strings.Join(s, " ")
		}
		return ""
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"id": "bed-coder", "object": "model"}}})
			return
		}
		var q struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		var tail []string
		for i := len(q.Messages) - 1; i >= 0 && q.Messages[i].Role != "assistant"; i-- {
			if q.Messages[i].Role == "user" {
				tail = append([]string{strings.TrimSpace(text(q.Messages[i].Content))}, tail...)
			}
		}
		if len(tail) > 0 {
			if m := take.FindStringSubmatch(tail[len(tail)-1]); m != nil {
				n, _ := strconv.Atoi(m[1])
				select {
				case <-time.After(time.Duration(n) * time.Second):
				case <-r.Context().Done():
					return
				}
			}
		}
		answer := "Answer."
		if len(tail) > 0 {
			answer = "Answer to: " + strings.Join(tail, "\n")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []map[string]any{
			{"index": 0, "delta": map[string]any{"role": "assistant", "content": answer}},
			{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"},
		} {
			b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion.chunk", "model": "bed-coder", "choices": []any{c}})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
}

// within waits up to d for f.
func within(t *testing.T, d time.Duration, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
