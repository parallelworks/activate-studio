package pikoinstall

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testModule(t *testing.T, env map[string]string) *Module {
	t.Helper()
	home := t.TempDir()
	env["PATH"] = "/usr/bin:/bin"
	if _, ok := env["SHELL"]; !ok {
		env["SHELL"] = "/bin/zsh"
	}
	m := &Module{Home: home, Getenv: func(k string) string { return env[k] }, progress: Progress{Phase: "idle"}}
	m.Shown = func(*http.Request) bool { return true }
	m.FindPW = func() string {
		if p := filepath.Join(m.Dir(), "pw"); fileExists(p) {
			return p
		}
		return ""
	}
	m.Connected = func(*http.Request) bool { return false }
	// No test reads the login shell of the person running it.
	m.LoginPath = func() string { return "" }
	return m
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// installing is a module on s, and a mux serving its routes.
func installing(t *testing.T, s *stand) (*Module, *http.ServeMux) {
	t.Helper()
	return installingWith(t, s, nil)
}

// installingWith is installing with more of the environment.
func installingWith(t *testing.T, s *stand, env map[string]string) (*Module, *http.ServeMux) {
	t.Helper()
	s.trust(t)
	all := map[string]string{"STUDIO_PIKO_SETUP": "on"}
	for k, v := range env {
		all[k] = v
	}
	m := testModule(t, all)
	m.sourceFor = func() (*Source, error) { return s.src, nil }
	mux := http.NewServeMux()
	m.Routes(mux)
	return m, mux
}

func call(mux *http.ServeMux, method, path, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

// wait is the install's last progress, once it ends.
func wait(t *testing.T, m *Module) Progress {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if p := m.Progress(); p.Phase == PhaseDone || p.Phase == PhaseFailed {
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the install did not end: %+v", m.Progress())
	return Progress{}
}

func TestOfferStates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	r := httptest.NewRequest("GET", "/api/piko/offer", nil)
	off := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "off"})
	if s := off.State(r).State; s != StateHidden {
		t.Errorf("turned off by an administrator: %s", s)
	}
	// On by default.
	if s := testModule(t, map[string]string{}).State(r).State; s != StateMissing {
		t.Errorf("by default: %s", s)
	}
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	o := m.State(r)
	if o.State != StateMissing || o.Path == nil || o.Path.OnPath || o.ByHand == nil || o.Install != nil {
		t.Errorf("no pw: %+v", o)
	}
	if o.ByHand.Command != "curl -fsSL https://activate.parallel.works/cli/install.sh | bash" {
		t.Errorf("by hand: %q", o.ByHand.Command)
	}
	stopped := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on", "STUDIO_PIKO_OFFER": "off"})
	if s := stopped.State(r).State; s != StateHidden {
		t.Errorf("turned off by an administrator: %s", s)
	}
	m.Shown = func(*http.Request) bool { return false }
	if s := m.State(r).State; s != StateHidden {
		t.Errorf("not shown (shared, AI off, Studio-only chats): %s", s)
	}
	m.Shown = func(*http.Request) bool { return true }
	os.MkdirAll(m.Dir(), 0o755)
	os.WriteFile(filepath.Join(m.Dir(), "pw"), []byte("#!/bin/sh\necho pw version v8.2.1\n"), 0o755)
	if o := m.State(r); o.State != StateNoModel || o.Installed == nil || o.Reason == "" {
		t.Errorf("an older pw: %+v", o)
	}
	os.WriteFile(filepath.Join(m.Dir(), "pw"), []byte("#!/bin/sh\necho pw version v8.3.0 \n"), 0o755)
	os.Chtimes(filepath.Join(m.Dir(), "pw"), time.Now(), time.Now().Add(time.Second))
	if o := m.State(r); o.State != StateNoModel || o.Installed.Version != "v8.3.0" || o.Reason != "" {
		t.Errorf("pw v8.3.0, no sign-in: %+v", o)
	}
	m.Connected = func(*http.Request) bool { return true }
	if o := m.State(r); o.State != StateReady {
		t.Errorf("signed in as today: %+v", o)
	}
}

