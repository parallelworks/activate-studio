package pikoinstall

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func testModule(t *testing.T, env map[string]string) *Module {
	t.Helper()
	home := t.TempDir()
	env["PATH"] = "/usr/bin:/bin"
	m := &Module{Home: home, Getenv: func(k string) string { return env[k] }, progress: Progress{Phase: "idle"}}
	m.Shown = func(*http.Request) bool { return true }
	m.FindPW = func() string {
		if p := filepath.Join(m.Dir(), "pw"); fileExists(p) {
			return p
		}
		return ""
	}
	m.Connected = func(*http.Request) bool { return false }
	return m
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestOfferStates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	r := httptest.NewRequest("GET", "/api/piko/offer", nil)
	off := testModule(t, map[string]string{})
	if s := off.State(r).State; s != StateHidden {
		t.Errorf("with the preview off: %s", s)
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

// Two presses at once start one install; the second is told so.
func TestTwoInstallsAtOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	file := make([]byte, 3<<20)
	s := newStand(t, file)
	release := make(chan struct{})
	inner := s.serve
	s.serve = func(w http.ResponseWriter, r *http.Request) { <-release; inner(w, r) }
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	m.release = &cachedRelease{at: time.Now(), host: m.Host(), m: s.man, wire: int64(len(file))}
	m.sourceFor = func() (*Source, error) { return s.src, nil }
	r := httptest.NewRequest("POST", "/api/piko/install", nil)
	if err := m.Start(r, false); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(r, false); !errors.Is(err, ErrBusy) {
		t.Errorf("the second press: %v", err)
	}
	close(release)
	deadline := time.Now().Add(20 * time.Second)
	for m.Progress().Phase != PhaseDone && m.Progress().Phase != PhaseFailed && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if p := m.Progress(); p.Phase != PhaseDone {
		t.Fatalf("the install ended %+v", p)
	}
	if s := m.State(r).State; s != StateNoModel {
		t.Errorf("after the install: %s", s)
	}
	if err := m.Start(r, false); err == nil {
		t.Error("a second install over the first was started")
	}
	_ = context.Background
}
