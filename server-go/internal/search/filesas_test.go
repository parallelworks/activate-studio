package search

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The check FilesAs runs as the reader, here as this account: one letter
// for each path, in order, whatever the names hold.
func TestFilesAsScriptSaysWhatTheReaderMayRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	root := t.TempDir()
	w := func(rel string, mode os.FileMode) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
		os.Chmod(p, mode)
	}
	w("open.md", 0o644)
	w("line\nbreak 'quoted' \"too\".md", 0o644)
	w("-dash.md", 0o644)
	w("shut.md", 0o000)
	w("closed/in.md", 0o644)
	w("open/closed/deep/in.md", 0o644)
	os.Mkdir(filepath.Join(root, "dir"), 0o755)
	os.Mkdir(filepath.Join(root, "shutdir"), 0o300)
	os.Symlink("open.md", filepath.Join(root, "link.md"))
	os.Symlink("nowhere", filepath.Join(root, "dangling.md"))
	os.Chmod(filepath.Join(root, "closed"), 0o000)
	os.Chmod(filepath.Join(root, "open/closed"), 0o000)
	t.Cleanup(func() {
		os.Chmod(filepath.Join(root, "closed"), 0o755)
		os.Chmod(filepath.Join(root, "open/closed"), 0o755)
	})
	paths := []string{"open.md", "line\nbreak 'quoted' \"too\".md", "-dash.md", "shut.md", "closed/in.md", "closed/none.md",
		"open/closed/deep/in.md", "open/none.md", "none/deeper/x.md", "dir", "shutdir", "link.md", "dangling.md"}
	want := "rrrddddmmodrm"
	cmd := exec.Command("bash", "-c", filesAsSh, "_", root)
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	out, err := cmd.Output()
	if err != nil || string(out) != want {
		t.Fatalf("got %q (%v), want %q", out, err, want)
	}
}