// On Windows only an ACTIVATE sign-in lets piko answer for now, through
// the pw the Studio runs: the offer says so, and offers no install, PATH
// line, login shell's pw or endpoint. A pw.exe the Studio runs by name (on
// its PATH) or has chosen leads to the sign-in; one in the platform's
// documented folder that it does not run is named, to choose, and is not
// run.
func TestOfferOnWindows(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/piko/offer", nil)
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	m.GOOS = "windows"
	shell := t.TempDir()
	os.WriteFile(filepath.Join(shell, "pw"), []byte("#!/bin/sh\necho pw version v8.3.0\n"), 0o755)
	m.LoginPath = func() string { return shell }
	m.Choose = func(string) error { t.Error("a pw chosen for the person on Windows"); return nil }
	m.StudioEndpoint = func() *StudioEndpoint { return &StudioEndpoint{URL: "https://llm.northwind.example/v1"} }
	m.sourceFor = func() (*Source, error) { t.Error("the platform asked on Windows"); return nil, os.ErrNotExist }
	o := m.State(r)
	if o.State != StateMissing || !o.ActivateOnly || o.Path != nil || o.ByHand != nil || o.Endpoint != nil || o.Reason != "" || !m.Offered(r) {
		t.Errorf("no pw: %+v", o)
	}
	// The dialog's read, after a click, gives the command to install pw
	// yourself from the platform's signed list, and no Install; Install asks
	// the platform nothing.
	s := newStand(t, []byte("pw.exe"))
	s.trust(t)
	b := Binary{SHA256: digest([]byte("pw.exe")), Size: 6}
	s.man.Binaries = map[string]Binary{"pw-windows-amd64.exe": b, "pw-windows-arm64.exe": b}
	m.sourceFor = func() (*Source, error) { return s.src, nil }
	if m.withRelease(r.Context(), &o, true) != nil || o.Install != nil || o.Reason != "" || o.ByHand == nil ||
		!strings.Contains(o.ByHand.Command, `-Uri "https://activate.parallel.works/cli/pw-windows-$arch.exe"`) || !strings.Contains(o.ByHand.Command, b.SHA256) {
		t.Errorf("the dialog's read: %+v %+v", o, o.ByHand)
	}
	if o.ByHand.Official {
		t.Errorf("v8.4.0 given the platform's installer: %+v", o.ByHand)
	}
	o = m.State(r)
	delete(s.man.Binaries, "pw-windows-arm64.exe")
	if m.withRelease(r.Context(), &o, true); o.ByHand != nil || !strings.Contains(o.Reason, "pw-windows-arm64.exe") {
		t.Errorf("no arm64 file: %+v", o)
	}
	// From v8.6.0 it is the platform's own installer for Windows.
	o = m.State(r)
	s.man.ReleaseVersion = "v8.6.0"
	if m.withRelease(r.Context(), &o, true); o.Reason != "" || o.ByHand == nil || !o.ByHand.Official ||
		o.ByHand.Command != "irm https://activate.parallel.works/cli/install.ps1 | iex" {
		t.Errorf("v8.6.0: %+v %+v", o, o.ByHand)
	}
	m.sourceFor = func() (*Source, error) {
		t.Error("the platform asked by Install on Windows")
		return nil, os.ErrNotExist
	}
	if err := m.Start(r, false); err == nil || err.Error() != "Installing piko from the Studio is not on Windows yet." || m.Progress().Phase != "idle" {
		t.Errorf("Install: %v %+v", err, m.Progress())
	}
	// In the documented folder, not on the Studio's PATH: named, not run.
	documented := filepath.Join(t.TempDir(), "pw.exe")
	os.WriteFile(documented, []byte("#!/bin/sh\ntouch "+documented+".ran\necho pw version v8.3.0\n"), 0o755)
	m.WindowsPW = func() (string, bool) { return documented, false }
	if o := m.State(r); o.State != StateNoModel || !o.ActivateOnly || !o.NotUsed || o.Installed == nil || o.Installed.Path != documented || !m.Offered(r) {
		t.Errorf("pw.exe not run by the Studio: %+v", o)
	}
	if fileExists(documented + ".ran") {
		t.Error("a pw.exe the Studio does not use was run")
	}
	// On the Studio's PATH, which it runs by name. Windows cannot run this
	// stand-in, a shell script: there TestRealDaemonNoSignIn runs a real
	// pw.exe --version.
	m.WindowsPW = func() (string, bool) { return documented, true }
	want := "v8.3.0"
	if runtime.GOOS == "windows" {
		want = ""
	}
	if o := m.State(r); o.State != StateNoModel || !o.ActivateOnly || o.NotUsed || o.Endpoint != nil || o.Installed.Version != want {
		t.Errorf("pw.exe on the PATH, no sign-in: %+v", o)
	}
	// Nor is pw updated or removed from the Studio there.
	if err := m.StartUpdate(r, true); err == nil || err.Error() != "Updating pw from the Studio is not on Windows yet." {
		t.Errorf("update: %v", err)
	}
	o = m.State(r)
	if m.withUpdate(r.Context(), &o, true); o.Update != nil {
		t.Errorf("an update offered: %+v", o.Update)
	}
	if _, err := m.RemovePW(r, true); err == nil {
		t.Error("a pw.exe the Studio did not install was removed")
	}
	m.Connected = func(*http.Request) bool { return true }
	if o := m.State(r); o.State != StateReady || o.SignIn != "pw" {
		t.Errorf("signed in: %+v", o)
	}
	m.GOOS = "linux"
	m.Connected = func(*http.Request) bool { return false }
	os.MkdirAll(m.Dir(), 0o755)
	os.WriteFile(filepath.Join(m.Dir(), "pw"), []byte("#!/bin/sh\necho pw version v8.3.0\n"), 0o755)
	if o := m.State(r); o.ActivateOnly || o.State != StateEndpoint {
		t.Errorf("elsewhere: %+v", o)
	}
}

