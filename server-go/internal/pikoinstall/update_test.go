package pikoinstall

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakePW writes a pw at path that answers --version with v.
func fakePW(t *testing.T, path, v string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte("#!/bin/sh\necho 'pw version "+v+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// In one move, as pw upgrade does: a new file in the old one's place.
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// updating is a module with a pw of version have, on a platform whose
// release is v8.5.0, and a mux serving its routes. looks counts the times
// the platform is asked.
func updating(t *testing.T, have string) (*Module, *http.ServeMux, *atomic.Int32, *stand) {
	t.Helper()
	skipWindows(t)
	s := newStand(t, []byte("pw"))
	s.release([]byte("pw"), "v8.5.0")
	s.trust(t)
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	m.ReceiptFile = filepath.Join(t.TempDir(), "piko-install.json")
	looks := &atomic.Int32{}
	m.sourceFor = func() (*Source, error) { looks.Add(1); return s.src, nil }
	m.Daemons = daemonsOf()
	quick(t)
	fakePW(t, filepath.Join(m.Dir(), "pw"), have)
	mux := http.NewServeMux()
	m.Routes(mux)
	return m, mux, looks, s
}

func offerOf(t *testing.T, mux *http.ServeMux, q string) Offer {
	t.Helper()
	w := call(mux, "GET", "/api/piko/offer"+q, "", "Sec-Fetch-Site", "same-origin")
	if w.Code != http.StatusOK {
		t.Fatalf("offer: %d %s", w.Code, w.Body)
	}
	var o Offer
	if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func waitUpdate(t *testing.T, m *Module) UpdateProgress {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if p := m.UpdateState(); p.Phase == UpdateDone || p.Phase == UpdateFailed {
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the update did not end: %+v", m.UpdateState())
	return UpdateProgress{}
}

// The platform is asked only where asked (?look=1), at most every six
// hours; a look that got no answer says nothing and is tried again sooner.
func TestUpdateIsLookedForAtMostEverySixHours(t *testing.T) {
	m, mux, looks, _ := updating(t, "v8.3.0")
	if o := offerOf(t, mux, ""); o.Update != nil || looks.Load() != 0 {
		t.Fatalf("without ?look=1: %+v, %d looks", o.Update, looks.Load())
	}
	o := offerOf(t, mux, "?look=1")
	if o.Update == nil || o.Update.Version != "v8.5.0" || o.Update.Why != "" || o.Installed.Version != "v8.3.0" {
		t.Fatalf("the update: %+v %+v", o.Update, o.Installed)
	}
	offerOf(t, mux, "?look=1")
	if looks.Load() != 1 {
		t.Fatalf("asked %d times within six hours", looks.Load())
	}
	m.updMu.Lock()
	m.looked.at = time.Now().Add(-LookEvery - time.Minute)
	m.updMu.Unlock()
	offerOf(t, mux, "?look=1")
	if looks.Load() != 2 {
		t.Fatalf("not asked again after six hours: %d", looks.Load())
	}

	// No answer: no notice and no error, and asked again after half an hour.
	m.sourceFor = func() (*Source, error) { looks.Add(1); return nil, errors.New("unreachable") }
	m.updMu.Lock()
	m.looked = looked{}
	m.updMu.Unlock()
	if o := offerOf(t, mux, "?look=1"); o.Update != nil || o.Reason != "" {
		t.Fatalf("no answer: %+v %q", o.Update, o.Reason)
	}
	offerOf(t, mux, "?look=1")
	if looks.Load() != 3 {
		t.Fatalf("a failed look asked again at once: %d", looks.Load())
	}
}

// The same release, or an older one on the platform, is no update.
func TestNoUpdateWhereNothingIsNewer(t *testing.T) {
	_, mux, _, s := updating(t, "v8.5.0")
	if o := offerOf(t, mux, "?look=1"); o.Update != nil {
		t.Fatalf("same version: %+v", o.Update)
	}
	_ = s
}

// The platform went back: pw upgrade goes to its release all the same, so
// Update is offered, said to be the older one. refresh=1 looks again now.
func TestOlderReleaseOnThePlatform(t *testing.T) {
	m, mux, looks, s := updating(t, "v8.6.0")
	o := offerOf(t, mux, "?look=1")
	if o.Update == nil || o.Update.Version != "v8.5.0" || !o.Update.Older {
		t.Fatalf("older there: %+v", o.Update)
	}
	s.release([]byte("pw"), "v8.6.0")
	if o := offerOf(t, mux, "?look=1"); o.Update == nil || looks.Load() != 1 {
		t.Fatalf("looked again within six hours: %+v, %d", o.Update, looks.Load())
	}
	if o := offerOf(t, mux, "?refresh=1"); o.Update != nil || looks.Load() != 2 {
		t.Fatalf("refresh=1: %+v, %d looks", o.Update, looks.Load())
	}
	_ = m
}

// Update runs pw upgrade with this Studio's platform named, and pw says the
// new version after.
func TestUpdateRunsPWUpgrade(t *testing.T) {
	m, mux, _, _ := updating(t, "v8.3.0")
	var asked []string
	m.Upgrade = func(_ context.Context, pw, host string) (string, error) {
		asked = append(asked, pw, host)
		fakePW(t, pw, "v8.5.0")
		return "pw upgraded to v8.5.0\n", nil
	}
	offerOf(t, mux, "?look=1")
	if w := call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p := waitUpdate(t, m)
	if p.Phase != UpdateDone || p.Version != "v8.5.0" {
		t.Fatalf("%+v", p)
	}
	if len(asked) != 2 || asked[0] != filepath.Join(m.Dir(), "pw") || asked[1] != m.Host() {
		t.Fatalf("pw upgrade was asked %v", asked)
	}
	if o := offerOf(t, mux, "?look=1"); o.Update != nil || o.Installed.Version != "v8.5.0" {
		t.Fatalf("after: %+v %+v", o.Update, o.Installed)
	}
}

// Never while a turn runs: refused, or with "Update when it ends" waiting
// for it, and called off while it waits.
func TestUpdateWaitsForTheTurn(t *testing.T) {
	m, mux, _, _ := updating(t, "v8.3.0")
	old := waitEvery
	waitEvery = 10 * time.Millisecond
	t.Cleanup(func() { waitEvery = old })
	var running atomic.Int32
	running.Store(1)
	d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10, onTurns: func(int) int { return int(running.Load()) }, startAs: func() string { return "v8.5.0" }}
	m.Daemons = daemonsOf(d)
	var upgrades atomic.Int32
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) {
		upgrades.Add(1)
		if running.Load() != 0 {
			t.Error("pw upgrade ran while a turn ran")
		}
		fakePW(t, pw, "v8.5.0")
		return "", nil
	}
	w := call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"running":1`) {
		t.Fatalf("while a turn runs: %d %s", w.Code, w.Body)
	}
	if w := call(mux, "POST", "/api/piko/update", `{"update":true,"whenIdle":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusAccepted {
		t.Fatalf("when it ends: %d %s", w.Code, w.Body)
	}
	if p := m.UpdateState(); p.Phase != UpdateWaiting || p.Running != 1 {
		t.Fatalf("waiting: %+v", p)
	}
	// A second press while one waits.
	if w := call(mux, "POST", "/api/piko/update", `{"update":true,"whenIdle":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusConflict {
		t.Fatalf("a second update: %d %s", w.Code, w.Body)
	}
	time.Sleep(50 * time.Millisecond)
	if upgrades.Load() != 0 {
		t.Fatal("updated while the turn ran")
	}
	running.Store(0)
	if p := waitUpdate(t, m); p.Phase != UpdateDone || upgrades.Load() != 1 {
		t.Fatalf("after the turn: %+v, %d upgrades", p, upgrades.Load())
	}

	// Called off while it waits: nothing runs.
	fakePW(t, filepath.Join(m.Dir(), "pw"), "v8.3.0")
	running.Store(2)
	call(mux, "POST", "/api/piko/update", `{"update":true,"whenIdle":true}`, "Sec-Fetch-Site", "same-origin")
	if w := call(mux, "POST", "/api/piko/update/stop", "", "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusAccepted {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	// The person's own press is no failure: back to the update line.
	deadline := time.Now().Add(5 * time.Second)
	for m.UpdateState().Phase != UpdateIdle && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if p := m.UpdateState(); p.Phase != UpdateIdle || p.Error != "" || upgrades.Load() != 1 {
		t.Fatalf("called off: %+v, %d upgrades", p, upgrades.Load())
	}
}

// A failed pw upgrade leaves the old pw, and says why in pw's own words.
func TestFailedUpdateSaysWhy(t *testing.T) {
	m, mux, _, _ := updating(t, "v8.3.0")
	m.Upgrade = func(context.Context, string, string) (string, error) {
		return "Checking the manifest\nerror: the download does not match the signed manifest\n", errors.New("exit status 1")
	}
	call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin")
	p := waitUpdate(t, m)
	if p.Phase != UpdateFailed || !strings.Contains(p.Error, "works as before: error: the download does not match the signed manifest") {
		t.Fatalf("%+v", p)
	}
	if v := versionOf(filepath.Join(m.Dir(), "pw")); v != "v8.3.0" {
		t.Fatalf("pw is now %q", v)
	}
}

// A pw this account cannot change, or with updates turned off: no Update,
// the reason, and the command to run where there is one.
func TestUpdateNotOursToChange(t *testing.T) {
	m, mux, _, _ := updating(t, "v8.3.0")
	m.Upgrade = func(context.Context, string, string) (string, error) { t.Error("pw upgrade ran"); return "", nil }
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "PW_AGENT_UPGRADE_DISABLE": "1", "PATH": "/usr/bin:/bin", "SHELL": "/bin/zsh"}
	m.Getenv = func(k string) string { return env[k] }
	o := offerOf(t, mux, "?look=1")
	if o.Update == nil || !strings.Contains(o.Update.Why, "PW_AGENT_UPGRADE_DISABLE") || o.Update.Command != "" {
		t.Fatalf("turned off: %+v", o.Update)
	}
	if w := call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("turned off, POST: %d %s", w.Code, w.Body)
	}
	delete(env, "PW_AGENT_UPGRADE_DISABLE")
	if os.Geteuid() == 0 {
		t.Skip("root writes any folder")
	}
	os.Chmod(m.Dir(), 0o555)
	t.Cleanup(func() { os.Chmod(m.Dir(), 0o755) })
	o = offerOf(t, mux, "?look=1")
	if o.Update == nil || !strings.Contains(o.Update.Why, "cannot change") || o.Update.Command != "pw upgrade --platform-host "+m.Host() {
		t.Fatalf("a folder it cannot write: %+v", o.Update)
	}
	if w := call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unwritable, POST: %d %s", w.Code, w.Body)
	}
}

// Update, its stop, Remove and the look are this Studio's alone, and each
// asks for what it does by name.
func TestUpdateAndRemoveAreAskedByThisStudioAlone(t *testing.T) {
	m, mux, looks, _ := updating(t, "v8.3.0")
	m.Upgrade = func(context.Context, string, string) (string, error) { t.Error("pw upgrade ran"); return "", nil }
	for _, h := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Origin", "https://other.example"}} {
		for _, c := range [][2]string{{"/api/piko/update", `{"update":true}`}, {"/api/piko/update/stop", ""}, {"/api/piko/remove", `{"remove":true}`}} {
			if w := call(mux, "POST", c[0], c[1], h...); w.Code != http.StatusForbidden {
				t.Errorf("%s from %v: %d", c[0], h, w.Code)
			}
		}
		for _, q := range []string{"?look=1", "?refresh=1"} {
			if w := call(mux, "GET", "/api/piko/offer"+q, "", h...); w.Code != http.StatusForbidden {
				t.Errorf("%s from %v: %d", q, h, w.Code)
			}
		}
	}
	for _, c := range [][2]string{{"/api/piko/update", `{}`}, {"/api/piko/remove", `{"remove":false}`}} {
		if w := call(mux, "POST", c[0], c[1], "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d", c[0], c[1], w.Code)
		}
	}
	if looks.Load() != 0 || !fileExists(filepath.Join(m.Dir(), "pw")) {
		t.Fatalf("something happened: %d looks", looks.Load())
	}
}

// The PATH line's state for the pw in use: the Studio's line in its file,
// and the login shell's PATH read only on Settings' page (?look=1).
func TestPathStateOfTheInstalledPW(t *testing.T) {
	m, mux, _, _ := updating(t, "v8.3.0")
	reads := 0
	m.LoginPath = func() string { reads++; return "/usr/bin:" + m.Dir() }
	o := offerOf(t, mux, "")
	if o.Path == nil || o.Path.OnPath || o.Path.Added || reads != 0 {
		t.Fatalf("without ?look=1: %+v, %d reads", o.Path, reads)
	}
	if !strings.Contains(o.Path.Line, "$HOME/.local/bin") || o.Path.File != "~/.zshrc" {
		t.Fatalf("the line: %+v", o.Path)
	}
	// The Studio's line for another folder is not this pw's line.
	os.WriteFile(filepath.Join(m.Home, ".zshrc"), []byte(`export PATH="/opt/other/bin:$PATH"  `+PathMark+"\n"), 0o644)
	if o := offerOf(t, mux, ""); o.Path.Added {
		t.Fatalf("another folder's line taken for this one's: %+v", o.Path)
	}
	if o := offerOf(t, mux, "?look=1"); !o.Path.OnPath || reads != 1 {
		t.Fatalf("on the login shell's PATH: %+v, %d reads", o.Path, reads)
	}
	offerOf(t, mux, "?look=1")
	if reads != 1 {
		t.Fatalf("the login shell read again within five minutes: %d", reads)
	}

	m2, mux2, _ := installed(t)
	_ = m2
	if o := offerOf(t, mux2, ""); o.Path == nil || !o.Path.Added {
		t.Fatalf("after an install with the line: %+v", o.Path)
	}
}

// A development build is never offered a release over it, even one with a
// higher number, and an update asked for anyway is refused; a release
// chosen in Settings is offered, marked so the confirm names its file.
func TestNoUpdateOverADevelopmentBuild(t *testing.T) {
	m, mux, _, _ := updating(t, "v8.4.0-dev.2")
	pw := filepath.Join(m.Dir(), "pw")
	was := pikoIn
	t.Cleanup(func() { pikoIn = was })
	pikoIn = func(string) (string, bool) { return "(devel)", true }
	if o := offerOf(t, mux, "?look=1"); o.Update != nil {
		t.Fatalf("offered over a development build: %+v", o.Update)
	}
	w := call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "is a development build; the Studio does not replace it with a release.") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	pikoIn = func(string) (string, bool) { return "v0.9.0", true }
	fakePW(t, pw, "v8.3.0")
	programChecks.Delete(pw)
	m.CLIs = &placesStandIn{chosen: pw}
	if o := offerOf(t, mux, "?look=1"); o.Update == nil || o.Update.Version != "v8.5.0" || !o.Update.Chosen {
		t.Fatalf("a chosen release: %+v", o.Update)
	}
}
