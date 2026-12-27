//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// -r takes piko's session ID, the chat's ID, or the page's whole address.
func TestPikoIDOf(t *testing.T) {
	for in, want := range map[string]string{
		"20261227-094828-aebf76fe":                                         "20261227-094828-aebf76fe",
		"0b0ec750-1c2d-4e5f-8a9b-0c1d2e3f4a5b":                             "0b0ec750-1c2d-4e5f-8a9b-0c1d2e3f4a5b",
		"http://127.0.0.1:4180/#chat=0b0ec750-1c2d-4e5f-8a9b-0c1d2e3f4a5b": "0b0ec750-1c2d-4e5f-8a9b-0c1d2e3f4a5b",
		" https://studio.example.org/x/#chat=0b0ec750-1c2d \n":             "0b0ec750-1c2d",
		"#chat=0b0ec750-1c2d":                                              "0b0ec750-1c2d",
	} {
		if got := pikoIDOf(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// chatsBed is an opened Studio's data folder with a record of chats.
func chatsBed(t *testing.T) string {
	t.Helper()
	base := filepath.Join(t.TempDir(), "index")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(base, state.MarkerName), []byte("{}"), 0o600)
	chats := `[
 {"id":"c-piko","title":"a","messages":[{"id":"m1","role":"user","content":"hi"}],"pwcode":{"site":"local","session":"20261227-094828-aebf76fe","createdAt":"x","endpoint":"stand"}},
 {"id":"c-studio","title":"b","messages":[{"id":"m1","role":"user","content":"hi"},{"id":"a1","role":"assistant","content":"hello"}]},
 {"id":"c-refused","title":"e","engine":"pwcode","messages":[{"id":"m1","role":"user","content":"hi","unsent":true,"refused":"piko is not installed on this computer."}]},
 {"id":"c-new","title":"f","messages":[{"id":"m1","role":"user","content":"hi"}]},
 {"id":"c-relay","title":"c","messages":[],"pwcode":{"site":"relay:m-123","relay":true,"session":"s-far","machine":"m-123","machineName":"lab-box","createdAt":"x"}},
 {"id":"c-cluster","title":"d","messages":[],"pwcode":{"site":"cluster-a","session":"s-cluster","createdAt":"x"}}
]`
	if err := os.WriteFile(filepath.Join(base, "conversations.json"), []byte(chats), 0o600); err != nil {
		t.Fatal(err)
	}
	return base
}

// A chat's session is found in the Studio's record of chats, read only;
// a chat the Studio answered, one piko has not answered in yet (its only
// message refused, or nothing answered it), and one whose session is on
// another machine each get their own line; one not there is told apart.
func TestPikoChatSession(t *testing.T) {
	base := chatsBed(t)
	file := filepath.Join(base, "conversations.json")
	before, _ := os.Stat(file)
	if s, err := pikoChatSession(base, "c-piko"); err != nil || s != "20261227-094828-aebf76fe" {
		t.Errorf("piko's chat: %q %v", s, err)
	}
	for id, want := range map[string]string{
		"c-studio":  "This chat was answered by the Studio, not by piko.",
		"c-refused": "piko has not answered in this chat yet, so there is nothing to continue. Send a message in it in the Studio, or start piko with `activate-studio piko`.",
		"c-new":     "piko has not answered in this chat yet, so there is nothing to continue. Send a message in it in the Studio, or start piko with `activate-studio piko`.",
		"c-relay":   "This chat's piko session (s-far) is on lab-box, not on this computer, so it is not opened here.",
		"c-cluster": "This chat's piko session (s-cluster) is on cluster-a, not on this computer, so it is not opened here.",
	} {
		if _, err := pikoChatSession(base, id); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", id, err, want)
		}
	}
	if _, err := pikoChatSession(base, "20261227-094828-aebf76fe"); !errors.Is(err, errNoSuchChat) {
		t.Errorf("a session's ID is no chat's: %v", err)
	}
	if _, err := pikoChatSession(t.TempDir(), "c-piko"); !errors.Is(err, errNoSuchChat) {
		t.Errorf("no record of chats: %v", err)
	}
	after, _ := os.Stat(file)
	if !after.ModTime().Equal(before.ModTime()) || after.Mode() != before.Mode() {
		t.Error("the record of chats was changed")
	}
	if es, _ := os.ReadDir(base); len(es) != 2 {
		t.Errorf("it wrote into the data: %v", es)
	}
}

// Given a chat's ID or the page's address, the command says why a chat of
// the Studio's is not opened, in one line, before it looks for piko.
func TestPikoSaysWhyAChatIsNotOpened(t *testing.T) {
	base := chatsBed(t)
	t.Setenv("INDEX_BASE", base)
	t.Setenv("STUDIO_PROJECT_ROOT", filepath.Dir(base))
	t.Setenv("STUDIO_PIKO_TERMINAL_ENV", "")
	t.Setenv("STUDIO_PIKO_COMMAND", "")
	t.Setenv("STUDIO_PIKO_FROM_WINDOW", "")
	t.Setenv("PW_CLI", filepath.Join(base, "no-pw"))
	for arg, want := range map[string]string{
		"c-studio":                            "This chat was answered by the Studio, not by piko.",
		"c-refused":                           "piko has not answered in this chat yet, so there is nothing to continue. Send a message in it in the Studio, or start piko with `activate-studio piko`.",
		"http://127.0.0.1:4180/#chat=c-relay": "This chat's piko session (s-far) is on lab-box, not on this computer, so it is not opened here.",
	} {
		var errOut strings.Builder
		code := runPiko([]string{"-r", arg}, strings.NewReader(""), io.Discard, &errOut)
		if code != 1 || strings.TrimSpace(errOut.String()) != want {
			t.Errorf("%s: exit %d, %q", arg, code, errOut.String())
		}
	}
}

// TestHelperPikoChild stands in for studio-server piko in
// TestPikoRunsAsAChild: it runs the stand-in pw named in PIKO_CHILD as
// runPikoChild does, and exits with what that returns.
func TestHelperPikoChild(t *testing.T) {
	pw := os.Getenv("PIKO_CHILD")
	if pw == "" {
		t.Skip("run by TestPikoRunsAsAChild")
	}
	code, err := runPikoChild(pw, []string{pw}, os.Environ())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	os.Exit(code)
}

// piko on the endpoint daemon runs as a child: its exit code is the
// command's, 128 and the signal's number where a signal ended it; SIGTERM
// and SIGHUP sent to the command reach piko; Ctrl+C sent to the command
// alone does not end it before piko; and nothing is left once it ends.
func TestPikoRunsAsAChild(t *testing.T) {
	dir := t.TempDir()
	stand := filepath.Join(dir, "pw")
	// The stand-in writes its PID, then does as PIKO_DO says.
	script := `#!/bin/sh
echo $$ > "$PIKO_DIR/pid"
trap 'echo TERM > "$PIKO_DIR/got"; exit 7' TERM
trap 'echo HUP > "$PIKO_DIR/got"; exit 8' HUP
case "$PIKO_DO" in
exit3) exit 3 ;;
killed) kill -KILL $$ ;;
*) i=0; while [ $i -lt 100 ]; do sleep 0.1; i=$((i+1)); [ -f "$PIKO_DIR/stop" ] && exit 5; done; exit 9 ;;
esac
`
	if err := os.WriteFile(stand, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(do string, send func(p *os.Process)) (int, string) {
		t.Helper()
		os.Remove(filepath.Join(dir, "pid"))
		os.Remove(filepath.Join(dir, "got"))
		os.Remove(filepath.Join(dir, "stop"))
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperPikoChild$", "-test.count=1")
		cmd.Env = append(os.Environ(), "PIKO_CHILD="+stand, "PIKO_DIR="+dir, "PIKO_DO="+do)
		// Its own process group, so a signal for the group stays in the test.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var pid int
		for i := 0; i < 100 && pid == 0; i++ {
			time.Sleep(50 * time.Millisecond)
			b, _ := os.ReadFile(filepath.Join(dir, "pid"))
			fmt.Sscan(string(b), &pid)
		}
		if send != nil {
			send(cmd.Process)
		}
		cmd.Wait()
		got, _ := os.ReadFile(filepath.Join(dir, "got"))
		if pid != 0 && syscall.Kill(pid, 0) == nil {
			t.Errorf("%s: the stand-in pw (%d) is left behind", do, pid)
			syscall.Kill(pid, syscall.SIGKILL)
		}
		return cmd.ProcessState.ExitCode(), strings.TrimSpace(string(got))
	}
	if code, _ := run("exit3", nil); code != 3 {
		t.Errorf("exit code %d, want 3", code)
	}
	if code, _ := run("killed", nil); code != 128+9 {
		t.Errorf("ended by SIGKILL: exit code %d, want 137", code)
	}
	for _, c := range []struct {
		sig  syscall.Signal
		got  string
		code int
	}{{syscall.SIGTERM, "TERM", 7}, {syscall.SIGHUP, "HUP", 8}} {
		code, got := run("wait", func(p *os.Process) { p.Signal(c.sig) })
		if got != c.got || code != c.code {
			t.Errorf("%v to the command: piko got %q, exit %d; want %q, %d", c.sig, got, code, c.got, c.code)
		}
	}
	// Ctrl+C reaches piko by the terminal's process group; sent to the
	// command alone, it does not end the command before piko.
	code, got := run("wait", func(p *os.Process) {
		p.Signal(syscall.SIGINT)
		p.Signal(syscall.SIGQUIT)
		time.Sleep(300 * time.Millisecond)
		os.WriteFile(filepath.Join(dir, "stop"), nil, 0o600)
	})
	if code != 5 || got != "" {
		t.Errorf("Ctrl+C and Ctrl+\\ to the command alone: exit %d, piko got %q; want 5 and nothing", code, got)
	}
}
