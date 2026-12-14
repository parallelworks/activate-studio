package dataless

import (
	"os"
	"path/filepath"
	"testing"
)

// A folder in ~/Library/CloudStorage or iCloud Drive's folder, or a link
// to one, is a cloud storage folder; the folder that holds them is not.
func TestCloudFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	od := filepath.Join(home, "Library", "CloudStorage", "OneDrive-Contoso")
	ic := filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs")
	plain := filepath.Join(home, "Documents")
	for _, d := range []string{filepath.Join(od, "Reports"), ic, plain} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "OneDrive")
	if err := os.Symlink(od, link); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{
		od: true, filepath.Join(od, "Reports"): true, ic: true, link: true,
		filepath.Join(home, "Library", "CloudStorage"): false, plain: false, home: false,
		filepath.Join(home, "Library", "CloudStorageX"): false,
	} {
		if got := CloudFolder(p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}
