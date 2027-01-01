package updates

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// deployed is a Linux payload as the ACTIVATE workflow lays it out: no
// window, no installer, no install-kind, on a hosted Studio that signs
// people in.
func deployed(t *testing.T, version string) *fixture {
	fx := newFixture(t, "linux", version, goLayout)
	for _, f := range []string{"bin", "install-kind"} {
		if err := os.RemoveAll(filepath.Join(fx.app, f)); err != nil {
			t.Fatal(err)
		}
	}
	fx.setenv("PW_PLATFORM_HOST", "platform.example.com")
	fx.u.o.AuthEnabled = true
	return fx
}

func callAs(fx *fixture, user *auth.User, method, path string) (int, string) {
	mux := http.NewServeMux()
	Routes(fx.u, mux, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	if user != nil {
		req = auth.WithUser(req, user)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

var (
	alice = &auth.User{ID: "user:alice", Username: "alice", Source: "proxy"}
	bob   = &auth.User{ID: "user:bob", Username: "bob", Source: "proxy"}
)

// administeredBy has the Studio administered by the people named, as
// mainlib.AdminRequest does for the real one.
func (fx *fixture) administeredBy(names ...string) {
	fx.u.o.Administers = func(r *http.Request) bool {
		u := auth.UserOf(r)
		return u != nil && slices.Contains(names, u.Username)
	}
}

// inLoop runs the server under a run loop of the kind given ("" for the
// payload's own or a workflow's, "window" for the desktop window's).
func (fx *fixture) inLoop(kind string) {
	fx.u.o.Getppid = func() int { return 4242 }
	fx.setenv("STUDIO_RUN_LOOP", strings.TrimSpace("4242 "+kind))
}

// readOnly makes the folder holding the app one this account cannot write.
func (fx *fixture) readOnly(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := filepath.Dir(fx.app)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

// What a hosted Studio can do comes from how it runs.
func TestHostedMode(t *testing.T) {
	for _, c := range []struct {
		name       string
		set        func(t *testing.T, fx *fixture)
		mode       string
		deployment bool
		reason     string // a part of it, where mode is hosted
	}{
		{"no run loop", func(t *testing.T, fx *fixture) {}, "hosted", false, "without its run loop"},
		{"no run loop, launched by an older workflow", func(t *testing.T, fx *fixture) {
			write(t, filepath.Join(filepath.Dir(fx.app), ".bundle"), "github:linux:abc\n", 0o644)
		}, "hosted", false, "older copy of its workflow"},
		{"a run loop", func(t *testing.T, fx *fixture) { fx.inLoop("") }, "app", true, ""},
		{"a run loop, launched by the workflow", func(t *testing.T, fx *fixture) {
			write(t, filepath.Join(filepath.Dir(fx.app), ".bundle"), "bundle:studio.tar.gz\n", 0o644)
			fx.inLoop("")
		}, "app", true, ""},
		{"another Studio's run loop", func(t *testing.T, fx *fixture) {
			fx.inLoop("")
			fx.u.o.Getppid = func() int { return 1 }
		}, "hosted", false, "without its run loop"},
		{"a run loop that says no process id", func(t *testing.T, fx *fixture) {
			fx.inLoop("")
			fx.setenv("STUDIO_RUN_LOOP", "1x")
		}, "hosted", false, "without its run loop"},
		{"STUDIO_HOSTED_UPDATES, from a workflow before STUDIO_RUN_LOOP", func(t *testing.T, fx *fixture) {
			fx.setenv("STUDIO_HOSTED_UPDATES", "1")
		}, "app", true, ""},
		{"the desktop window, on the platform", func(t *testing.T, fx *fixture) { fx.inLoop("window") }, "app", false, ""},
		{"a run loop, the folder not writable", func(t *testing.T, fx *fixture) {
			fx.inLoop("")
			fx.readOnly(t)
		}, "hosted", false, "cannot write to"},
		{"a run loop, from a package", func(t *testing.T, fx *fixture) {
			fx.inLoop("")
			write(t, filepath.Join(fx.app, "install-kind"), "rpm\n", 0o644)
		}, "hosted", false, "with dnf"},
		{"a container", func(t *testing.T, fx *fixture) { fx.u.o.Container = func() bool { return true } }, "hosted", false, "container image"},
		{"a clone", func(t *testing.T, fx *fixture) { fx.u.o.ProjectRoot = fx.root }, "hosted", false, "git pull && pnpm install && pnpm build"},
		{"sign-in off, on the platform", func(t *testing.T, fx *fixture) {
			fx.u.o.AuthEnabled = false
			fx.inLoop("")
		}, "app", true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := deployed(t, "v1.188")
			c.set(t, fx)
			if m, d := fx.u.Mode(), fx.u.Status().Deployment; m != c.mode || d != c.deployment {
				t.Fatalf("mode %s deployment %v, want %s %v", m, d, c.mode, c.deployment)
			}
			got := deref(fx.u.Status().Reason)
			if c.reason == "" && got != "" || !strings.Contains(got, c.reason) {
				t.Fatalf("reason %q, want %q", got, c.reason)
			}
			if c.mode == "hosted" && (strings.Count(got, ". ") != 0 || !strings.HasSuffix(got, ".")) {
				t.Fatalf("not one sentence: %q", got)
			}
		})
	}
}

// The macOS app with sign-in on is under its launcher's loop.
func TestHostedMacApp(t *testing.T) {
	fx := newFixture(t, "macos", "v1.188", goLayout)
	fx.u.o.AuthEnabled = true
	if m := fx.u.Mode(); m != "app" || fx.u.deployment() {
		t.Fatalf("%s %v", m, fx.u.deployment())
	}
	fx.readOnly(t)
	if m, why := fx.u.Mode(), deref(fx.u.Status().Reason); m != "hosted" || !strings.Contains(why, "~/Applications") {
		t.Fatalf("%s %s", m, why)
	}
}

// A hosted Studio that cannot install shows its administrators the version
// running, the newest one and why, and refuses the rest with the same words.
func TestHostedShowsTheNewestAndWhy(t *testing.T) {
	fx := deployed(t, "v1.188")
	fx.administeredBy("alice")
	fx.feed.set(fx.rel("v1.190", goLayout, relOpts{}))
	fx.u.Start()
	if code, body := callAs(fx, alice, "GET", "/api/updates"); code != 200 || !strings.Contains(body, `"state":"checking"`) {
		t.Fatalf("an administrator's page starts the check: %d %s", code, body)
	}
	s := fx.settle()
	if s.Mode != "hosted" || s.Current.Version != "v1.188" || s.Latest == nil || s.Latest.Version != "v1.190" || !s.Available || s.CanInstall {
		t.Fatalf("%+v", s)
	}
	for _, p := range []string{"install", "rollback", "inspect"} {
		if code, body := callAs(fx, alice, "POST", "/api/updates/"+p); code != 409 || !strings.Contains(body, "without its run loop") {
			t.Fatalf("%s: %d %s", p, code, body)
		}
	}
	if code, _ := callAs(fx, alice, "POST", "/api/updates/check"); code != 200 {
		t.Fatal("check")
	}
	if v := fx.versionIn(fx.app); v != "v1.188" {
		t.Fatalf("in place: %s", v)
	}
}

// Nothing is checked for a hosted Studio that cannot install unless an
// administrator looks.
func TestHostedChecksOnlyWhenAsked(t *testing.T) {
	fx := deployed(t, "v1.188")
	fx.administeredBy("alice")
	fx.feed.set(fx.rel("v1.190", goLayout, relOpts{}))
	fx.u.o.Timings.FirstCheck = 0
	fx.u.Start()
	fx.u.bg.Wait()
	if code, body := callAs(fx, bob, "GET", "/api/updates"); code != 200 || strings.Contains(body, "v1.190") || strings.Contains(body, "checking") {
		t.Fatalf("someone else's page: %d %s", code, body)
	}
	if !fx.u.lastTry.IsZero() {
		t.Fatal("it checked on its own")
	}
}

func TestWhoMayUpdate(t *testing.T) {
	fx := deployed(t, "v1.188")
	fx.inLoop("")
	fx.administeredBy("alice")
	fx.setenv("PW_USER", "alice")
	fx.setenv("STUDIO_UPDATE_OWNERS", "user:Dana.Smith, carol")
	for _, c := range []struct {
		user *auth.User
		may  bool
	}{
		{alice, true}, // who administers the Studio
		{&auth.User{ID: "dana.smith", Username: "dana.smith"}, true}, // named, in another case
		{&auth.User{ID: "x", Username: "carol"}, true},
		{&auth.User{ID: "user:carol", Username: "Carol C"}, true}, // by the id, as the platform writes it
		{bob, false},
		{nil, false},
	} {
		code, body := callAs(fx, c.user, "GET", "/api/updates")
		if code != 200 || strings.Contains(body, `"adminsOnly":true`) == c.may {
			t.Fatalf("%+v: %d %s", c.user, code, body)
		}
		if c.may {
			continue
		}
		if !strings.Contains(body, `"version":"v1.188"`) || !strings.Contains(body, "administrators install updates") {
			t.Fatalf("%+v is told neither the version nor who may: %s", c.user, body)
		}
		for _, p := range []string{"check", "install", "inspect", "rollback"} {
			if code, body := callAs(fx, c.user, "POST", "/api/updates/"+p); code != 403 || !strings.Contains(body, "administrators install updates") {
				t.Fatalf("%s as %+v: %d %s", p, c.user, code, body)
			}
		}
	}
	// Without sign-in the Studio is one person's.
	fx.u.o.AuthEnabled = false
	if code, body := callAs(fx, nil, "GET", "/api/updates"); code != 200 || strings.Contains(body, "adminsOnly") {
		t.Fatalf("without sign-in: %d %s", code, body)
	}
}

func TestWhoMayUpdateSaysWho(t *testing.T) {
	fx := deployed(t, "v1.188")
	said := func(user *auth.User) string {
		_, body := callAs(fx, user, "GET", "/api/updates")
		return body
	}
	if b := said(bob); !strings.Contains(b, "This Studio names no administrator") || !strings.Contains(b, "STUDIO_ADMINS") {
		t.Fatal(b)
	}
	fx.setenv("STUDIO_ADMINS", "cy@example.com")
	if b := said(bob); !strings.Contains(b, "Only this Studio's administrators install updates; you are signed in as bob.") {
		t.Fatal(b)
	}
	fx.setenv("PW_USER", "alice")
	if b := said(bob); !strings.Contains(b, "Only alice, who runs this Studio, and its other administrators install updates; you are signed in as bob.") {
		t.Fatal(b)
	}
	// A visitor learns no names.
	if b := said(nil); strings.Contains(b, "alice") || !strings.Contains(b, "you are not signed in") {
		t.Fatal(b)
	}
}

// The people who change the Studio's settings are those who may update it,
// through the app's own wiring; one impersonated at the platform arrives as
// themselves (the session proxy's sub is user:<name>) and matches.
func TestAdministratorsOfTheAppMayUpdate(t *testing.T) {
	env := map[string]string{"PW_USER": "alice", "STUDIO_ADMINS": "cy"}
	old := mainlib.Getenv
	mainlib.Getenv = func(k string) string { return env[k] }
	t.Cleanup(func() { mainlib.Getenv = old })
	a := newTestApp(t, t.TempDir())
	a.Cfg.Auth.JWKSURL = "https://platform.example.com/keys"
	if !a.Cfg.AuthEnabled() {
		t.Fatal("sign-in is off")
	}
	u := Register(http.NewServeMux(), a)
	t.Cleanup(u.wait)
	for name, may := range map[string]bool{"alice": true, "cy": true, "bob": false} {
		r := httptest.NewRequest("GET", "/api/updates", nil)
		r = auth.WithUser(r, &auth.User{ID: "user:" + name, Username: name, Source: "proxy"})
		if got := u.MayUpdate(r); got != may {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestDeploymentInstallsWithoutWindow(t *testing.T) {
	fx := deployed(t, "v1.188")
	fx.inLoop("")
	fx.administeredBy("alice")
	// One that replaces the whole desktop app restarts a deployment's
	// server all the same.
	fx.feed.set(fx.rel("v1.190", goLayout, relOpts{manifest: map[string]any{"requiresRelaunch": true}}))
	fx.u.Check()
	s := fx.u.Status()
	if !s.Available || !s.CanInstall || !s.Deployment || s.Reopen {
		t.Fatalf("status %+v %v", s, deref(s.Reason))
	}
	if code, body := callAs(fx, alice, "POST", "/api/updates/install"); code != 200 {
		t.Fatalf("install: %d %s", code, body)
	}
	s = fx.settle()
	if s.State != "restarting" || len(fx.restarts) != 1 || fx.restarts[0] != 76 {
		t.Fatalf("%s %v %v", s.State, deref(s.Error), fx.restarts)
	}
	if v := fx.versionIn(fx.app); v != "v1.190" {
		t.Fatalf("in place: %s", v)
	}
	for _, f := range windowFiles {
		if exists(filepath.Join(fx.app, f)) {
			t.Fatalf("%s left in the payload", f)
		}
	}
	if !exists(filepath.Join(fx.app, "studio-run.sh")) || !exists(filepath.Join(fx.app, "app", "bin", "studio-server")) {
		t.Fatal("the server or the run loop went")
	}
	if exists(filepath.Join(fx.data, "updates", "reopen")) || exists(filepath.Join(fx.data, "updates", "relaunch.json")) {
		t.Fatal("a deployment has no window to reopen")
	}
	if !exists(filepath.Join(fx.data, "updates", "pending.json")) || fx.versionIn(fx.u.beside("previous")) != "v1.188" {
		t.Fatal("the first starts are not marked, or the previous copy is not kept")
	}
}

// A Studio under the payload's own run loop, from a whole payload: the
// files it has are kept, and the window's come with the update.
func TestDeploymentKeepsTheFilesItHas(t *testing.T) {
	running, next := t.TempDir(), t.TempDir()
	for _, f := range windowFiles {
		write(t, filepath.Join(next, f), "x", 0o644)
	}
	write(t, filepath.Join(running, "share"), "x", 0o644)
	if err := withoutWindow(next, running); err != nil {
		t.Fatal(err)
	}
	for _, f := range windowFiles {
		if got := exists(filepath.Join(next, f)); got != (f == "share") {
			t.Errorf("%s: %v", f, got)
		}
	}
}
