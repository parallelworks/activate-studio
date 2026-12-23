package pikoinstall

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Update and Remove with piko's daemons: an update ends with the daemon
// that answers on the new pw, and a removal stops the daemons before a
// file goes.

func upgradeTo(t *testing.T, m *Module, v string) {
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) { fakePW(t, pw, v); return "", nil }
}

func pressUpdate(t *testing.T, m *Module) UpdateProgress {
	t.Helper()
	mux := http.NewServeMux()
	m.Routes(mux)
	if w := call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusAccepted {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	return waitUpdate(t, m)
}

// pw's own daemon moves to the new pw by itself, between turns: the update
// waits for that, and the Studio stops nothing.
func TestUpdateWaitsForPikoToMove(t *testing.T) {
	m, _, _, _ := updating(t, "v8.3.0")
	d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10}
	m.Daemons = daemonsOf(d)
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) {
		fakePW(t, pw, "v8.5.0")
		go func() {
			time.Sleep(15 * time.Millisecond)
			d.set(func(f *fakeDaemon) { f.version, f.pid = "v8.5.0", 11 })
		}()
		return "", nil
	}
	if p := pressUpdate(t, m); p.Phase != UpdateDone || p.Version != "v8.5.0" {
		t.Fatalf("%+v", p)
	}
	if d.stops != 0 || d.starts != 0 {
		t.Fatalf("the Studio stopped %d and started %d", d.stops, d.starts)
	}
}

// Where it has not moved once idle, it is stopped and started from the new
// file; "done" only once the one that answers is the new one.
func TestUpdateRestartsAPikoThatDidNotMove(t *testing.T) {
	m, _, _, _ := updating(t, "v8.3.0")
	pw := filepath.Join(m.Dir(), "pw")
	var order []string
	d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10, log: &order, startAs: func() string { return versionOf(pw) }}
	e := &fakeDaemon{name: "the endpoints' piko", up: true, version: "v8.3.0", pid: 20, log: &order, startAs: func() string { return versionOf(pw) }}
	m.Daemons = daemonsOf(d, e)
	upgradeTo(t, m, "v8.5.0")
	if p := pressUpdate(t, m); p.Phase != UpdateDone {
		t.Fatalf("%+v", p)
	}
	if strings.Join(order, ", ") != "stop piko, start piko, stop the endpoints' piko, start the endpoints' piko" {
		t.Fatalf("order: %v", order)
	}
	if d.version != "v8.5.0" || e.version != "v8.5.0" {
		t.Fatalf("after: %s, %s", d.version, e.version)
	}
}

// A turn begun as pw was updated runs to its end: piko moves after it.
func TestUpdateMovesPikoAfterTheTurn(t *testing.T) {
	m, _, _, _ := updating(t, "v8.3.0")
	pw := filepath.Join(m.Dir(), "pw")
	upgraded := false
	d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10, startAs: func() string { return versionOf(pw) }}
	m.Daemons = daemonsOf(d)
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) {
		fakePW(t, pw, "v8.5.0")
		d.set(func(f *fakeDaemon) { f.turns = 1 })
		upgraded = true
		return "", nil
	}
	mux := http.NewServeMux()
	m.Routes(mux)
	call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin")
	deadline := time.Now().Add(5 * time.Second)
	for m.UpdateState().Phase != UpdateMoving && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if p := m.UpdateState(); p.Phase != UpdateMoving || p.Running != 1 || !upgraded {
		t.Fatalf("while the turn runs: %+v", p)
	}
	time.Sleep(60 * time.Millisecond)
	if d.get(func(f *fakeDaemon) int { return f.stops }) != 0 {
		t.Fatal("stopped while a turn ran")
	}
	d.set(func(f *fakeDaemon) { f.turns = 0 })
	if p := waitUpdate(t, m); p.Phase != UpdateDone || d.version != "v8.5.0" {
		t.Fatalf("after the turn: %+v, %s", p, d.version)
	}
}

// One that comes back on the old pw is no success.
func TestUpdateSaysWherePikoStaysOld(t *testing.T) {
	m, _, _, _ := updating(t, "v8.3.0")
	d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10, startAs: func() string { return "v8.3.0" }}
	m.Daemons = daemonsOf(d)
	upgradeTo(t, m, "v8.5.0")
	p := pressUpdate(t, m)
	if p.Phase != UpdateFailed || p.Error != "pw is now v8.5.0, but piko started again with v8.3.0" {
		t.Fatalf("%+v", p)
	}
	d2 := &fakeDaemon{up: true, version: "v8.3.0", pid: 10, stopErr: errors.New("it did not stop within a minute")}
	m.Daemons = daemonsOf(d2)
	fakePW(t, filepath.Join(m.Dir(), "pw"), "v8.3.0")
	if p := pressUpdate(t, m); p.Phase != UpdateFailed || !strings.Contains(p.Error, "but piko still runs v8.3.0: it did not stop") {
		t.Fatalf("%+v", p)
	}
}

