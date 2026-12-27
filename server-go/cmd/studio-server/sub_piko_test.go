//go:build unix

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// -r ID, --resume ID and --resume=ID name the chat, -r alone piko's list;
// the rest goes to piko in its order.
func TestPikoArgs(t *testing.T) {
	for _, c := range []struct {
		args []string
		id   string
		rest []string
	}{
		{nil, "", nil},
		{[]string{"-r", "abc"}, "abc", nil},
		{[]string{"--model", "m", "--resume", "abc", "-p", "hi"}, "abc", []string{"--model", "m", "-p", "hi"}},
		{[]string{"--resume=abc", "x"}, "abc", []string{"x"}},
		{[]string{"-r"}, "pick", nil},
		{[]string{"-r", "--model", "m"}, "pick", []string{"--model", "m"}},
		{[]string{"-r", "latest"}, "latest", nil},
	} {
		id, rest := pikoArgs(c.args)
		if id != c.id || !slices.Equal(rest, c.rest) {
			t.Errorf("%q: %q %q", c.args, id, rest)
		}
	}
}

// Only the account that owns the data of a Studio of one, opened once,
// opens its chats; each refusal says why in one line.
func TestPikoWhose(t *testing.T) {
	base := filepath.Join(t.TempDir(), "index")
	cfg := config.Config{IndexBase: base}
	me := os.Geteuid()
	says := func(off string, euid int, want string) {
		t.Helper()
		got := pikoWhose(cfg, off, euid)
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) || strings.Contains(got, "\n") {
			t.Errorf("%q as %d: %q, want %q", off, euid, got, want)
		}
	}
	says("", me, "not been opened")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	says("", me, "not been opened")
	os.WriteFile(filepath.Join(base, state.MarkerName), []byte("{}"), 0o600)
	says("", me, "")
	says(platform.PikoOffAdministrator, me, "")
	says(platform.PikoOffSignIn, me, platform.PikoOffSignIn)
	says(platform.PikoOffRoot, me, platform.PikoOffRoot)
	says(platform.PikoOffSystem, me, platform.PikoOffSystem)
	says(platform.PikoOffContainer, me, platform.PikoOffContainer)
	says("", me+1, "another account's")
	if es, _ := os.ReadDir(base); len(es) != 1 {
		t.Errorf("it wrote into the data: %v", es)
	}
}
