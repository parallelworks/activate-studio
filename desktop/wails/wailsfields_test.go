package main

// zoom_windows.go reaches into Wails' Windows frontend by name: the context
// value "frontend", its fields chromium (*edge.Chromium) and mainWindow
// (*Window), and the Invoke that Window gets from winc's ControlBase. Only
// Windows runs that code, so this reads Wails' source, from the module go.mod
// names, and fails when an upgrade renames any of them.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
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
