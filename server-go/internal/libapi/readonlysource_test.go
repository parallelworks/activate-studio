package libapi

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A library of a folder its owner may not write, as a read-only share or
// snapshot is: folders 0555, files 0444. gufi_dir2index gives each index
// folder its source folder's mode before the folders inside it make
// theirs, so without help everything inside a 0555 folder was left out.
func TestALibraryOfAReadOnlyFolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes in any folder")
	}
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "src", "archive")
	put(t, filepath.Join(src, "top.md"), "the top file about wombatword\n")
	put(t, filepath.Join(src, "reports", "q1.md"), "first quarter wombatword\n")
	put(t, filepath.Join(src, "reports", "deep", "inner", "q2.md"), "second quarter numbatword\n")
	put(t, filepath.Join(src, "scans", "page.md"), "a scanned page\n")
	var dirs []string
	filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		} else {
			os.Chmod(p, 0o444)
		}
		return nil
	})
	slices.Reverse(dirs)
	for _, d := range dirs {
		os.Chmod(d, 0o555)
	}
	t.Cleanup(func() { exec.Command("chmod", "-R", "u+rwx", filepath.Dir(src)).Run() })

	code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "label": "Archive", "id": "archive", "depth": "names", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, r)
	}
	l := f.waitReady("archive")
	b := l["build"].(map[string]any)
	if b["state"] != "ready" || b["files"] != 4.0 || b["dirs"] != 5.0 {
		t.Fatalf("build: %v", b)
	}
	if got := f.hits("q2", "archive"); !slices.Equal(got, []string{"reports/deep/inner/q2.md"}) {
		t.Errorf("a folder three levels inside a 0555 one: %v", got)
	}
	root := l["indexRoot"].(string)
	for _, rel := range []string{"", "reports", "reports/deep", "reports/deep/inner", "scans"} {
		if st, err := os.Stat(filepath.Join(root, rel)); err != nil || st.Mode().Perm() != 0o755 {
			t.Errorf("index folder %q: %v", rel, err)
		}
	}

	// A sync after a change indexes the folder that changed.
	inner := filepath.Join(src, "reports", "deep", "inner")
	os.Chmod(inner, 0o755)
	put(t, filepath.Join(inner, "q3.md"), "third quarter quollword\n")
	later := time.Now().Add(5 * time.Second)
	os.Chtimes(inner, later, later)
	os.Chmod(inner, 0o555)
	if changed, err := f.s.builds.sync("archive"); err != nil || !slices.Equal(changed, []string{"reports/deep/inner"}) {
		t.Fatalf("sync: %v %v", changed, err)
	}
	if got := f.hits("q3", "archive"); !slices.Equal(got, []string{"reports/deep/inner/q3.md"}) {
		t.Errorf("after the sync: %v", got)
	}

	// Deleting the library removes its index and never touches the folder.
	if code, _ := f.call("DELETE", "/api/libraries/archive", nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := os.Stat(filepath.Join(inner, "q2.md")); err != nil {
		t.Error(err)
	}
	if st, err := os.Stat(src); err != nil || st.Mode().Perm() != 0o555 {
		t.Errorf("the folder's mode changed: %v", err)
	}
}
