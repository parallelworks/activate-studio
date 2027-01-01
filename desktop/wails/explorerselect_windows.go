package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// selectScript selects the file in the Explorer window explorer.exe
// /select, opened: on Windows 11 that command only puts the focus on it,
// where the Finder's reveal on a Mac selects it. It waits up to ten seconds
// for the window, through the shell's list of its windows. SelectItem's 29:
// select, deselect the rest, scroll to it, focus it.
const selectScript = `$d = $env:STUDIO_REVEAL_DIR; $n = $env:STUDIO_REVEAL_NAME
$shell = New-Object -ComObject Shell.Application
for ($i = 0; $i -lt 50; $i++) {
  foreach ($w in @($shell.Windows())) {
    try {
      if ($w.Document.Folder.Self.Path -eq $d) {
        $item = $w.Document.Folder.ParseName($n)
        if ($item) { $w.Document.SelectItem($item, 29); exit 0 }
      }
    } catch { }
  }
  Start-Sleep -Milliseconds 200
}
exit 1`

// selectInExplorer runs selectScript in a PowerShell without a window. The
// shell does it in Explorer's own window: a call made in this process (such
// as SHOpenFolderAndSelectItems) opens that window hidden, since the
// window or server runs hidden and the shell takes its startup show state.
func selectInExplorer(path string) {
	ps := "powershell.exe"
	if root := os.Getenv("SystemRoot"); root != "" {
		ps = filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", selectScript)
	cmd.Env = append(os.Environ(), "STUDIO_REVEAL_DIR="+filepath.Dir(path), "STUDIO_REVEAL_NAME="+filepath.Base(path))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	_ = cmd.Run()
}
