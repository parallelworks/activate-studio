//go:build !windows

package userlibs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/pwstand"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/testshells"
)

// Adding a library on a Studio with sign-in, as each kind of person, by
// each name of the Studio's cluster, through the routes the Add a library
// dialog calls. pw is the platform stand-in (internal/pwstand, cmd/pw-stand),
// run by the Studio's own session pool as it runs pw: a bare name is looked
// up among the clusters of the key's account, pw://owner/name reaches a
// cluster only for its owner and those it is shared with, and the command
// runs through the account's login shell, as sshd runs it.
//
// The Studio runs on olivia's cluster team-cluster, shared with bob and not
// with eve. A library's build and a connected index need GUFI; where it is
// not installed (CI), those cells check only that the right person's
// session started.

var (
	standOnce sync.Once
	standBin  string
	standErr  error
)

// pwStand is the stand-in pw, built once.
func pwStand(t *testing.T) string {
	t.Helper()
	standOnce.Do(func() {
		dir, err := os.MkdirTemp("", "pw-stand-")
		if err != nil {
			standErr = err
			return
		}
		standBin = filepath.Join(dir, "pw-stand")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "build", "-o", standBin, "../../cmd/pw-stand")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			standErr = fmt.Errorf("%v: %s", err, b)
		}
	})
	if standErr != nil {
		t.Fatalf("building the pw stand-in: %v", standErr)
	}
	return standBin
}

// Markers in each person's files on the cluster; none may reach another.
var secretOf = map[string]string{"olivia": "OLIVIA-ONLY-4411", "bob": "BOB-ONLY-5522", "eve": "EVE-ONLY-6633"}

type platformBed struct {
	*harness
	cfg     *pwstand.Config
	cfgPath string
	homes   string
	gufi    bool
}

const (
	homeCluster = "pw://olivia/team-cluster"
	homeShort   = "team-cluster"
)

func newPlatformBed(t *testing.T) *platformBed {
	t.Helper()
	h := newHarness(t, nil)
	b := &platformBed{harness: h, homes: filepath.Join(h.dir, "cluster", "home")}
	gufi := gufiBinDir()
	_, err := os.Stat(filepath.Join(gufi, "gufi_query"))
	b.gufi = err == nil
	b.cfg = &pwstand.Config{
		Accounts: []pwstand.Account{
			{Name: "olivia", Key: "key-olivia-01"},
			{Name: "bob", Key: "key-bob-02"},
			{Name: "eve", Key: "key-eve-03"},
		},
		Clusters: []pwstand.Cluster{{Owner: "olivia", Name: homeShort, Shared: []string{"bob"}, Homes: b.homes,
			Path: "/usr/local/bin:/usr/bin:/bin", Env: noNetwork}},
		Log: filepath.Join(h.dir, "pw.log"),
	}
	for name, secret := range secretOf {
		home := filepath.Join(b.homes, name)
		write(t, filepath.Join(home, "work", strings.ToLower(secret)+".txt"), secret+" notes of "+name+"\n")
		write(t, filepath.Join(home, "work", "runs", "case-1", "input.yaml"), "mach: 0.8\n")
		if b.gufi {
			os.MkdirAll(filepath.Join(home, "idx"), 0o755)
			if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-x", filepath.Join(home, "work"), filepath.Join(home, "idx")).CombinedOutput(); err != nil {
				t.Fatalf("gufi_dir2index: %v %s", err, out)
			}
		}
	}
	b.save()
	wrapper := filepath.Join(h.dir, "bin", "pw")
	exe(t, wrapper, "#!/bin/sh\nPWSTAND_CONFIG='"+b.cfgPath+"' exec '"+pwStand(t)+"' \"$@\"\n")
	h.env["PW_CLI"] = wrapper
	h.env["PW_USER"], h.env["PW_POOL_NAME"] = "olivia", homeShort
	t.Setenv("STUDIO_HOME_CLUSTER", homeCluster)
	h.m.P.FindCLI()
	// The pool runs pw itself, as it does in a Studio: no spawn hook.
	h.m.Pool.Close()
	h.m.Pool = remote.New(remote.Options{IndexBase: h.m.IndexBase, Getenv: func(k string) string { return h.env[k] },
		PwCLI: h.m.P.CLI, GatewayBase: h.m.P.GatewayBase,
		SSHLocal: func([]string, time.Duration) remote.LocalResult { return remote.LocalResult{Code: 255} }})
	t.Cleanup(h.m.Pool.Close)
	h.m.Runners = &remote.Runners{Pool: h.m.Pool}
	h.m.eng = nil
	if b.gufi {
		h.m.GufiBin = fakeBundle(t, gufi)
	} else {
		h.m.GufiBin = standInBundle(t)
	}
	h.auth = true
	h.m.OwnerKey = func(owner, _ string) (string, bool) {
		if a := b.cfg.Account(owner); a != nil {
			return a.Key, true
		}
		return "", false
	}
	return b
}

