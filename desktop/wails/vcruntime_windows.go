package main

// The ONNX runtime that search by meaning loads (app\bin\onnxruntime.dll)
// needs Microsoft's Visual C++ runtime, which not every Windows has. Without
// it the server reports "The specified module could not be found" for search
// by meaning. Once the window is up, the shell looks for the runtime's DLLs
// and, when one is missing, offers Microsoft's download; a No is remembered.
//
// The self test runs the check only when deploy/windows/test_install.ps1
// names the DLLs to look for (STUDIO_SHELL_TEST_VCRUNTIME): "default" for
// these, or a list with a name no Windows has, which stands for a computer
// without the runtime. Its notes say what was missing and the answer.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

// vcRuntimeDLLs: the Visual C++ runtime DLLs onnxruntime.dll 1.31.0 imports,
// as deploy/windows/check_app.sh lists them for a build. The ARM64 programs
// import the exception-handling runtime from vcruntime140.dll, not from
// vcruntime140_1.dll, which is the x64 programs' (and which Visual Studio's
// arm64 folder holds in its x64 build, so the app does not carry it).
var vcRuntimeDLLs = vcRuntimeDLLsFor(runtime.GOARCH)

func vcRuntimeDLLsFor(goarch string) []string {
	if goarch == "arm64" {
		return []string{"msvcp140.dll", "msvcp140_1.dll", "vcruntime140.dll"}
	}
	return []string{"msvcp140.dll", "msvcp140_1.dll", "vcruntime140.dll", "vcruntime140_1.dll"}
}

// vcRuntimeURL: Microsoft's installer for this computer's architecture, as
// deploy/windows/install.ps1 picks it.
func vcRuntimeURL() string {
	if runtime.GOARCH == "arm64" {
		return "https://aka.ms/vs/17/release/vc_redist.arm64.exe"
	}
	return "https://aka.ms/vs/17/release/vc_redist.x64.exe"
}

func (a *App) platformStarted() { go a.checkVCRuntime() }

func (a *App) checkVCRuntime() {
	dlls := vcRuntimeDLLs
	if a.test != nil {
		switch a.cfg.TestVCRuntime {
		case "":
			return
		case "default":
		default:
			dlls = strings.Split(a.cfg.TestVCRuntime, ",")
		}
	}
	if a.cfg.Tree == "" {
		return
	}
	missing := missingDLLs(dlls, filepath.Join(a.cfg.Tree, "app", "bin"))
	declined := filepath.Join(a.cfg.DataDir, "run", "vcruntime-declined")
	if a.test != nil {
		a.test.note("vcruntime", map[string]any{"missing": missing, "declinedBefore": isFile(declined)})
	}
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
	if a.test != nil {
		a.test.note("vcruntimeAnswer", answer)
	}
	switch answer {
	case "Yes":
		wruntime.BrowserOpenURL(a.ctx, vcRuntimeURL())
	case "No":
		if os.MkdirAll(filepath.Dir(declined), 0o755) == nil {
			_ = os.WriteFile(declined, []byte(strings.Join(missing, " ")+"\n"), 0o644)
		}
	}
}

// missingDLLs: the names Windows loads from neither System32 nor appBin.
func missingDLLs(names []string, appBin string) []string {
	missing := []string{}
	for _, name := range names {
		if !systemDLL(name) && !isFile(filepath.Join(appBin, name)) {
			missing = append(missing, name)
		}
	}
	return missing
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
