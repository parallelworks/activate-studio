//go:build !windows

package pikoinstall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// filesUnder is every file under each dir with its SHA-256.
func filesUnder(dirs ...string) map[string]string {
	out := map[string]string{}
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			b, err := os.ReadFile(p)
			if err == nil {
				s := sha256.Sum256(b)
				out[p] = hex.EncodeToString(s[:])
			}
			return nil
		})
	}
	return out
}

// With piko's install on, as it is by default, nothing is installed,
// nothing is written to the shell's start files, and no key is handed to
// piko until the press that says so: every read a page makes of the offer,
// the install, piko's list, its models and its count, and a key saved in
// the Studio, leave the home and the Studio's folder as they were. Install
// then installs pw and no more; the PATH line comes only with its tick;
// the key only with Use my endpoint.
func TestOnByDefaultNothingIsDoneWithoutThePress(t *testing.T) {
	skipWindows(t)
	pw := []byte(strings.Replace(standPW, "#!/bin/sh\n", "#!/bin/sh\n[ \"$1\" = --version ] && { echo 'pw version v8.5.0'; exit 0; }\n", 1))
	s := newStand(t, pw)
	s.release(pw, "v8.5.0")
	s.trust(t)
	// No STUDIO_PIKO_SETUP: on by default.
	m := testModule(t, map[string]string{"SHELL": "/bin/bash"})
	if !m.On() {
		t.Fatalf("piko's install is off by default for this account: %s", platform.PikoOff(m.Getenv, false))
	}
	m.sourceFor = func() (*Source, error) { return s.src, nil }
	m.Base = t.TempDir()
	bashrc := filepath.Join(m.Home, ".bashrc")
	os.WriteFile(bashrc, []byte("# mine\n"), 0o644)
	e := &StudioEndpoint{URL: "https://lab.example.org/v1", Token: "tok-right"}
	m.StudioEndpoint = func() *StudioEndpoint { c := *e; return &c }
	m.StartEndpoint = func(context.Context) error { return nil }
	mux := http.NewServeMux()
	m.Routes(mux)

	before := filesUnder(m.Home, m.Base)
	for _, path := range []string{"/api/piko/offer", "/api/piko/offer?look=1", "/api/piko/offer?install=1", "/api/piko/install",
		"/api/piko/endpoints", "/api/piko/models", "/api/piko/changes"} {
		call(mux, "GET", path, "")
	}
	// A key saved in the Studio: piko has no entry of the Studio's to follow.
	if err := m.Follow(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	after := filesUnder(m.Home, m.Base)
	if len(after) != len(before) {
		t.Errorf("files before the press %v, after the reads %v", before, after)
	}
	for p, sum := range before {
		if after[p] != sum {
			t.Errorf("%s changed before the press", p)
		}
	}
	if fileExists(filepath.Join(m.Dir(), "pw")) {
		t.Fatal("pw installed before the press")
	}

	// Install, without the PATH tick and without the endpoint: pw alone.
	if w := call(mux, "POST", "/api/piko/install", `{"install":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("%+v", p)
	}
	if !fileExists(filepath.Join(m.Dir(), "pw")) {
		t.Fatal("pw not installed by the press")
	}
	if b, _ := os.ReadFile(bashrc); string(b) != "# mine\n" {
		t.Errorf("the shell's file without the tick: %q", b)
	}
	if list, _ := m.Endpoints(); len(list) != 0 {
		t.Errorf("piko was given an endpoint without Use my endpoint: %+v", list)
	}
	// Use my endpoint: now piko has the Studio's endpoint and its key.
	if w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	wait(t, m)
	if list, _ := m.Endpoints(); len(list) != 1 || !list[0].Ours {
		t.Errorf("piko's list after Use my endpoint: %+v", list)
	}
}
