//go:build windows

package updates

// The Windows swap: the app is one folder that holds the window's program,
// and Windows keeps a running program's file locked, so neither the folder
// nor the program in it can be replaced while the app runs. The update is
// unpacked and checked beside the folder (.ACTIVATE Studio.new); a
// PowerShell helper outside it waits for the window and this server to end,
// moves the old folder aside, moves the new one in, and starts it.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

func (u *Updater) swapWindows(p *prepared) error {
	app, next, prev := u.installRoot(), u.beside("new"), u.beside("previous")
	if !isFile(filepath.Join(next, windowsExe)) {
		return refuse("The new app has no %s.", windowsExe)
	}
	if err := os.MkdirAll(u.UpdatesDir(), 0o755); err != nil {
		return err
	}
	_ = writeJSON(u.inUpdates("swap.json"), map[string]string{"from": p.From, "to": p.Version, "at": state.ISO(time.Now())})
	script := u.inUpdates("swap.ps1")
	body := swapScript(swapPaths{
		App: app, New: next, Prev: prev,
		Exe:      filepath.Join(app, windowsExe),
		ShellPID: os.Getppid(),
		Updates:  u.UpdatesDir(),
	})
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-WindowStyle", "Hidden", "-File", script)
	cmd.Dir = u.UpdatesDir()
	// The helper has no console, so PowerShell's own errors (a script it
	// cannot read, a command that fails outside a try) go here.
	errLog, err := os.Create(u.inUpdates("swap.err"))
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = errLog, errLog
	// detachHelper puts it outside this server's job object, which ends with
	// the window; it must outlive both.
	detachHelper(cmd)
	if err := cmd.Start(); err != nil {
		_ = errLog.Close()
		return fmt.Errorf("the update could not be finished after the app closes: %w", err)
	}
	_ = errLog.Close()
	u.log(fmt.Sprintf("update: the helper that swaps the app once it quits is running (pid %d)", cmd.Process.Pid))
	go func() { _ = cmd.Wait() }()
	return nil
}

type swapPaths struct {
	App, New, Prev, Exe string
	ShellPID            int
	Updates             string
}

// psQuote is a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func swapScript(p swapPaths) string {
	return fmt.Sprintf(`# Written by ACTIVATE Studio's updater: replace the app once it has quit.
# The window's program and this server are locked while they run, so the
# folder can only be renamed after both have ended.
$ErrorActionPreference = 'Continue'
$app = %s
$new = %s
$prev = %s
$exe = %s
$updates = %s
$shellPid = %d

# What this helper did, for the log a person can read if the update did not
# open: it runs with no window and no console.
$log = Join-Path $updates 'swap.log'
function Say($m) { Add-Content -LiteralPath $log -Value ("{0} {1}" -f (Get-Date -Format 'HH:mm:ss.fff'), $m) -ErrorAction SilentlyContinue }
Say "start: $app, waiting for the window ($shellPid)"

# The window, which is this server's parent; it quits once the server exits.
for ($i = 0; $i -lt 600; $i++) {
  if (-not (Get-Process -Id $shellPid -ErrorAction SilentlyContinue)) { break }
  Start-Sleep -Milliseconds 200
}
Say "the window ($shellPid) has ended"

# Windows can take a moment after a process ends to let go of its program.
$swapped = $false
for ($i = 0; $i -lt 600; $i++) {
  try {
    if (Test-Path -LiteralPath $prev) { Remove-Item -LiteralPath $prev -Recurse -Force -ErrorAction Stop }
    Rename-Item -LiteralPath $app -NewName (Split-Path -Leaf $prev) -ErrorAction Stop
    $swapped = $true
    Say "moved $app aside to $prev"
    break
  } catch {
    if ($i -eq 0 -or $i -eq 60 -or $i -eq 300) { Say "try $($i + 1): $($_.Exception.Message)" }
    Start-Sleep -Milliseconds 500
  }
}
# A swap that did not happen leaves the app as it was: the marks an update
# writes go too, so the next start does not take the old copy for a new one.
function Undo {
  Remove-Item -LiteralPath $new -Recurse -Force -ErrorAction SilentlyContinue
  foreach ($f in @('pending.json', 'relaunch.json', 'swap.json', 'swap.ps1')) {
    Remove-Item -LiteralPath (Join-Path $updates $f) -Force -ErrorAction SilentlyContinue
  }
}
if (-not $swapped) {
  # Nothing changed: the app still runs from its folder, and the update is
  # tried again next time.
  Say "the app could not be moved aside; the update is not installed"
  Undo
  exit 1
}
try {
  Rename-Item -LiteralPath $new -NewName (Split-Path -Leaf $app) -ErrorAction Stop
  Say "moved $new to $app"
} catch {
  Say "the new copy could not be moved in: $($_.Exception.Message)"
  Rename-Item -LiteralPath $prev -NewName (Split-Path -Leaf $app) -ErrorAction SilentlyContinue
  Undo
  exit 1
}

# The new app is not the self test's copy: its own window, not a test's.
Get-ChildItem env: | Where-Object { $_.Name -like 'STUDIO_SHELL_TEST*' } |
  ForEach-Object { Remove-Item -Path ('env:' + $_.Name) -ErrorAction SilentlyContinue }
# pending.json and relaunch.json stay: the new server's Start reads them, as
# on the other platforms, to log the version that is running and to retire
# the copy this swap replaces. The journal this helper wrote goes.
Remove-Item -LiteralPath (Join-Path $updates 'swap.json') -Force -ErrorAction SilentlyContinue
# The copy just moved aside stays until the new server has run a minute and
# removes it (retire.go), as on the other platforms.
try {
  Start-Process -FilePath $exe -WorkingDirectory $app -ErrorAction Stop
  Say "opened $exe"
} catch {
  Say "the new app could not be opened: $($_.Exception.Message)"
}
Remove-Item -LiteralPath (Join-Path $updates 'swap.ps1') -Force -ErrorAction SilentlyContinue
`, psQuote(p.App), psQuote(p.New), psQuote(p.Prev), psQuote(p.Exe), psQuote(p.Updates), p.ShellPID)
}
