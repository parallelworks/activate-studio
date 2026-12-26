package chat

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// The libraries people chose for their chats' writes are not written over
// while that file cannot be read: a choice made meanwhile is kept in
// memory, and joins the file's once it reads.
func TestWritePlacesNotReadAreNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	m := bridgeStudio(t)
	m.choose("c1", "papers")
	file := filepath.Join(m.A.Cfg.IndexBase, "chat-write-places.json")
	good, _ := os.ReadFile(file)
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600) })
	m.where = nil
	m.whereOnce = sync.Once{}

	if m.chosen("c1") != "" {
		t.Fatal("read a file it cannot read")
	}
	m.choose("c2", "notes")
	if m.chosen("c2") != "notes" {
		t.Fatal("not kept in memory")
	}
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != string(good) {
		t.Fatalf("written over: %s", b)
	}
	// Readable again: both are known, and written.
	if m.chosen("c1") != "papers" || m.chosen("c2") != "notes" {
		t.Fatalf("after: %q %q", m.chosen("c1"), m.chosen("c2"))
	}
	m.choose("c3", "drafts")
	m.where = nil
	m.whereOnce = sync.Once{}
	if m.chosen("c1") != "papers" || m.chosen("c2") != "notes" || m.chosen("c3") != "drafts" {
		t.Fatalf("written: %q %q %q", m.chosen("c1"), m.chosen("c2"), m.chosen("c3"))
	}
}
