package libraries

import (
	"os"
	"path/filepath"
	"testing"
)

// ListRead says where a list List reads could not be read: the libraries
// added here, or a person's own, so that a library missing from the list
// is not taken for one removed.
func TestListReadSaysWhereAListWasNotRead(t *testing.T) {
	noRoot(t)
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	os.MkdirAll(ix, 0o755)
	for _, auth := range []bool{false, true} {
		r := New(Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, AuthEnabled: auth, Getenv: func(string) string { return "" }})
		if !r.ListRead(ViewerOf("ann")) || !r.ListRead(Deployment) {
			t.Fatalf("auth %v: with no lists at all", auth)
		}
		added := filepath.Join(ix, "libraries.json")
		os.WriteFile(added, []byte(heldLibs), 0)
		if r.ListRead(ViewerOf("ann")) {
			t.Errorf("auth %v: the added libraries not read", auth)
		}
		os.Chmod(added, 0o600)
		if !r.ListRead(ViewerOf("ann")) {
			t.Errorf("auth %v: the added libraries read again", auth)
		}
		mine := r.Users().fileFor("ann")
		os.MkdirAll(filepath.Dir(mine), 0o700)
		os.WriteFile(mine, []byte(`[{"id":"home","label":"Home"}]`), 0)
		if r.ListRead(ViewerOf("ann")) {
			t.Errorf("auth %v: ann's own not read", auth)
		}
		if !r.ListRead(ViewerOf("bob")) {
			t.Errorf("auth %v: bob's lists all read", auth)
		}
		os.Remove(mine)
		os.Remove(added)
	}
}
