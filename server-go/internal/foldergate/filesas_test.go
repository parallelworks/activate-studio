package foldergate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// filesAsCallers are the functions that may call search's FilesAs or kb's
// FilesAsPerson: a download's check of its files (kb folderzip.go), which
// reads each file it then sends as the person too, and the libraries
// track's function that is FilesAsPerson. Their verdicts are the person's
// account's word: anything else that took them would let it unlock what
// the Studio holds (the rule at the top of gate.go).
var filesAsCallers = map[string]bool{
	"kb/folderzip.go:Module.filesAsPerson":     true,
	"libapi/asperson.go:Service.filesAsPerson": true,
}

func TestFilesAsIsForDownloadsAlone(t *testing.T) {
	root := filepath.Join("..")
	fset := token.NewFileSet()
	var got []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) > 0 {
				ty := fn.Recv.List[0].Type
				if s, ok := ty.(*ast.StarExpr); ok {
					ty = s.X
				}
				if id, ok := ty.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				callee := ""
				switch x := c.Fun.(type) {
				case *ast.Ident:
					callee = x.Name
				case *ast.SelectorExpr:
					callee = x.Sel.Name
				}
				if callee == "FilesAs" || callee == "FilesAsPerson" {
					got = append(got, filepath.ToSlash(rel)+":"+name)
				}
				return true
			})
		}
		return nil
	})
	sort.Strings(got)
	seen := map[string]bool{}
	for _, g := range got {
		seen[g] = true
		if !filesAsCallers[g] {
			t.Errorf("%s calls FilesAs: its verdicts are for downloads alone", g)
		}
	}
	for g := range filesAsCallers {
		if !seen[g] {
			t.Errorf("%s no longer calls FilesAs: take it out of filesAsCallers", g)
		}
	}
}