// An older pw on the platform is said, never offered: no command, and an
// Update asked anyway is refused.
func TestOlderReleaseIsNoUpdate(t *testing.T) {
	m, mux, _, _ := updating(t, "v8.6.0")
	o := offerOf(t, mux, "?look=1")
	if o.Update == nil || !o.Update.Older || o.Update.Command != "" || o.Update.Why != "" {
		t.Fatalf("%+v", o.Update)
	}
	upgradeTo(t, m, "v8.5.0")
	w := call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Your pw is newer than the one this platform serves.") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if v := versionOf(filepath.Join(m.Dir(), "pw")); v != "v8.6.0" {
		t.Fatalf("pw is %s", v)
	}
}

// The daemons stop before a file goes; where one does not, nothing goes.
func TestRemoveStopsPikoFirst(t *testing.T) {
	m, mux, d := installed(t)
	pw := filepath.Join(m.Dir(), "pw")
	there := []bool{}
	e := &fakeDaemon{name: "the endpoints' piko", up: true, version: "v8.3.0", pid: 20}
	m.Daemons = daemonsOf(d, e)
	stop := d.daemon().Stop
	m.Daemons = func() []Daemon {
		dd := d.daemon()
		dd.Stop = func(ctx context.Context) error { there = append(there, fileExists(pw)); return stop(ctx) }
		return []Daemon{dd, e.daemon()}
	}
	if code, _, body := removeCall(mux); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if len(there) != 1 || !there[0] || e.stops != 1 {
		t.Fatalf("pw there at the stop: %v; the endpoints' piko stopped %d", there, e.stops)
	}
	if fileExists(pw) {
		t.Fatal("pw is still there")
	}

	m, mux, d = installed(t)
	d.stopErr = errors.New("it did not stop within a minute")
	code, _, body := removeCall(mux)
	if code != http.StatusConflict || !strings.Contains(body, "nothing was removed") {
		t.Fatalf("%d %s", code, body)
	}
	if !fileExists(filepath.Join(m.Dir(), "pw")) || m.receipt() == nil {
		t.Fatal("removed although piko did not stop")
	}
}

// A turn that begins between the first look and the stop: piko is left
// running it, and nothing is removed.
func TestRemoveLeavesATurnBegunMeanwhile(t *testing.T) {
	m, mux, d := installed(t)
	d.onTurns = func(look int) int {
		if look == 1 {
			return 0
		}
		return 1
	}
	code, _, body := removeCall(mux)
	if code != http.StatusConflict || !strings.Contains(body, "piko is running a turn. Remove it when that ends.") {
		t.Fatalf("%d %s", code, body)
	}
	if d.stops != 0 || !fileExists(filepath.Join(m.Dir(), "pw")) {
		t.Fatalf("stopped %d; pw there %v", d.stops, fileExists(filepath.Join(m.Dir(), "pw")))
	}
}

// The endpoint the Studio handed to piko goes while pw is there to take it
// away; where it fails, the note says where its key still is.
func TestRemoveTakesTheHandedEndpointFirst(t *testing.T) {
	m, mux, _ := installed(t)
	pw := filepath.Join(m.Dir(), "pw")
	asked := false
	m.ForgetHanded = func(context.Context) (string, error) {
		asked = true
		if !fileExists(pw) {
			t.Error("pw was gone before the endpoint")
		}
		return "", nil
	}
	if code, out, body := removeCall(mux); code != http.StatusOK || len(out.Notes) != 0 || !asked {
		t.Fatalf("%d %s", code, body)
	}

	m, mux, _ = installed(t)
	m.ForgetHanded = func(context.Context) (string, error) {
		return "the Keychain (item \"piko: studio\")", errors.New("the Keychain said no")
	}
	code, out, body := removeCall(mux)
	if code != http.StatusOK || len(out.Notes) != 1 || out.Notes[0] != `The key the Studio gave piko for its endpoint was not removed; it is still in the Keychain (item "piko: studio"): the Keychain said no` {
		t.Fatalf("%d %s", code, body)
	}
}

