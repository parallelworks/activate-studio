package updates

// The swap helper itself, run as the updater runs it, on folders of the
// test's: with no window open it starts the background server alone, and a
// swap that cannot move the app aside leaves it as it was and starts it
// again, rather than leave nothing running until the next sign-in.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// swapFolders makes the app's folder and the update's beside it, each with a
// program that records how it was started (a .cmd file stands in for the
// app's exe; Start-Process runs it the same way), and a pid that has ended
// for the helper to wait on.
func swapFolders(t *testing.T) (swapPaths, string) {
	t.Helper()
	root := t.TempDir()
	app, next, prev, upd := filepath.Join(root, "ACTIVATE Studio"), filepath.Join(root, ".ACTIVATE Studio.new"),
		filepath.Join(root, ".ACTIVATE Studio.previous"), filepath.Join(root, "updates")
	started := filepath.Join(root, "started.txt")
	for dir, which := range map[string]string{app: "old", next: "new"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := "@echo " + which + " %*>> \"" + started + "\"\r\n"
		if err := os.WriteFile(filepath.Join(dir, "start.cmd"), []byte(cmd), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(upd, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := exec.Command("cmd.exe", "/c", "exit")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	return swapPaths{App: app, New: next, Prev: prev, Exe: filepath.Join(app, "start.cmd"),
		ShellPID: gone.Process.Pid, Updates: upd, Tries: 4}, started
}

func runSwap(t *testing.T, p swapPaths) {
	t.Helper()
	script := filepath.Join(p.Updates, "swap.ps1")
	if err := os.WriteFile(script, []byte(swapScript(p)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script).CombinedOutput()
	log, _ := os.ReadFile(filepath.Join(p.Updates, "swap.log"))
	t.Logf("helper: %v %s\nswap.log:\n%s", err, out, log)
}

// waitFor reads the started file until it has a line, or ten seconds pass:
// Start-Process returns before the program has run.
func waitFor(t *testing.T, started string) string {
	t.Helper()
	for i := 0; i < 100; i++ {
		if b, err := os.ReadFile(started); err == nil && strings.TrimSpace(string(b)) != "" {
			return strings.TrimSpace(string(b))
		}
		time.Sleep(100 * time.Millisecond)
	}
	return ""
}

func TestSwapScriptNoWindow(t *testing.T) {
	p, started := swapFolders(t)
	runSwap(t, p)
	if got := waitFor(t, started); got != "new --background" {
		t.Fatalf("with no window open, the new copy's background server alone should start: %q", got)
	}
	if _, err := os.Stat(filepath.Join(p.App, "start.cmd")); err != nil {
		t.Fatalf("the new copy is not in the app's folder: %v", err)
	}
}

func TestSwapScriptFailedSwapStartsTheAppAgain(t *testing.T) {
	p, started := swapFolders(t)
	// A file in the app's folder held open without sharing delete, as a
	// virus scanner holds one: the folder cannot be renamed.
	name, _ := windows.UTF16PtrFromString(filepath.Join(p.App, "start.cmd"))
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	runSwap(t, p)
	got := waitFor(t, started)
	windows.CloseHandle(h)
	if got != "old --background" {
		t.Fatalf("a swap that failed should start the app it left in place, its background server alone: %q", got)
	}
	if _, err := os.Stat(p.New); !os.IsNotExist(err) {
		t.Fatalf("the unpacked update should be gone after a failed swap: %v", err)
	}
}
