package main

// zoom_windows.go, wailswindow.go, window_windows.go, titlebar_windows.go and
// popup_windows.go reach into Wails' Windows frontend (and go-webview2) by name: the context
// value "frontend", its fields chromium (*edge.Chromium) and mainWindow
// (*Window), and the Invoke that Window gets from winc's ControlBase. Only
// Windows runs that code, so this reads Wails' source, from the module go.mod
// names, and fails when an upgrade renames any of them.

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestWailsKeepsWhatZoomReaches(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v2").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	parse := func(rel string) *ast.File {
		t.Helper()
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, rel), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	fields := func(f *ast.File, typ string) map[string]string {
		got := map[string]string{}
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || ts.Name.Name != typ {
				return true
			}
			for _, fl := range ts.Type.(*ast.StructType).Fields.List {
				ty := typeSource(fl.Type)
				if len(fl.Names) == 0 {
					got[ty] = "embedded"
				}
				for _, n := range fl.Names {
					got[n.Name] = ty
				}
			}
			return false
		})
		return got
	}
	win := "internal/frontend/desktop/windows/"
	fe := fields(parse(win+"frontend.go"), "Frontend")
	if fe["chromium"] != "*edge.Chromium" || fe["mainWindow"] != "*Window" {
		t.Errorf("Frontend's fields: chromium %q, mainWindow %q; zoom_windows.go needs *edge.Chromium and *Window", fe["chromium"], fe["mainWindow"])
	}
	if w := fields(parse(win+"window.go"), "Window"); w["winc.Form"] != "embedded" {
		t.Errorf("Window does not embed winc.Form: %v", w)
	}
	if f := fields(parse(win+"winc/form.go"), "Form"); f["ControlBase"] != "embedded" {
		t.Errorf("winc.Form does not embed ControlBase: %v", f)
	}
	invoke := false
	ast.Inspect(parse(win+"winc/controlbase.go"), func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if ok && fd.Name.Name == "Invoke" && fd.Recv != nil && typeSource(fd.Recv.List[0].Type) == "*ControlBase" &&
			len(fd.Type.Params.List) == 1 && typeSource(fd.Type.Params.List[0].Type) == "func()" &&
			fd.Type.Results != nil && typeSource(fd.Type.Results.List[0].Type) == "bool" {
			invoke = true
		}
		return !invoke
	})
	if !invoke {
		t.Error("winc's ControlBase has no Invoke(func()) bool")
	}
	src, err := os.ReadFile(filepath.Join(dir, "internal", "app", "app_production.go"))
	if err != nil || !strings.Contains(string(src), `context.WithValue(ctx, "frontend", appFrontend)`) {
		t.Error(`the runtime's context no longer holds the frontend as "frontend"`)
	}

	// window_windows.go: the window's Handle, a uintptr (winc's HWND is an
	// alias of it), for its placement.
	handle := false
	ast.Inspect(parse(win+"winc/controlbase.go"), func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if ok && fd.Name.Name == "Handle" && fd.Recv != nil && typeSource(fd.Recv.List[0].Type) == "*ControlBase" &&
			fd.Type.Params.NumFields() == 0 && fd.Type.Results != nil && typeSource(fd.Type.Results.List[0].Type) == "w32.HWND" {
			handle = true
		}
		return !handle
	})
	if !handle {
		t.Error("winc's ControlBase has no Handle() w32.HWND")
	}
	typedef, _ := os.ReadFile(filepath.Join(dir, win, "winc", "w32", "typedef.go"))
	if !regexp.MustCompile(`(?m)^\s*HWND\s*=\s*HANDLE\b`).Match(typedef) || !regexp.MustCompile(`(?m)^\s*HANDLE\s*=\s*uintptr\b`).Match(typedef) {
		t.Error("w32.HWND is no longer an alias of uintptr")
	}
	// titlebar_windows.go: Wails applies Options.Windows.CustomTheme, read
	// from the options at each activation, and SetTheme applies it again.
	theme, _ := os.ReadFile(filepath.Join(dir, win, "theme.go"))
	if !strings.Contains(string(theme), "customTheme = winOptions.CustomTheme") || !strings.Contains(string(theme), "SetTitleBarColour(w.Handle(), customTheme.LightModeTitleBar)") {
		t.Error("Wails' UpdateTheme no longer reads the caption colors from Options.Windows.CustomTheme")
	}

	// window_windows.go clears go-webview2's one answer for every permission
	// (globalPermission), which Wails sets, so the per-kind answers apply.
	// Only the Windows build imports go-webview2, so elsewhere it may not
	// be in the module cache yet: go mod download fetches it and names its
	// folder.
	out, err = exec.Command("go", "mod", "download", "-json", "github.com/wailsapp/go-webview2").Output()
	var mod struct{ Dir string }
	if err != nil || json.Unmarshal(out, &mod) != nil || mod.Dir == "" {
		t.Skipf("go mod download github.com/wailsapp/go-webview2: %v %s", err, out)
	}
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(mod.Dir, "pkg", "edge", "chromium.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	c := fields(f, "Chromium")
	if c["globalPermission"] != "*CoreWebView2PermissionState" {
		t.Errorf("go-webview2's Chromium.globalPermission is %q; window_windows.go clears a *CoreWebView2PermissionState", c["globalPermission"])
	}
	// popup_windows.go gives a pop-up's Chromium its window (hwnd), waits for
	// its web view (inited) and hands that web view (webview) to the
	// request; it finds the events by their methods in the web view's and
	// the controller's tables.
	if c["hwnd"] != "uintptr" || c["inited"] != "uintptr" || c["webview"] != "*ICoreWebView2" {
		t.Errorf("go-webview2's Chromium: hwnd %q, inited %q, webview %q; popup_windows.go needs uintptr, uintptr, *ICoreWebView2", c["hwnd"], c["inited"], c["webview"])
	}
	cw, err := parser.ParseFile(token.NewFileSet(), filepath.Join(mod.Dir, "pkg", "edge", "corewebview2.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	vt := fields(cw, "iCoreWebView2Vtbl")
	if wv := fields(cw, "ICoreWebView2"); wv["vtbl"] != "*iCoreWebView2Vtbl" || vt["AddNewWindowRequested"] != "ComProc" || vt["AddWindowCloseRequested"] != "ComProc" {
		t.Errorf("go-webview2's ICoreWebView2 table: AddNewWindowRequested %q, AddWindowCloseRequested %q", vt["AddNewWindowRequested"], vt["AddWindowCloseRequested"])
	}
	ctl, err := parser.ParseFile(token.NewFileSet(), filepath.Join(mod.Dir, "pkg", "edge", "ICoreWebView2Controller.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if v := fields(ctl, "_ICoreWebView2ControllerVtbl"); v["Close"] != "ComProc" || v["PutZoomFactor"] != "ComProc" {
		t.Errorf("go-webview2's controller table: Close %q, PutZoomFactor %q", v["Close"], v["PutZoomFactor"])
	}
}

// typeSource is a type expression as source: *edge.Chromium, func(), bool.
func typeSource(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return "*" + typeSource(x.X)
	case *ast.SelectorExpr:
		return typeSource(x.X) + "." + x.Sel.Name
	case *ast.FuncType:
		if x.Params.NumFields() == 0 && x.Results.NumFields() == 0 {
			return "func()"
		}
	}
	return "?"
}
