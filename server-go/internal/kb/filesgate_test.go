package kb

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/links"
)

// Every change Files makes is to the shared library, so each asks the gate
// itself (foldergate): with the setting on or not known, a request the gate
// closed, or one it never marked, changes nothing and makes no folder; one
// it let through, and every one with the setting off, works as before.
func TestFilesAskTheGateThemselves(t *testing.T) {
	const why = "closed here for the test"
	closed := foldergate.Close(context.Background(), &foldergate.Refusal{Status: http.StatusForbidden, Reason: why})
	type op struct {
		name string
		run  func(f *Files, ctx context.Context) error
	}
	ops := []op{
		{"Move", func(f *Files, ctx context.Context) error {
			_, err := f.Move(ctx, []string{"a/one.md"}, "b", nil)
			return err
		}},
		{"Copy", func(f *Files, ctx context.Context) error {
			_, err := f.Copy(ctx, []string{"a/one.md"}, "b", nil)
			return err
		}},
		{"Rename", func(f *Files, ctx context.Context) error { _, err := f.Rename(ctx, "a/one.md", "two.md"); return err }},
		{"DeletePaths", func(f *Files, ctx context.Context) error {
			d, err := f.DeletePaths(ctx, []string{"a/one.md"}, nil)
			if err == nil && len(d.Deleted) != 1 {
				err = fmt.Errorf("deleted %v", d.Deleted)
			}
			return err
		}},
		{"DeleteFile", func(f *Files, ctx context.Context) error {
			return f.DeleteFile(ctx, "a/one.md", filepath.Join(f.Roots.KBRoot, "a/one.md"))
		}},
		{"DeleteDir", func(f *Files, ctx context.Context) error {
			return f.DeleteDir(ctx, "a", filepath.Join(f.Roots.KBRoot, "a"))
		}},
		{"TargetDir", func(f *Files, ctx context.Context) error { _, _, err := f.TargetDir(ctx, "new/folder"); return err }},
		{"Upload", func(f *Files, ctx context.Context) error {
			r := httptest.NewRequest("POST", "/", strings.NewReader("")).WithContext(ctx)
			r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			_, _, err := f.Upload(r, "new")
			if err != nil && strings.Contains(err.Error(), why) || err != nil && strings.Contains(err.Error(), "folders' permissions") {
				return err
			}
			return nil
		}},
		{"FetchURL", func(f *Files, ctx context.Context) error {
			_, _, err := f.FetchURL(ctx, "http://127.0.0.1:9/x", "new", http.DefaultClient)
			if err != nil && (strings.Contains(err.Error(), why) || strings.Contains(err.Error(), "folders' permissions")) {
				return err
			}
			return nil
		}},
	}
	for _, o := range ops {
		for _, c := range []struct {
			label  string
			on     bool
			ctx    context.Context
			refuse bool
		}{
			{"closed", true, closed, true},
			{"unmarked, on", true, context.Background(), true},
			{"let through", true, foldergate.Open(context.Background()), false},
			{"off", false, context.Background(), false},
			{"closed, off", false, closed, true},
		} {
			kbRoot, base := t.TempDir(), t.TempDir()
			os.MkdirAll(filepath.Join(kbRoot, "a"), 0o755)
			os.MkdirAll(filepath.Join(kbRoot, "b"), 0o755)
			os.WriteFile(filepath.Join(kbRoot, "a", "one.md"), []byte("x"), 0o644)
			r := Roots{KBRoot: kbRoot, IndexBase: base, IndexDir: base}
			on := c.on
			f := &Files{Roots: r, Previews: &Previews{Roots: r}, Indexer: noIndexer{}, Links: links.New(base), FoldersOn: func() bool { return on }}
			before := treeOf(kbRoot)
			err := o.run(f, c.ctx)
			after := treeOf(kbRoot)
			switch {
			case c.refuse && err == nil:
				t.Errorf("%s %s: not refused", o.name, c.label)
			case c.refuse && after != before:
				t.Errorf("%s %s: refused, but the folder changed: %s", o.name, c.label, after)
			case !c.refuse && err != nil:
				t.Errorf("%s %s: %v", o.name, c.label, err)
			}
		}
	}
}

func treeOf(root string) string {
	var b strings.Builder
	filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
		if err == nil {
			fmt.Fprintln(&b, strings.TrimPrefix(p, root), st.Mode(), st.Size())
		}
		return nil
	})
	return b.String()
}

type noIndexer struct{}

func (noIndexer) IndexDir(context.Context, string) (int64, error) { return 0, nil }
func (noIndexer) IndexRootDB(context.Context) (int64, error)      { return 0, nil }
func (noIndexer) Changed(context.Context, ...string)              {}
