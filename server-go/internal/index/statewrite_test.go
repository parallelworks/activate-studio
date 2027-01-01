package index

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// stateWriters are the functions that may write, move or remove the sync
// state's files of the main library, each for a reason.
var stateWriters = map[string]string{
	"writePlain":         "the one writer, as main writes them, without the folders' permissions (writeSyncState)",
	"saveNextSync":       "the state of a tree built apart, in sync-next, through writePlain or sealedWrite",
	"settleNextSync":     "puts sync-next's state, sealed with it, in place at the start that uses its tree",
	"ReconcileFolder":    "puts a main folder's state aside with its tree and seal, and brings it back, whole",
	"reconcileProtected": "the same, beside the protected tree",
	"Reset":              "removes the whole index of the main folder at once",
}

// The sync state's files in INDEX_BASE are written by writeSyncState
// alone, which seals them with the tree they are of where the folders'
// permissions are on: a new writer elsewhere would leave a state its seal
// does not name, and the next start would build the index again whole.
// This fails on one.
func TestOneWriterOfTheSyncState(t *testing.T) {
	writes := map[string]bool{"WriteFile": true, "Rename": true, "Create": true, "OpenFile": true, "CreateTemp": true,
		"Remove": true, "RemoveAll": true, "Truncate": true, "WriteDepthRecord": true, "Save": true, "moveTree": true, "rmTree": true}
	names := []string{"SweepState", "DepthState", "CtimePath(", "InoPath(", "sweep-state", "index-depth", "SyncStateFiles", "nextSyncDir"}
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var found []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch c := call.Fun.(type) {
				case *ast.Ident:
					name = c.Name
				case *ast.SelectorExpr:
					name = c.Sel.Name
				}
				if !writes[name] {
					return true
				}
				text := string(src[fset.Position(call.Pos()).Offset:fset.Position(call.End()).Offset])
				for _, w := range names {
					if strings.Contains(text, w) {
						if _, ok := stateWriters[fn.Name.Name]; !ok {
							found = append(found, fmt.Sprintf("%s: %s: %s", fset.Position(call.Pos()), fn.Name.Name, text))
						}
						break
					}
				}
				return true
			})
		}
	}
	sort.Strings(found)
	for _, f := range found {
		t.Errorf("writes the sync state outside writeSyncState: %s", f)
	}
}
