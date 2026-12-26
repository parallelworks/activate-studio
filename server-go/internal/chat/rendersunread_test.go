package chat

import (
	"os"
	"path/filepath"
	"testing"
)

// The record of documents made from others is not written over while it
// cannot be read: one made meanwhile is kept in memory, and joins the
// file's once it reads.
func TestMadeDocumentsNotReadAreNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	dir := t.TempDir()
	first := newRenderStore(dir)
	first.set("a.pdf", "a.md", []byte("a"))
	file := filepath.Join(dir, "made-documents.json")
	good, _ := os.ReadFile(file)
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600) })

	s := newRenderStore(dir)
	if _, ok := s.get("a.pdf"); ok {
		t.Fatal("read a file it cannot read")
	}
	s.set("b.pdf", "b.md", []byte("b"))
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != string(good) {
		t.Fatalf("written over: %s", b)
	}
	if _, ok := s.get("a.pdf"); !ok {
		t.Fatal("not read again")
	}
	s.set("c.pdf", "c.md", []byte("c"))
	again := newRenderStore(dir)
	for _, out := range []string{"a.pdf", "b.pdf", "c.pdf"} {
		if _, ok := again.get(out); !ok {
			t.Errorf("%s not kept", out)
		}
	}
}