func (b *platformBed) save() {
	b.cfgPath = filepath.Join(b.dir, "platform.json")
	if err := b.cfg.Save(b.cfgPath); err != nil {
		b.t.Fatal(err)
	}
}

// clusterGufi is where GUFI is on the cluster, as a person names it when
// connecting an index (this machine's), "" where there is none.
func (b *platformBed) clusterGufi() string {
	if !b.gufi {
		return ""
	}
	return gufiBinDir()
}

// standInBundle is a GUFI bundle where GUFI is not installed: tools that
// answer -h, so the bundle is copied and a build starts, and say they are
// not GUFI for anything else.
func standInBundle(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "gufi")
	for _, tool := range []string{"gufi_query", "gufi_dir2index", "gufi_sqlite3"} {
		exe(t, filepath.Join(d, "bin", tool), "#!/bin/sh\n[ \"$1\" = -h ] && exit 0\necho 'GUFI is not installed where these tests run' >&2\nexit 3\n")
	}
	write(t, filepath.Join(d, "manifest.json"), `{"gufi":{"version":"stand-in"}}`)
	write(t, filepath.Join(d, "licenses", "LICENSE.txt"), "license")
	return filepath.Join(d, "bin")
}

// as makes the next requests the person's (nil: signed out).
func (b *platformBed) as(name string) {
	if name == "" {
		b.user = nil
		return
	}
	b.user = &auth.User{ID: name, Username: name}
}

// sessionsBy is the pw calls made with name's key.
func (b *platformBed) sessionsBy(name string) []pwstand.Entry {
	var out []pwstand.Entry
	for _, e := range pwstand.ReadLog(b.cfg.Log) {
		if e.Key == name && strings.HasPrefix(e.Args, "ssh") {
			out = append(out, e)
		}
	}
	return out
}

// noLeak fails when a reply carries another person's marker.
func noLeak(t *testing.T, who string, a answer, what string) {
	t.Helper()
	body, _ := json.Marshal(a.Body)
	for name, secret := range secretOf {
		if name != who && strings.Contains(strings.ToLower(string(body)), strings.ToLower(secret)) {
			t.Errorf("%s, %s: the reply holds %s's %s: %s", who, what, name, secret, body)
		}
	}
}

// notShared is what a person the cluster is not shared with is told.
const notShared = "team-cluster is the cluster this Studio runs on, and it belongs to olivia on ACTIVATE. It is not shared with your ACTIVATE account, so the Studio cannot open a session there as you. Ask olivia to share team-cluster with you on ACTIVATE, then try again."

// The matrix: each person, by each name, through each step of Add a library.
func TestAddALibraryAsEachPersonByEachName(t *testing.T) {
	for _, name := range []string{homeShort, homeCluster} {
		for _, who := range []string{"olivia", "bob", "eve", ""} {
			label := who
			if label == "" {
				label = "signed-out"
			}
			t.Run(label+"/"+strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
				b := newPlatformBed(t)
				b.as(who)
				addFlow(t, b, who, name)
			})
		}
	}
}