// Only https addresses are taken for a stand-in platform.
func TestStandInPlatformIsHTTPSOnly(t *testing.T) {
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on", "STUDIO_PIKO_PLATFORM_URL": "http://127.0.0.1:9"})
	if _, err := m.source(); err == nil {
		t.Error("an http platform was taken")
	}
	if h := m.Host(); h != DefaultPlatform {
		t.Errorf("host %q", h)
	}
}

// A page of another site can neither start an install nor make the Studio
// ask the platform; and nothing starts without "install": true.
func TestInstallIsAskedByThisStudioAlone(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("pw"))
	m, mux := installing(t, s)
	for _, h := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"}, {"Origin", "https://other.example"}} {
		if w := call(mux, "POST", "/api/piko/install", `{"install":true}`, h...); w.Code != http.StatusForbidden {
			t.Errorf("POST from %v: %d", h, w.Code)
		}
		if w := call(mux, "GET", "/api/piko/offer?install=1", "", h...); w.Code != http.StatusForbidden {
			t.Errorf("?install=1 from %v: %d", h, w.Code)
		}
		if w := call(mux, "POST", "/api/piko/install/stop", "", h...); w.Code != http.StatusForbidden {
			t.Errorf("stop from %v: %d", h, w.Code)
		}
	}
	for _, body := range []string{`{}`, `{"install":false,"addPath":true}`, `not json`} {
		if w := call(mux, "POST", "/api/piko/install", body, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if s.binHits.Load() != 0 || m.Progress().Phase != "idle" {
		t.Fatalf("something started: %d downloads, %+v", s.binHits.Load(), m.Progress())
	}
	if w := call(mux, "POST", "/api/piko/install", `{"install":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusAccepted {
		t.Fatalf("from the Studio: %d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Errorf("%+v", p)
	}
}

// Two presses at once start one install; the second is told so.
func TestTwoInstallsAtOnce(t *testing.T) {
	skipWindows(t)
	file := make([]byte, 3<<20)
	s := newStand(t, file)
	release := make(chan struct{})
	inner := s.serve
	s.serve = func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			<-release
		}
		inner(w, r)
	}
	m, mux := installing(t, s)
	if w := call(mux, "POST", "/api/piko/install", `{"install":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := call(mux, "POST", "/api/piko/install", `{"install":true}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "being installed already") {
		t.Errorf("the second press: %d %s", w.Code, w.Body)
	}
	close(release)
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("the install ended %+v", p)
	}
	r := httptest.NewRequest("GET", "/", nil)
	if s := m.State(r).State; s != StateNoModel {
		t.Errorf("after the install: %s", s)
	}
	if w := call(mux, "POST", "/api/piko/install", `{"install":true}`); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("an install over the first: %d", w.Code)
	}
}

// A release made after the dialog opened is the one installed, and the
// progress names it.
func TestInstallTakesTheReleaseOfThePress(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("pw v8.4.0"))
	s.release([]byte("pw v8.4.0"), "v8.4.0")
	m, mux := installing(t, s)
	if w := call(mux, "GET", "/api/piko/offer?install=1", ""); !strings.Contains(w.Body.String(), `"version":"v8.4.0"`) {
		t.Fatalf("the dialog: %s", w.Body)
	}
	s.release([]byte("pw v8.5.0, the newer one"), "v8.5.0")
	call(mux, "POST", "/api/piko/install", `{"install":true}`)
	p := wait(t, m)
	if p.Phase != PhaseDone || p.Version != "v8.5.0" {
		t.Fatalf("%+v", p)
	}
	if b, _ := os.ReadFile(filepath.Join(m.Dir(), "pw")); string(b) != "pw v8.5.0, the newer one" {
		t.Errorf("installed %q", b)
	}
}

// A platform whose pw is older than Oldest is refused before any download.
func TestOlderReleaseIsRefused(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("old pw"))
	s.release([]byte("old pw"), "v8.2.0")
	m, mux := installing(t, s)
	w := call(mux, "GET", "/api/piko/offer?install=1", "")
	if !strings.Contains(w.Body.String(), "has pw v8.2.0, and piko in this Studio needs pw v8.3.0 or newer") || strings.Contains(w.Body.String(), `"install":`) {
		t.Errorf("the dialog: %s", w.Body)
	}
	if w := call(mux, "POST", "/api/piko/install", `{"install":true}`); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "v8.2.0") {
		t.Errorf("the press: %d %s", w.Code, w.Body)
	}
	if s.binHits.Load() != 0 || fileExists(m.Dir()) {
		t.Errorf("downloaded %d times; the folder is there: %v", s.binHits.Load(), fileExists(m.Dir()))
	}
}

// Cancel stops a download; a download that stalls ends by itself. Neither
// leaves anything, and the progress says which step it ended in.
func TestStopAndStall(t *testing.T) {
	skipWindows(t)
	old := StallAfter
	t.Cleanup(func() { StallAfter = old })
	file := bytes.Repeat([]byte("x"), 4<<20)
	for _, stall := range []bool{false, true} {
		s := newStand(t, file)
		block := make(chan struct{})
		s.serve = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "4194304")
			if r.Method == http.MethodHead {
				return
			}
			w.Write(file[:1<<20])
			w.(http.Flusher).Flush()
			select {
			case <-block:
			case <-r.Context().Done():
			}
		}
		StallAfter = time.Hour
		if stall {
			StallAfter = 300 * time.Millisecond
		}
		m, mux := installing(t, s)
		call(mux, "POST", "/api/piko/install", `{"install":true}`)
		for m.Progress().Done == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		if !stall {
			if w := call(mux, "POST", "/api/piko/install/stop", ""); w.Code != http.StatusAccepted {
				t.Errorf("stop: %d", w.Code)
			}
		}
		p := wait(t, m)
		close(block)
		want := "the install was stopped"
		if stall {
			want = "the download stalled: nothing arrived for a minute"
		}
		if p.Phase != PhaseFailed || p.Error != want || p.Step != PhaseDownload || !p.Clean {
			t.Errorf("stall %v: %+v", stall, p)
		}
		if names := left(t, m.Dir()); len(names) != 0 {
			t.Errorf("stall %v: left %v", stall, names)
		}
	}
}

// What did not happen as asked is said: another piko in the folder, and a
// PATH line that could not be added.
func TestDoneSaysWhatDidNotHappen(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("pw"))
	m, mux := installing(t, s)
	os.MkdirAll(m.Dir(), 0o755)
	os.WriteFile(filepath.Join(m.Dir(), "piko"), []byte("another piko"), 0o755)
	// Readable as a plain file when the offer is read, a folder by the time
	// the line goes in.
	rc := filepath.Join(m.Home, ".zshrc")
	os.WriteFile(rc, []byte("# theirs\n"), 0o644)
	inner := s.serve
	s.serve = func(w http.ResponseWriter, r *http.Request) {
		os.Remove(rc)
		os.Mkdir(rc, 0o755)
		inner(w, r)
	}
	call(mux, "POST", "/api/piko/install", `{"install":true,"addPath":true}`)
	p := wait(t, m)
	if p.Phase != PhaseDone || len(p.Notes) != 2 {
		t.Fatalf("%+v", p)
	}
	if p.Notes[0].Phase != PhaseInstall || !strings.Contains(p.Notes[0].Text, "pw piko") {
		t.Errorf("the piko note: %+v", p.Notes[0])
	}
	if p.Notes[1].Phase != PhasePath || p.Notes[1].Text != "The line was not added to ~/.zshrc: ~/.zshrc is not a plain file, so it was left as it is." || p.LoginFile != "" {
		t.Errorf("the PATH note: %+v", p.Notes[1])
	}
}

// Downloads a Studio was stopped in, more than a day old, go at the next
// install; a fresh one (another install now) stays.
func TestOldDownloadsAreSwept(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("pw"))
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, ".pw.download-1"), filepath.Join(dir, ".pw.download-2")
	os.WriteFile(old, []byte("x"), 0o600)
	os.WriteFile(fresh, []byte("x"), 0o600)
	os.Chtimes(old, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))
	if _, err := Install(t.Context(), s.src, s.man, dir, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
	if fileExists(old) || !fileExists(fresh) {
		t.Errorf("old there: %v, fresh there: %v", fileExists(old), fileExists(fresh))
	}
}

// A platform that never answers the download ends as a stall too.
func TestStallBeforeTheFirstByte(t *testing.T) {
	skipWindows(t)
	old := StallAfter
	t.Cleanup(func() { StallAfter = old })
	StallAfter = 200 * time.Millisecond
	s := newStand(t, []byte("pw"))
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	s.serve = func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			select {
			case <-done:
			case <-r.Context().Done():
			}
		}
	}
	m, mux := installing(t, s)
	call(mux, "POST", "/api/piko/install", `{"install":true}`)
	if p := wait(t, m); p.Error != "the download stalled: nothing arrived for a minute" || p.Step != PhaseDownload {
		t.Errorf("%+v", p)
	}
}

// answers is a transport that answers with f.
type answers func(*http.Request) (*http.Response, error)

func (f answers) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// endsWith is a body that ends, empty, once ctx is done.
type endsWith struct{ ctx context.Context }

func (b endsWith) Read([]byte) (int, error) { <-b.ctx.Done(); return 0, io.EOF }

// An answer that comes as the download is ended here (an empty 200, a
// refusal, or a body that ends then) is not what ended it: a stall says
// so, and so does a stop.
func TestAnAnswerAfterTheDownloadWasEnded(t *testing.T) {
	skipWindows(t)
	old := StallAfter
	t.Cleanup(func() { StallAfter = old })
	late := map[string]func(*http.Request) *http.Response{
		"an empty 200": func(r *http.Request) *http.Response {
			<-r.Context().Done()
			return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: http.NoBody}
		},
		"a refusal": func(r *http.Request) *http.Response {
			<-r.Context().Done()
			return &http.Response{StatusCode: 502, Status: "502 Bad Gateway", Header: http.Header{}, Body: http.NoBody}
		},
		"a body that ends": func(r *http.Request) *http.Response {
			return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(endsWith{r.Context()})}
		},
		"a gzip body that ends": func(r *http.Request) *http.Response {
			return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Encoding": {"gzip"}}, Body: io.NopCloser(endsWith{r.Context()})}
		},
	}
	for name, answer := range late {
		for want, stall := range map[string]time.Duration{
			"the download stalled: nothing arrived for a minute": 20 * time.Millisecond,
			"the install was stopped":                            time.Minute,
		} {
			t.Run(name+", "+want, func(t *testing.T) {
				StallAfter = stall
				s := newStand(t, []byte("pw"))
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				s.src.Client.Transport = answers(func(r *http.Request) (*http.Response, error) {
					if stall == time.Minute {
						time.AfterFunc(20*time.Millisecond, stop)
					}
					return answer(r), nil
				})
				dir := t.TempDir()
				if _, err := Install(ctx, s.src, s.man, dir, func(Progress) {}); err == nil || err.Error() != want {
					t.Errorf("says %v", err)
				}
				if es, _ := os.ReadDir(dir); len(es) != 0 {
					t.Errorf("left %v", es)
				}
			})
		}
	}
}

// A pw only a login shell finds (a line in ~/.profile) is used, and no
// second one is offered.
func TestPWOnTheLoginShellsPath(t *testing.T) {
	skipWindows(t)
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	tools := filepath.Join(m.Home, "tools", "bin")
	os.MkdirAll(tools, 0o755)
	os.WriteFile(filepath.Join(tools, "pw"), []byte("#!/bin/sh\necho pw version v8.3.0\n"), 0o755)
	asked := 0
	m.LoginPath = func() string { asked++; return "/usr/bin:" + tools + ":/bin" }
	chosen := ""
	m.Choose = func(p string) error { chosen = p; return nil }
	m.FindPW = func() string { return chosen }
	r := httptest.NewRequest("GET", "/api/piko/offer", nil)
	o := m.State(r)
	if o.State != StateNoModel || o.Installed == nil || o.Installed.Path != filepath.Join(tools, "pw") || chosen == "" {
		t.Errorf("%+v (chosen %q)", o, chosen)
	}
	m.State(r)
	if asked != 1 {
		t.Errorf("the login shell was asked %d times", asked)
	}
}

// The real login shell, where there is one: a folder its start file adds
// is on the PATH it reads.
func TestLoginShellPathReadsTheStartFile(t *testing.T) {
	skipWindows(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("echo hello from the profile\nexport PATH=\"$HOME/tools/bin:$PATH\"\n"), 0o644)
	t.Setenv("HOME", home)
	if p := LoginShellPath(bash, home); !strings.HasPrefix(p, filepath.Join(home, "tools", "bin")+":") {
		t.Errorf("%q", p)
	}
}

// After an install fails, the manifest it used is not kept: a platform put
// right is read again.
func TestFailedManifestIsNotKept(t *testing.T) {
	skipWindows(t)
	good := []byte("the right pw")
	s := newStand(t, good)
	m, mux := installing(t, s)
	right := s.man
	wrong := manifestFor([]byte("another pw!!"))
	s.man = &wrong
	call(mux, "GET", "/api/piko/offer?install=1", "")
	call(mux, "POST", "/api/piko/install", `{"install":true}`)
	if p := wait(t, m); p.Phase != PhaseFailed || !strings.Contains(p.Error, "does not match the digest") {
		t.Fatalf("%+v", p)
	}
	if m.release != nil {
		t.Error("the manifest that failed is kept")
	}
	s.man = right
	call(mux, "POST", "/api/piko/install", `{"install":true}`)
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Errorf("once the platform is right: %+v", p)
	}
}

// What a start file leaves running does not hold the Studio: the PATH is
// read when the shell ends, and a shell that does not end is ended alone
// at the limit.
func TestLoginShellPathDoesNotWaitForWhatItLeaves(t *testing.T) {
	skipWindows(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile := filepath.Join(home, ".bash_profile")
	os.WriteFile(profile, []byte("sleep 20 &\nexport PATH=\"$HOME/tools/bin:$PATH\"\n"), 0o644)
	start := time.Now()
	p := LoginShellPath(bash, home)
	if took := time.Since(start); took > 5*time.Second || !strings.HasPrefix(p, filepath.Join(home, "tools", "bin")+":") {
		t.Errorf("took %v, read %q", took, p)
	}
	os.WriteFile(profile, []byte("sleep 20\n"), 0o644)
	start = time.Now()
	if p := LoginShellPath(bash, home); p != "" || time.Since(start) > 5*time.Second {
		t.Errorf("a start file that waits: %q after %v", p, time.Since(start))
	}
}

// While the login shell is read, the offer answers with what is known; a
// pw it finds is chosen once, even where choosing it fails.
func TestLoginShellReadHoldsNoOne(t *testing.T) {
	skipWindows(t)
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	tools := filepath.Join(m.Home, "tools", "bin")
	os.MkdirAll(tools, 0o755)
	os.WriteFile(filepath.Join(tools, "pw"), []byte("#!/bin/sh\necho pw version v8.3.0\n"), 0o755)
	release := make(chan struct{})
	m.LoginPath = func() string { <-release; return tools }
	var chose atomic.Int32
	m.Choose = func(string) error { chose.Add(1); return os.ErrPermission }
	r := httptest.NewRequest("GET", "/api/piko/offer", nil)
	first := make(chan struct{})
	go func() { m.State(r); close(first) }()
	time.Sleep(50 * time.Millisecond)
	done := make(chan Offer)
	go func() { done <- m.State(r) }()
	select {
	case o := <-done:
		if o.State != StateMissing {
			t.Errorf("meanwhile: %+v", o)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a second read waited for the shell")
	}
	close(release)
	<-first
	for range 3 {
		m.State(r)
	}
	if n := chose.Load(); n != 1 {
		t.Errorf("Choose ran %d times", n)
	}
}

// bash outside macOS: the line goes in ~/.bashrc, and the login shell is
// asked once after it is in. Where it does not find the folder, the done
// progress names the login file it reads; nothing else is written.
func TestDoneNamesTheLoginFileThatMisses(t *testing.T) {
	skipWindows(t)
	for _, c := range []struct {
		name, shell, goos string
		has               []string
		finds             bool
		want              string
	}{
		{"no login files", "/bin/bash", "linux", nil, false, "~/.profile"},
		{"a .bash_login only", "/bin/bash", "linux", []string{".bash_login"}, false, "~/.bash_login"},
		{"the first that is there", "/bin/bash", "linux", []string{".bash_profile", ".profile"}, false, "~/.bash_profile"},
		{"a login shell finds it", "/bin/bash", "linux", []string{".profile"}, true, ""},
		{"zsh reads .zshrc in a login shell", "/bin/zsh", "linux", nil, false, ""},
		{"bash on a Mac writes the login file", "/bin/bash", "darwin", nil, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStand(t, []byte("pw"))
			s.trust(t)
			m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on", "SHELL": c.shell})
			m.GOOS = c.goos
			m.sourceFor = func() (*Source, error) { return s.src, nil }
			mux := http.NewServeMux()
			m.Routes(mux)
			for _, f := range c.has {
				os.WriteFile(filepath.Join(m.Home, f), []byte("# theirs\n"), 0o644)
			}
			asked := 0
			m.LoginPath = func() string {
				if m.Progress().Phase == PhasePath {
					asked++ // the ask after the line is in, not the offer's own
				}
				if c.finds {
					return m.Dir() + ":/usr/bin:/bin"
				}
				return "/usr/bin:/bin"
			}
			call(mux, "POST", "/api/piko/install", `{"install":true,"addPath":true}`)
			p := wait(t, m)
			if p.Phase != PhaseDone || p.LoginFile != c.want || len(p.Notes) != 0 {
				t.Errorf("%+v", p)
			}
			if c.shell == "/bin/bash" && c.goos == "linux" && asked != 1 {
				t.Errorf("the login shell was asked %d times", asked)
			}
			if c.goos == "darwin" {
				// A Terminal window on a Mac starts a login bash: the line goes
				// in its login file, and no shell is asked.
				if b := string(mustRead(t, filepath.Join(m.Home, ".bash_profile"))); !strings.Contains(b, PathMark) {
					t.Errorf(".bash_profile: %q", b)
				}
				return
			}
			for _, f := range []string{".bash_profile", ".bash_login", ".profile"} {
				if b, err := os.ReadFile(filepath.Join(m.Home, f)); err == nil && string(b) != "# theirs\n" {
					t.Errorf("%s was written: %q", f, b)
				}
			}
			if c.shell == "/bin/bash" && !strings.Contains(string(mustRead(t, filepath.Join(m.Home, ".bashrc"))), PathMark) {
				t.Error("the line is not in ~/.bashrc")
			}
		})
	}
}

// A login shell that cannot be asked is not said to miss the folder.
func TestDoneSaysNothingOfALoginShellNotAsked(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("pw"))
	s.trust(t)
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on", "SHELL": "/bin/bash"})
	m.GOOS = "linux"
	m.sourceFor = func() (*Source, error) { return s.src, nil }
	mux := http.NewServeMux()
	m.Routes(mux)
	call(mux, "POST", "/api/piko/install", `{"install":true,"addPath":true}`)
	if p := wait(t, m); p.Phase != PhaseDone || p.LoginFile != "" {
		t.Errorf("%+v", p)
	}
}

// The real login bash, asked as a login over ssh starts: a ~/.profile that
// reads a ~/.bashrc whose first lines stop a shell that is not interactive
// finds the line; with no login file it does not.
func TestLoginBashIsAskedAsOverSSH(t *testing.T) {
	skipWindows(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".local", "bin")
	line := `export PATH="$HOME/.local/bin:$PATH"  ` + PathMark + "\n"
	os.WriteFile(filepath.Join(home, ".bashrc"), []byte("case $- in *i*) ;; *) return;; esac\n"+line), 0o644)
	if p := loginShellPath(bash, home, true); onPath(dir, p) {
		t.Errorf("with no login file a login bash found it: %q", p)
	}
	os.WriteFile(filepath.Join(home, ".profile"), []byte(". \"$HOME/.bashrc\"\n"), 0o644)
	if p := loginShellPath(bash, home, true); !onPath(dir, p) {
		t.Errorf("a .profile that reads .bashrc: %q", p)
	}
}
