package updates

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fileIn is a file in dir, standing for a program there.
func fileIn(t *testing.T, dir string) string {
	t.Helper()
	found := ""
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && found == "" && d.Type().IsRegular() {
			found = p
		}
		return nil
	})
	if found == "" {
		t.Fatalf("no file in %s", dir)
	}
	return found
}

// An update whose restart has not happened leaves this server running from
// the copy kept beside the app. The check of other processes leaves this
// one out, so the copy is kept by its own check: removed, the server's
// helpers fail to start, since their program is the server's own.
func TestRetireKeepsTheCopyThisServerRunsFrom(t *testing.T) {
	for _, flavor := range []string{"macos", "linux"} {
		t.Run(flavor, func(t *testing.T) {
			fx := updated(t, flavor)
			fx.u.o.InUse = func(string) []int { return nil }
			os.Remove(filepath.Join(fx.data, "updates", "pending.json"))
			var mu sync.Mutex
			var logged []string
			fx.u.log = func(s string) { mu.Lock(); logged = append(logged, s); mu.Unlock() }
			self := fileIn(t, fx.prev())
			fx.u.o.SelfExe = func() string { return self }
			for i := 0; i < 2; i++ {
				if fx.u.retirePrevious() || !exists(fx.prev()) {
					t.Fatal("the copy this server runs from was removed")
				}
			}
			mu.Lock()
			n := 0
			for _, l := range logged {
				if strings.Contains(l, "stays while this server runs from it") {
					n++
				}
			}
			mu.Unlock()
			if n != 1 {
				t.Fatalf("said %d times that the copy stays: %q", n, logged)
			}
			// Started again from the new copy: the copy goes.
			self = fileIn(t, fx.app)
			if !fx.u.retirePrevious() || exists(fx.prev()) {
				t.Fatal("the copy stays once the server runs from the new one")
			}
		})
	}
}

// A second install while the server still runs from the copy the first
// one replaced would remove that copy first: refused, nothing changed.
func TestNoInstallWhileRunningFromTheCopy(t *testing.T) {
	fx := updated(t, "linux")
	fx.u.o.InUse = func(string) []int { return nil }
	os.Remove(filepath.Join(fx.data, "updates", "pending.json"))
	self := fileIn(t, fx.prev())
	fx.u.o.SelfExe = func() string { return self }
	if code, body := call(fx, "POST", "/api/updates/rollback", nil); code != 200 && code != 409 {
		t.Fatalf("rollback %d %s", code, body)
	}
	s := fx.settle()
	if s.State != "error" || !strings.Contains(deref(s.Error), "still runs from the copy") {
		t.Fatalf("state %s error %q", s.State, deref(s.Error))
	}
	if v := fx.versionIn(fx.app); v != "v1.140" {
		t.Fatalf("the app changed to %s", v)
	}
	if v := fx.versionIn(fx.prev()); v != "v1.139" {
		t.Fatalf("the copy beside it is %s", v)
	}
	if !strings.HasPrefix(self, fx.prev()) || !exists(self) {
		t.Fatal("the program this server runs was removed")
	}
}

// The minute after a start that followed an update clears the mark that
// start found and removes the copy. A mark an install wrote in that minute
// is the new version's, cleared by its own first clean start; clearing it
// would let the copy this server runs from go.
func TestHealthyClearsOnlyTheMarkItFound(t *testing.T) {
	for _, later := range []bool{false, true} {
		name := "own mark"
		if later {
			name = "later mark"
		}
		t.Run(name, func(t *testing.T) {
			fx := updated(t, "linux")
			fx.u.o.InUse = func(string) []int { return nil }
			fx.u.o.Timings.Healthy = 150 * time.Millisecond
			mark := filepath.Join(fx.data, "updates", "pending.json")
			if !exists(mark) {
				t.Fatal("no pending.json after the update")
			}
			fx.u.Start()
			t.Cleanup(fx.u.Stop)
			next := []byte(`{"from":"v1.140","to":"v1.141","at":"2026-12-08T00:00:00Z"}` + "\n")
			if later {
				if err := os.WriteFile(mark, next, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(600 * time.Millisecond)
			b, err := os.ReadFile(mark)
			if later {
				if err != nil || !bytes.Equal(b, next) {
					t.Fatalf("the later mark was not kept: %q %v", b, err)
				}
				if !exists(fx.prev()) {
					t.Fatal("the copy went while a later mark was there")
				}
				return
			}
			if err == nil {
				t.Fatal("the mark this start found stays after the minute")
			}
			end := time.Now().Add(5 * time.Second)
			for exists(fx.prev()) && time.Now().Before(end) {
				time.Sleep(20 * time.Millisecond)
			}
			if exists(fx.prev()) {
				t.Fatal("the copy stays after the clean start")
			}
		})
	}
}