func addFlow(t *testing.T, b *platformBed, who, name string) {
	steps := []struct {
		what string
		do   func() answer
	}{
		{"check", func() answer {
			return b.post("/api/user-libraries/space/test", map[string]any{"cluster": name, "sourceRoot": "~/work"})
		}},
		{"folders", func() answer {
			return b.do(http.MethodGet, "/api/user-libraries/folders?cluster="+url.QueryEscape(name)+"&path=~", nil)
		}},
		{"count", func() answer {
			return b.post("/api/user-libraries/space/count", map[string]any{"cluster": name, "sourceRoot": "~/work"})
		}},
		{"connect check", func() answer {
			return b.post("/api/user-libraries/pw/test", map[string]any{"cluster": name, "indexRoot": "~/idx/work", "sourceRoot": "~/work", "gufiBin": b.clusterGufi()})
		}},
	}
	switch who {
	case "olivia", "bob":
		for _, s := range steps {
			a := s.do()
			noLeak(t, who, a, s.what)
			if a.Status != 200 {
				t.Fatalf("%s: %d %v", s.what, a.Status, a.Body)
			}
			switch s.what {
			case "check":
				if a.Body["ok"] != true {
					t.Fatalf("check: %v", a.Body)
				}
			case "folders":
				body, _ := json.Marshal(a.Body)
				if !strings.Contains(string(body), `"work"`) {
					t.Errorf("folders: no work folder in %s", body)
				}
			case "connect check":
				eq(t, stepOK(a, "ssh"), true, "connect check: the session opened")
				if b.gufi && a.Body["ok"] != true {
					t.Errorf("connect check: %v", a.Body)
				}
			}
		}
		// Every session ran as the person, on the Studio's cluster by its
		// full name, in their own home.
		got := b.sessionsBy(who)
		if len(got) == 0 {
			t.Fatal("no session")
		}
		for _, e := range got {
			if e.Said != "" || e.As != who || e.Site != homeCluster || e.Home != filepath.Join(b.homes, who) {
				t.Errorf("session %+v: want %s on %s", e, who, homeCluster)
			}
		}
		buildAndRemove(t, b, who, name)
	case "eve":
		for _, s := range steps {
			a := s.do()
			noLeak(t, who, a, s.what)
			msg, _ := a.Body["error"].(string)
			if s.what == "check" || s.what == "connect check" {
				if a.Body["ok"] == true {
					t.Fatalf("%s: passed for eve: %v", s.what, a.Body)
				}
				if msg == "" {
					msg = firstFailed(a)
				}
			}
			eq(t, msg, notShared, s.what)
		}
		a := b.post("/api/user-libraries/space", map[string]any{"cluster": name, "sourceRoot": "~/work", "create": true, "depth": "names"})
		eq(t, a.Body["error"], notShared, "build")
		if libs := b.listing()["libraries"].([]any); len(libs) != 0 {
			t.Errorf("eve has libraries: %v", libs)
		}
		for _, e := range b.sessionsBy(who) {
			if e.As != "" {
				t.Errorf("a session ran for eve: %+v", e)
			}
		}
	case "":
		for _, s := range steps {
			a := s.do()
			noLeak(t, who, a, s.what)
			if a.Status != 401 && a.Status != 403 {
				t.Errorf("%s signed out: %d %v", s.what, a.Status, a.Body)
			}
		}
		if n := len(pwstand.ReadLog(b.cfg.Log)); n != 0 {
			t.Errorf("signed out, pw ran %d times", n)
		}
	}
}

func stepOK(a answer, name string) any {
	steps, _ := a.Body["steps"].([]any)
	for _, s := range steps {
		if m := s.(map[string]any); m["name"] == name {
			return m["ok"]
		}
	}
	return nil
}

// buildAndRemove makes the library, connects the index the person built
// there before, checks both again, and removes both.
func buildAndRemove(t *testing.T, b *platformBed, who, name string) {
	t.Helper()
	made := b.post("/api/user-libraries/space", map[string]any{"cluster": name, "sourceRoot": "~/work", "create": true, "depth": "names"})
	noLeak(t, who, made, "build")
	if !b.gufi {
		// No GUFI here: the Studio's GUFI was copied into the person's own
		// home over their session, and the build stops at it.
		eq(t, made.Status, 400, "build without GUFI")
		match(t, made.Body["error"], `gufi_query in `+regexp.QuoteMeta(filepath.Join(b.homes, who, ".activate-studio", "gufi"))+`/\w+/bin did not run: GUFI is not installed`, "build without GUFI")
		return
	}
	if made.Status != 200 || made.Body["site"] != homeCluster {
		t.Fatalf("build: %d %v", made.Status, made.Body)
	}
	id := made.Body["id"].(string)
	l := b.waitFor(id)
	{
		eq(t, l["state"], "ready", "built")
		eq(t, l["sourceRoot"], filepath.Join(b.homes, who, "work"), "the person's own folder")
		again := b.post("/api/user-libraries/"+id+"/refresh", map[string]any{})
		eq(t, again.Status, 200, "Check again")
		eq(t, b.waitFor(id)["state"], "ready", "built again")
		conn := b.post("/api/user-libraries/pw", map[string]any{"cluster": name, "indexRoot": "~/idx/work", "gufiBin": b.clusterGufi(), "label": "Index of " + who})
		noLeak(t, who, conn, "connect")
		if conn.Status != 200 {
			t.Fatalf("connect: %v", conn.Body)
		}
		eq(t, conn.Body["indexRoot"], filepath.Join(b.homes, who, "idx", "work"), "the person's own index")
		cid := conn.Body["id"].(string)
		eq(t, b.post("/api/user-libraries/"+cid+"/refresh", map[string]any{}).Status, 200, "Check again, connected")
		eq(t, b.do(http.MethodDelete, "/api/user-libraries/"+cid, nil).Body["ok"], true, "remove the connected index")
	}
	eq(t, b.do(http.MethodDelete, "/api/user-libraries/"+id, nil).Body["ok"], true, "remove")
	if libs := b.listing()["libraries"].([]any); len(libs) != 0 {
		t.Errorf("left after Remove: %v", libs)
	}
	for _, e := range b.sessionsBy(who) {
		if e.As != who || e.Site != homeCluster {
			t.Errorf("session %+v", e)
		}
	}
}