// What else runs that pw: this Studio's own uses wait for a second word,
// and the question names them, with what stops working and the endpoints
// the person added, which stay.
func TestRemoveSaysWhatElseUsesThatPW(t *testing.T) {
	m, mux, _ := installed(t)
	pw := filepath.Join(m.Dir(), "pw")
	m.StudioCLI = func() string { return pw }
	m.Processes = func() []Proc {
		return []Proc{
			{PID: 900, PPID: os.Getpid(), Exe: pw, Args: []string{"pw", "ssh", "cluster-a"}},
			{PID: 901, PPID: 1, Exe: pw, Args: []string{"pw", "buckets", "ls"}},
			{PID: 902, PPID: 1, Exe: pw, Args: []string{pw, "code[v8.3.0]", "daemon", "run"}},
			{PID: 903, PPID: 1, Exe: "/usr/bin/vim", Args: []string{"vim"}},
		}
	}
	os.MkdirAll(filepath.Join(m.Home, ".config", "pw"), 0o700)
	os.WriteFile(filepath.Join(m.Home, ".config", "pw", "inference-servers.json"), []byte(`{"lab":{"url":"https://lab.example/v1"},"studio":{"url":"https://studio.example/v1"}}`), 0o600)
	m.HandedName = func() string { return "studio" }
	o := offerOf(t, mux, "?look=1")
	if o.Removal == nil || !o.Removal.Studio || o.Removal.Kept != 1 || len(o.Removal.InUse) != 2 {
		t.Fatalf("%+v", o.Removal)
	}
	if u := o.Removal.InUse; u[0].What != "this Studio's connection to a cluster" || !u[0].Studio || u[1].What != "pw buckets ls, in a terminal or another program" || u[1].Studio {
		t.Fatalf("%+v", u)
	}
	code, _, body := removeCall(mux)
	if code != http.StatusConflict || !strings.Contains(body, `"inUse":[{"what":"this Studio's connection to a cluster","studio":true}]`) || !fileExists(pw) {
		t.Fatalf("%d %s", code, body)
	}
	w := call(mux, "POST", "/api/piko/remove", `{"remove":true,"inUse":true}`, "Sec-Fetch-Site", "same-origin")
	if w.Code != http.StatusOK || fileExists(pw) {
		t.Fatalf("the second word: %d %s", w.Code, w.Body)
	}
}

// The piko a pw carries is read from its build record. PIKO_REAL_PW names
// a real pw (v8.3.0 carries piko v0.9.0).
func TestPikoVersionOfARealPW(t *testing.T) {
	if v := pikoVersionOf(os.Args[0]); v != "" {
		t.Fatalf("this test's program: %q", v)
	}
	real := os.Getenv("PIKO_REAL_PW")
	if real == "" {
		t.Skip("PIKO_REAL_PW names no pw")
	}
	if v, want := pikoVersionOf(real), os.Getenv("PIKO_REAL_PIKO"); v == "" || (want != "" && v != want) {
		t.Fatalf("%s carries piko %q, want %q", real, v, want)
	}
}

// A daemon gone silent after the update is most likely its own restart onto
// the new pw: the update waits for it to answer, starts it where it does
// not come back, and is done only once the one that answers is the new one.
func TestUpdateWaitsForAPikoGoneSilent(t *testing.T) {
	// Silent a moment, then back on the new pw: the Studio starts nothing.
	m, _, _, _ := updating(t, "v8.3.0")
	d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10}
	m.Daemons = daemonsOf(d)
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) {
		fakePW(t, pw, "v8.5.0")
		d.set(func(f *fakeDaemon) { f.up = false })
		go func() {
			time.Sleep(15 * time.Millisecond)
			d.set(func(f *fakeDaemon) { f.up, f.version, f.pid = true, "v8.5.0", 11 })
		}()
		return "", nil
	}
	if p := pressUpdate(t, m); p.Phase != UpdateDone || d.starts != 0 || d.version != "v8.5.0" {
		t.Fatalf("back by itself: %+v, %d starts, %s", p, d.starts, d.version)
	}

	// Silent and staying so: started from the new file, then done.
	m, _, _, _ = updating(t, "v8.3.0")
	pw := filepath.Join(m.Dir(), "pw")
	d = &fakeDaemon{up: true, version: "v8.3.0", pid: 10, startAs: func() string { return versionOf(pw) }}
	m.Daemons = daemonsOf(d)
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) {
		fakePW(t, pw, "v8.5.0")
		d.set(func(f *fakeDaemon) { f.up = false })
		return "", nil
	}
	if p := pressUpdate(t, m); p.Phase != UpdateDone || d.starts != 1 || d.version != "v8.5.0" {
		t.Fatalf("started by the Studio: %+v, %d starts, %s", p, d.starts, d.version)
	}

	// Silent, and it does not start: said, not done.
	m, _, _, _ = updating(t, "v8.3.0")
	d = &fakeDaemon{up: true, version: "v8.3.0", pid: 10}
	m.Daemons = daemonsOf(d)
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) {
		fakePW(t, pw, "v8.5.0")
		d.set(func(f *fakeDaemon) { f.up = false })
		return "", nil
	}
	if p := pressUpdate(t, m); p.Phase != UpdateFailed || p.Error != "pw is now v8.5.0, but piko stopped and did not start again" {
		t.Fatalf("not started: %+v", p)
	}
}

// pw upgrade puts the new pw in place by a rename: read again even where
// the new file has the old one's size and time.
func TestVersionOfAPWReplacedInOneTick(t *testing.T) {
	skipWindows(t)
	pw := filepath.Join(t.TempDir(), "pw")
	fakePW(t, pw, "v8.3.0")
	if v := versionOf(pw); v != "v8.3.0" {
		t.Fatalf("before: %s", v)
	}
	fi, _ := os.Stat(pw)
	fakePW(t, pw, "v8.5.0")
	os.Chtimes(pw, fi.ModTime(), fi.ModTime())
	if v := versionOf(pw); v != "v8.5.0" {
		t.Fatalf("after: %s", v)
	}
}
