//go:build !windows

package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwstand"
)

// What a person who already uses piko with an ACTIVATE sign-in has: pw's
// sign-in and its list of endpoints, piko's own settings, and the shell's
// start files.
var personsFiles = map[string]string{
	".config/pw/inference-servers.json": `{"mine":{"url":"https://mine.example.net/v1","apiKeyFile":"/k/mine"}}` + "\n",
	".config/piko/settings.json":        `{"theme":"dark"}` + "\n",
	".bashrc":                           "export PATH=\"$HOME/tools/bin:$PATH\"\n",
	".profile":                          "[ -f ~/.bashrc ] && . ~/.bashrc\n",
	".zshrc":                            "export EDITOR=vi\n",
}

// digestsUnder is every file under dir with its SHA-256, by its path from
// dir.
func digestsUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		s := sha256.Sum256(b)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = hex.EncodeToString(s[:])
		return nil
	})
	return out
}

// personRun is what one start, chat and stop of a Studio did, for a person
// who uses piko with an ACTIVATE sign-in: the pw commands the Studio ran
// at the start and in all, the requests to the platform at the start and
// in all, the chat's engine as the Studio offers it, and the person's
// files before and after.
type personRun struct {
	startPW, allPW     []string
	startAsks, allAsks int32
	engine             string
	before, after      map[string]string
	reply              string
}

func runAsPikoPerson(t *testing.T, env map[string]string) personRun {
	t.Helper()
	home := t.TempDir()
	for rel, body := range personsFiles {
		p := filepath.Join(home, rel)
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The platform: every request to it is counted, and none answered.
	var asks atomic.Int32
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asks.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(platform.Close)
	// The model the person's piko answers with.
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Answer to: hello"}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}))
	t.Cleanup(model.Close)
	standEnv := map[string]string{"HOME": home, "PWSTAND_RETRY_SCALE": "0"}
	getenv := func(k string) string { return standEnv[k] }
	if err := pwstand.WriteIdentity(getenv, "stand", pwstand.Identity{Server: model.URL, APIKey: "key-stand"}); err != nil {
		t.Fatal(err)
	}
	// The pw the Studio finds: each command it is run with is logged.
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	os.WriteFile(filepath.Join(bin, "pw"), []byte("#!/bin/sh\necho \"$*\" >> "+log+"\n[ \"$1\" = --version ] && echo 'pw version v8.5.0'\nexit 0\n"), 0o755)
	calls := func() []string {
		b, _ := os.ReadFile(log)
		var out []string
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if l != "" {
				out = append(out, l)
			}
		}
		sort.Strings(out)
		return out
	}

	run := personRun{before: digestsUnder(t, home)}
	e := map[string]string{"HOME": home, "PW_CLI": filepath.Join(bin, "pw"), "STUDIO_PIKO_PLATFORM_URL": platform.URL, "PWCODE_MODEL": "stand/model-a"}
	for k, v := range env {
		e[k] = v
	}
	// The start: the server's modules, its start hooks, and a moment for
	// what they run in the background.
	m, base, _ := pwModuleOn(t, pwstand.Handler(getenv), e)
	mux := http.NewServeMux()
	pikoinstall.Of(m.A).Routes(mux)
	// Where it listens is set before the start, whose jobs read Cfg.
	u, _ := url.Parse(base)
	m.A.Cfg.Port, _ = strconv.Atoi(u.Port())
	m.A.Cfg.Host = "127.0.0.1"
	ctx, stop := context.WithCancel(context.Background())
	m.A.Start(ctx)
	time.Sleep(500 * time.Millisecond)
	run.startPW, run.startAsks = calls(), asks.Load()

	// A chat on the person's piko, through their daemon.
	run.engine = fmt.Sprint(get(t, base+"/api/chat/engine")["default"])
	pw := pwSites().Daemon.Local()
	v, err := pw.Call(ctx, http.MethodPost, "/v1/sessions", map[string]any{"workspace": "~", "model": "stand/model-a"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	session := jsonv.String(jsonv.Path(v, "id"))
	conv := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: session, Workspace: home, Model: "stand/model-a"}).ID
	if code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/"+session+"/messages", `{"text":"hello"}`); code >= 300 {
		t.Fatalf("send: %d %v", code, out)
	}
	until(t, "the reply", func() bool {
		d, err := pwcode.GetSession(ctx, pw, session)
		return err == nil && jsonv.String(jsonv.Path(d, "status")) == "idle" && !m.following(conv)
	})
	run.reply, _ = thread(m, conv)

	// The stop.
	m.A.Drain("stop", time.Second)
	stop()
	m.A.Wait(5 * time.Second)
	run.allPW, run.allAsks = calls(), asks.Load()
	run.after = digestsUnder(t, home)
	return run
}

// Nothing changes for a person who already uses piko with an ACTIVATE
// sign-in when piko's install is on, as it is by default: what the chat
// offers, their pw's sign-in and list of endpoints, piko's settings and
// the shell's files are as with it off, byte for byte the same after a
// start, a chat and a stop. The start alone runs no pw command and asks
// the platform nothing, with it on as with it off.
func TestOnByDefaultLeavesAPikoPersonAsTheyWere(t *testing.T) {
	off := runAsPikoPerson(t, map[string]string{"STUDIO_PIKO_OFFER": "off"})
	on := runAsPikoPerson(t, nil)
	for name, r := range map[string]personRun{"off": off, "on": on} {
		if len(r.startPW) != 0 || r.startAsks != 0 {
			t.Errorf("%s: the start ran pw %q and asked the platform %d times", name, r.startPW, r.startAsks)
		}
		for rel := range personsFiles {
			if r.after[rel] != r.before[rel] {
				t.Errorf("%s: %s changed", name, rel)
			}
		}
		if creds := ".config/pw/credentials"; r.after[creds] != r.before[creds] {
			t.Errorf("%s: pw's sign-in changed", name)
		}
		if !strings.Contains(r.reply, "Answer to: hello") {
			t.Errorf("%s: the chat: %q", name, r.reply)
		}
	}
	if on.engine != off.engine {
		t.Errorf("the chat's default: %q on, %q off", on.engine, off.engine)
	}
	if strings.Join(on.allPW, "|") != strings.Join(off.allPW, "|") || on.allAsks != off.allAsks {
		t.Errorf("pw run %q and the platform asked %d times on; %q and %d off", on.allPW, on.allAsks, off.allPW, off.allAsks)
	}
	// What else the chat left in the home, its daemon's own files, is the
	// same with it on as off: a session's file by its folder, its name
	// being the session's own.
	paths := func(d map[string]string) string {
		var out []string
		for p := range d {
			if dir := filepath.Dir(p); filepath.Base(dir) == "code-sessions" {
				p = dir + "/<session>"
			}
			out = append(out, p)
		}
		sort.Strings(out)
		return strings.Join(out, "\n")
	}
	if paths(on.after) != paths(off.after) {
		t.Errorf("files in the home on:\n%s\noff:\n%s", paths(on.after), paths(off.after))
	}
}