// ---- login shells ----

// loginShell is a login on the cluster and the rc file it reads, written
// noisy: it prints to standard output before anything the Studio sends.
type loginShell struct {
	name, shell, rc, noise string
}

var loginShells = []loginShell{
	{"bash", "bash", "", ""},
	{"sh", "sh", "", ""},
	{"dash", "dash", "", ""},
	{"zsh", "zsh", "", ""},
	{"csh", "csh", "", ""},
	{"tcsh", "tcsh", "", ""},
	// bash reads ~/.bashrc when sshd starts it (SSH_CLIENT is set).
	{"bash, noisy rc", "bash", ".bashrc", "echo 'Welcome to the cluster'\n"},
	{"tcsh, noisy rc", "tcsh", ".tcshrc", "echo 'Welcome to the cluster'\n"},
	{"zsh, noisy rc", "zsh", ".zshenv", "echo 'Welcome to the cluster'\n"},
	{"csh, noisy rc", "csh", ".cshrc", "echo 'Welcome to the cluster'\n"},
}

// shellPath is the shell's path here; "" when it is not installed. CI
// installs them all (STUDIO_TEST_SHELLS=all), and then none may be missing.
func shellPath(t *testing.T, name string) string { return testshells.Path(t, name) }

// bob, who the cluster is shared with, adds a library with each login
// shell: the session opens, the folder is checked, listed and counted, and
// the library is made and removed.
func TestAddALibraryWithEachLoginShell(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("unix shells")
	}
	for _, s := range loginShells {
		t.Run(s.name, func(t *testing.T) {
			p := shellPath(t, s.shell)
			if p == "" {
				t.Skipf("%s is not installed here", s.shell)
			}
			b := newPlatformBed(t)
			b.cfg.Account("bob").Shell = p
			b.save()
			if s.rc != "" {
				write(t, filepath.Join(b.homes, "bob", s.rc), s.noise)
			}
			b.as("bob")
			addFlow(t, b, "bob", homeShort)
		})
	}
}

// A login that runs nothing but gufi_query (a forced command): the check
// of a folder to index checks it as an index to connect instead, and says
// why; an index already there connects read only.
func TestAddALibraryWhereTheLoginRunsOnlyGufiQuery(t *testing.T) {
	b := newPlatformBed(t)
	b.cfg.Account("bob").Force = `case "$SSH_ORIGINAL_COMMAND" in gufi_query|"gufi_query "*) eval "$SSH_ORIGINAL_COMMAND" ;; *) echo "This account runs only gufi_query." >&2; exit 1 ;; esac`
	if b.gufi {
		b.cfg.Clusters[0].Path = gufiBinDir() + ":/usr/bin:/bin"
	}
	b.save()
	b.as("bob")
	r := b.post("/api/user-libraries/space/test", map[string]any{"cluster": homeShort, "sourceRoot": "~/work"})
	noLeak(t, "bob", r, "check")
	if r.Body["ok"] == true {
		t.Fatalf("check passed: %v", r.Body)
	}
	eq(t, r.Body["queryOnly"], true, "checked as an index")
	match(t, stepDetail(r, "ssh"), `runs only gufi_query, so a folder cannot be indexed there`, "check")
	got, _ := r.Body["error"].(string)
	if got == "" {
		got = firstFailed(r)
	}
	if b.gufi {
		match(t, got, `runs only gufi_query, so ~ cannot be read there`, "check")
	} else {
		match(t, got, `gufi_query did not run on .*give the directory that holds gufi_query`, "check")
	}
	if b.gufi {
		index := filepath.Join(b.homes, "bob", "idx", "work")
		c := b.post("/api/user-libraries/pw/test", map[string]any{"cluster": homeShort, "indexRoot": index})
		noLeak(t, "bob", c, "connect check")
		if c.Body["ok"] != true {
			t.Fatalf("connect check: %v", c.Body)
		}
		match(t, stepDetail(c, "ssh"), `runs only gufi_query`, "connect check")
		conn := b.post("/api/user-libraries/pw", map[string]any{"cluster": homeShort, "indexRoot": index, "label": "Index"})
		eq(t, conn.Status, 200, "connected")
		eq(t, b.do(http.MethodDelete, "/api/user-libraries/"+conn.Body["id"].(string), nil).Body["ok"], true, "removed")
	}
	for _, e := range b.sessionsBy("bob") {
		if e.As != "bob" || e.Site != homeCluster {
			t.Errorf("session %+v", e)
		}
	}
}
