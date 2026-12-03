package main

// The ONNX runtime that search by meaning loads (app\bin\onnxruntime.dll)
// needs Microsoft's Visual C++ runtime, which not every Windows has. Without
// it the server reports "The specified module could not be found" for search
// by meaning. Once the window is up, the shell looks for the runtime's DLLs
// and, when one is missing, offers Microsoft's download; a No is remembered.

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

// vcRuntimeDLLs: the Visual C++ runtime DLLs onnxruntime.dll 1.31.0 imports,
// as deploy/windows/check_app.sh lists them for a build.
var vcRuntimeDLLs = []string{"msvcp140.dll", "msvcp140_1.dll", "vcruntime140.dll", "vcruntime140_1.dll"}

const vcRuntimeURL = "https://aka.ms/vs/17/release/vc_redist.x64.exe"

func (a *App) platformStarted() { go a.checkVCRuntime() }

func (a *App) checkVCRuntime() {
	if a.test != nil || a.cfg.Tree == "" {
		return
	}
	var missing []string
	for _, name := range vcRuntimeDLLs {
		if !systemDLL(name) && !isFile(filepath.Join(a.cfg.Tree, "app", "bin", name)) {
			missing = append(missing, name)
		}
	}
	declined := filepath.Join(a.cfg.DataDir, "run", "vcruntime-declined")
	if len(missing) == 0 || isFile(declined) {
		return
	}
	// Over the window, once it is up.
	time.Sleep(2 * time.Second)
	defer holdFocus(a.cfg.FocusGuard, func(string) {})()
	answer, _ := wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{
		Type:  wruntime.QuestionDialog,
		Title: windowTitle,
		Message: "Search by meaning needs the Microsoft Visual C++ runtime, which this computer does not have (" +
			strings.Join(missing, ", ") + " is missing).\n\nDownload Microsoft's installer now? Run it, then open ACTIVATE Studio again.",
	})
	switch answer {
	case "Yes":
		wruntime.BrowserOpenURL(a.ctx, vcRuntimeURL)
	case "No":
		if os.MkdirAll(filepath.Dir(declined), 0o755) == nil {
			_ = os.WriteFile(declined, []byte(strings.Join(missing, " ")+"\n"), 0o644)
		}
	}
}

// systemDLL: Windows loads name from System32.
func systemDLL(name string) bool {
	h, err := windows.LoadLibraryEx(name, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return false
	}
	_ = windows.FreeLibrary(h)
	return true
}
