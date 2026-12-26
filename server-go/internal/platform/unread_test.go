package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// access.json that cannot be read, or is not JSON, may say the owner
// stopped using the computer's credentials: it counts as stopped, and Stop,
// Use it again and a choice of context are refused and leave it as it is.
// Once it reads, it is followed again.
func TestAnAccessChoiceNotReadCountsAsStopped(t *testing.T) {
	for _, bad := range []string{"not JSON", "mode 000"} {
		if bad == "mode 000" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
			continue
		}
		ix := t.TempDir()
		file := filepath.Join(ix, "access.json")
		held := `{"stopped": true}`
		if bad == "not JSON" {
			held = `{"stopped": tru`
		}
		os.WriteFile(file, []byte(held), 0o644)
		if bad == "mode 000" {
			os.Chmod(file, 0)
		}
		p := New(Options{IndexBase: ix, Home: t.TempDir(), LookupEnv: func(string) (string, bool) { return "", false }})
		if !p.Stopped() {
			t.Errorf("%s: not stopped", bad)
		}
		for name, err := range map[string]error{"Stop": p.Stop(false), "Use it again": p.Stop(true), "Choose": p.ChooseContext("")} {
			if err == nil || !strings.Contains(err.Error(), "access.json") {
				t.Errorf("%s: %s not refused: %v", bad, name, err)
			}
		}
		if !p.Stopped() {
			t.Errorf("%s: a refused change moved it", bad)
		}
		os.Chmod(file, 0o644)
		if b, _ := os.ReadFile(file); string(b) != held {
			t.Errorf("%s: written over: %s", bad, b)
		}
		os.WriteFile(file, []byte(`{}`), 0o644)
		if p.Stopped() {
			t.Errorf("%s: still stopped once it reads", bad)
		}
		if err := p.Stop(true); err != nil {
			t.Errorf("%s: once it reads: %v", bad, err)
		}
	}
}
