//go:build windows

package updates

// The Windows swap: the app is one folder that holds the window's program,
// and Windows keeps a running program's file locked, so neither the folder
// nor the program in it can be replaced while the app runs. The update is
// unpacked and checked beside the folder (.ACTIVATE Studio.new); a
// PowerShell helper outside it waits for the window, the background server
// that runs this server and this server to end, moves the old folder aside,
// moves the new one in, and starts it: the window again if one was open,
// else the background server alone.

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
	// the background server; it must outlive both.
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
	// Tries is how many times, half a second apart, the app's folder is
	// tried to move aside (600, five minutes, when 0).
	Tries int
}

// psQuote is a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func swapScript(p swapPaths) string {
	if p.Tries <= 0 {
		p.Tries = 600
	}
	return fmt.Sprintf(`# Written by ACTIVATE Studio's updater: replace the app once it has quit.
# The window's program, the background server's (the same program) and this
# server are locked while they run, so the folder can only be renamed after
# all of them have ended.
$ErrorActionPreference = 'Continue'
$app = %s
$new = %s
$prev = %s
$exe = %s
$updates = %s
$shellPid = %d
$tries = %d

# What this helper did, for the log a person can read if the update did not
# open: it runs with no window and no console.
$log = Join-Path $updates 'swap.log'
function Say($m) { Add-Content -LiteralPath $log -Value ("{0} {1}" -f (Get-Date -Format 'HH:mm:ss.fff'), $m) -ErrorAction SilentlyContinue }
Say "start: $app, waiting for $shellPid"

# Programs running from the app's folder, the window and the background
# server among them. Another user's show no path to this one.
function FromApp {
  @(Get-CimInstance Win32_Process -ErrorAction SilentlyContinue | Where-Object {
      $_.ExecutablePath -and $_.ExecutablePath.StartsWith($app + '\', [StringComparison]::OrdinalIgnoreCase)
    })
}

# This server's parent: the background server (or, without one, the window),
# which ends once the server exits; the window quits on the update's word.
for ($i = 0; $i -lt 600; $i++) {
  if (-not (Get-Process -Id $shellPid -ErrorAction SilentlyContinue)) { break }
  Start-Sleep -Milliseconds 200
}
Say "$shellPid has ended"
for ($i = 0; $i -lt 240; $i++) {
  $left = @(FromApp)
  if ($left.Count -eq 0) { break }
  if ($i -eq 0 -or $i -eq 120) { Say ("still running from the app: " + (($left | ForEach-Object { "$($_.ProcessId) $($_.Name)" }) -join ', ')) }
  Start-Sleep -Milliseconds 500
}
# A window that was open left this note as it quit: it is opened again after
# the swap. With none, only the background server starts again.
$note = Join-Path $updates 'open-window'
$hadWindow = Test-Path -LiteralPath $note
Remove-Item -LiteralPath $note -Force -ErrorAction SilentlyContinue
Say "a window was open: $hadWindow"

# Windows can take a moment after a process ends to let go of its program.
$swapped = $false
for ($i = 0; $i -lt $tries; $i++) {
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
# The app in its folder, whichever copy that is now: the window again if one
# was open, else the background server alone, as it ran before the update.
function Start-App {
  # Not the self test's copy: its own window, not a test's.
  Get-ChildItem env: | Where-Object { $_.Name -like 'STUDIO_SHELL_TEST*' } |
    ForEach-Object { Remove-Item -Path ('env:' + $_.Name) -ErrorAction SilentlyContinue }
  try {
    if ($hadWindow) {
      Start-Process -FilePath $exe -WorkingDirectory $app -ErrorAction Stop
      Say "opened $exe"
    } else {
      Start-Process -FilePath $exe -ArgumentList '--background' -WorkingDirectory $updates -ErrorAction Stop
      Say "started $exe --background"
    }
  } catch {
    Say "the app could not be opened: $($_.Exception.Message)"
  }
}
# A swap that did not happen leaves the app as it was, and running again as
# it was: the marks an update writes go too, so the next start does not take
# the old copy for a new one.
function Undo {
  Remove-Item -LiteralPath $new -Recurse -Force -ErrorAction SilentlyContinue
  foreach ($f in @('pending.json', 'relaunch.json', 'swap.json', 'swap.ps1')) {
    Remove-Item -LiteralPath (Join-Path $updates $f) -Force -ErrorAction SilentlyContinue
  }
  Start-App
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

# pending.json and relaunch.json stay: the new server's Start reads them, as
# on the other platforms, to log the version that is running and to retire
# the copy this swap replaces. The journal this helper wrote goes.
Remove-Item -LiteralPath (Join-Path $updates 'swap.json') -Force -ErrorAction SilentlyContinue
# The copy just moved aside stays until the new server has run a minute and
# removes it (retire.go), as on the other platforms.
Start-App
Remove-Item -LiteralPath (Join-Path $updates 'swap.ps1') -Force -ErrorAction SilentlyContinue
`, psQuote(p.App), psQuote(p.New), psQuote(p.Prev), psQuote(p.Exe), psQuote(p.Updates), p.ShellPID, p.Tries)
}
