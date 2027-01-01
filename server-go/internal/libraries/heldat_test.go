package libraries

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// A write in a folder of the main library that its last sync kept, found
// another than the one indexed, refuses with that folder named; where
// people sign in, the way out is to ask an administrator, who rebuilds
// the index. The rest of the library, and a folder kept whose inode was
// not known, take writes.
func TestHeldWhyAtNamesTheFolder(t *testing.T) {
	for _, signIn := range []bool{false, true} {
		dir := t.TempDir()
		kb := filepath.Join(dir, "kb")
		os.MkdirAll(filepath.Join(kb, "nas"), 0o755)
		r := New(Options{KBRoot: kb, IndexBase: dir, GufiIndex: filepath.Join(dir, "gufi"), AuthEnabled: signIn, Getenv: func(string) string { return "" }})
		was := PrimaryHeld
		PrimaryHeld = func() []index.HeldFolder {
			return []index.HeldFolder{{Rel: "nas", Other: true}, {Rel: "old"}}
		}
		nas := filepath.Join(kb, "nas")
		way := "press Update index to use the folder as it is."
		if signIn {
			way = "ask an administrator to rebuild its index to use the folder as it is."
		}
		want := nas + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or " + way
		for _, rel := range []string{"nas", "nas/x.md", "/nas/deep/", "nas/../nas/y"} {
			if got := r.HeldWhyAt(PrimaryID, rel); got != want {
				t.Errorf("sign-in %v, %s: %q", signIn, rel, got)
			}
		}
		for _, rel := range []string{"", "x.md", "nasty.md", "old/x.md"} {
			if got := r.HeldWhyAt(PrimaryID, rel); got != "" {
				t.Errorf("sign-in %v, %s: %q", signIn, rel, got)
			}
		}
		if got := r.HeldWhy(PrimaryID); got != "" {
			t.Errorf("sign-in %v: the library as a whole held: %q", signIn, got)
		}
		PrimaryHeld = was
	}
	if got := NotTheFolderIndexed("/d", "Rebuild", true); got != "/d is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or ask an administrator to rebuild its index to use the folder as it is." {
		t.Fatalf("a folder library where people sign in: %q", got)
	}
}
