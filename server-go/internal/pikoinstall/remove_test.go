package pikoinstall

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// installed is a module that installed pw from s with the PATH line in
// ~/.zshrc, the person's own lines around it.
func installed(t *testing.T) (*Module, *http.ServeMux, *fakeDaemon) {
	t.Helper()
	return installedWith(t, nil)
}

// installedWith is installed with more of the environment (SHELL).
func installedWith(t *testing.T, env map[string]string) (*Module, *http.ServeMux, *fakeDaemon) {
	t.Helper()
	skipWindows(t)
	s := newStand(t, []byte("#!/bin/sh\necho 'pw version v8.3.0'\n"))
	s.release(s.file, "v8.3.0")
	m, mux := installingWith(t, s, env)
	m.ReceiptFile = filepath.Join(t.TempDir(), "piko-install.json")
	quick(t)
	d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10, startAs: func() string { return versionOf(filepath.Join(m.Dir(), "pw")) }}
	m.Daemons = daemonsOf(d)
	m.Processes = func() []Proc { return nil }
	os.WriteFile(filepath.Join(m.Home, ".zshrc"), []byte("# theirs\nalias ll='ls -l'\n"), 0o644)
	if w := call(mux, "POST", "/api/piko/install", `{"install":true,"addPath":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusAccepted {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("install: %+v", p)
	}
	return m, mux, d
}

func removeCall(mux *http.ServeMux) (int, Removed, string) {
	w := call(mux, "POST", "/api/piko/remove", `{"remove":true}`, "Sec-Fetch-Site", "same-origin")
	var out Removed
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Body.String()
}

// Remove takes away what the Studio put there, pw, its piko link and its
// PATH line, and nothing else of the person's.
func TestRemoveTakesWhatTheStudioPut(t *testing.T) {
	m, mux, d := installed(t)
	if o := offerOf(t, mux, ""); !o.Ours || o.Installed == nil {
		t.Fatalf("after the install: %+v", o)
	}
	rc := filepath.Join(m.Home, ".zshrc")
	if b, _ := os.ReadFile(rc); !strings.Contains(string(b), PathMark) {
		t.Fatalf("no PATH line: %q", b)
	}
	code, out, body := removeCall(mux)
	if code != http.StatusOK || len(out.Removed) != 3 || len(out.Notes) != 0 {
		t.Fatalf("%d %s", code, body)
	}
	for _, f := range []string{"pw", "piko"} {
		if _, err := os.Lstat(filepath.Join(m.Dir(), f)); err == nil {
			t.Errorf("%s is still there", f)
		}
	}
	if b, _ := os.ReadFile(rc); string(b) != "# theirs\nalias ll='ls -l'\n" {
		t.Errorf("~/.zshrc after: %q", b)
	}
	if m.receipt() != nil || d.stops != 1 {
		t.Errorf("the record: %+v; the daemon stopped %d times", m.receipt(), d.stops)
	}
	if o := offerOf(t, mux, ""); o.State != StateMissing || o.Ours {
		t.Errorf("after: %+v", o)
	}
}

// A pw the person put there, or one that took the Studio's place since, is
// never removed; nor is another program called piko.
func TestRemoveLeavesWhatIsNotTheStudios(t *testing.T) {
	m, mux, _ := installed(t)
	// The person's own pw elsewhere, linked in the Studio's place since.
	pw := filepath.Join(m.Dir(), "pw")
	theirs := filepath.Join(t.TempDir(), "pw")
	fakePW(t, theirs, "v9.0.0")
	os.Remove(pw)
	os.Symlink(theirs, pw)
	if o := offerOf(t, mux, ""); o.Ours {
		t.Fatal("a link put there since is called the Studio's")
	}
	if code, _, body := removeCall(mux); code != http.StatusConflict || !strings.Contains(body, "not installed by the Studio") {
		t.Fatalf("%d %s", code, body)
	}
	if !fileExists(theirs) || !fileExists(pw) {
		t.Fatal("something was removed")
	}
	if b, _ := os.ReadFile(filepath.Join(m.Home, ".zshrc")); !strings.Contains(string(b), PathMark) {
		t.Fatal("the PATH line was taken out")
	}

	// A pw the person installed, where the Studio installed none.
	m2, mux2, _, _ := updating(t, "v8.3.0")
	if o := offerOf(t, mux2, ""); o.Ours {
		t.Fatal("a pw with no record is called the Studio's")
	}
	if code, _, _ := removeCall(mux2); code != http.StatusConflict || !fileExists(filepath.Join(m2.Dir(), "pw")) {
		t.Fatalf("removed one with no record: %d", code)
	}

	m, mux, _ = installed(t)
	piko := filepath.Join(m.Dir(), "piko")
	os.Remove(piko)
	os.WriteFile(piko, []byte("another piko"), 0o755)
	if code, out, body := removeCall(mux); code != http.StatusOK || len(out.Removed) != 2 {
		t.Fatalf("%d %s", code, body)
	}
	if b, _ := os.ReadFile(piko); string(b) != "another piko" {
		t.Fatalf("another piko: %q", b)
	}
}

// pw upgrade replaces the file in one move: it stays the Studio's, and
// Remove still takes it.
func TestUpdatedPWIsStillTheStudios(t *testing.T) {
	m, mux, _ := installed(t)
	m.Upgrade = func(_ context.Context, pw, _ string) (string, error) { fakePW(t, pw, "v8.5.0"); return "", nil }
	call(mux, "POST", "/api/piko/update", `{"update":true}`, "Sec-Fetch-Site", "same-origin")
	if p := waitUpdate(t, m); p.Phase != UpdateDone {
		t.Fatalf("%+v", p)
	}
	if r := m.receipt(); r == nil || r.Version != "v8.5.0" {
		t.Fatalf("the record after the update: %+v", r)
	}
	if o := offerOf(t, mux, ""); !o.Ours {
		t.Fatal("not the Studio's after its update")
	}
	if code, _, body := removeCall(mux); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	// The update done was of the pw now gone.
	if p := m.UpdateState(); p.Phase != UpdateIdle {
		t.Fatalf("after the removal: %+v", p)
	}
}

// Never while a turn runs.
func TestRemoveWaitsForTheTurn(t *testing.T) {
	m, mux, d := installed(t)
	d.turns = 1
	if code, _, body := removeCall(mux); code != http.StatusConflict || !strings.Contains(body, "Remove it when that ends") {
		t.Fatalf("%d %s", code, body)
	}
	if !fileExists(filepath.Join(m.Dir(), "pw")) || d.stops != 0 {
		t.Fatal("removed while a turn ran")
	}
}

// pw upgrade (since v8.5.0) adds piko -> pw beside pw where there was none:
// Remove takes such a link too, though the install recorded none, so that
// none is left leading nowhere. Another link named piko stays.
func TestRemoveTakesAPikoLinkAddedSince(t *testing.T) {
	for _, to := range []string{"pw", "abs", "other"} {
		m, mux, _ := installed(t)
		pw, piko := filepath.Join(m.Dir(), "pw"), filepath.Join(m.Dir(), "piko")
		r := m.receipt()
		r.Piko = ""
		m.keepReceipt(*r)
		os.Remove(piko)
		other := filepath.Join(t.TempDir(), "piko")
		os.WriteFile(other, []byte("another piko"), 0o755)
		target := map[string]string{"pw": "pw", "abs": pw, "other": other}[to]
		os.Symlink(target, piko)
		code, out, body := removeCall(mux)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %s", to, code, body)
		}
		_, err := os.Lstat(piko)
		if kept := err == nil; kept != (to == "other") {
			t.Errorf("piko -> %s: kept %v; removed %v", to, kept, out.Removed)
		}
		if to == "other" && !fileExists(other) {
			t.Errorf("the other piko was removed")
		}
	}
}
