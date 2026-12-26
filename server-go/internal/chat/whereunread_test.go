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
	// Readable again: both are known at the next look, and written then,
	// so a restart right after keeps the one made meanwhile.
	if m.chosen("c1") != "papers" || m.chosen("c2") != "notes" {
		t.Fatalf("after: %q %q", m.chosen("c1"), m.chosen("c2"))
	}
	m.where = nil
	m.whereOnce = sync.Once{}
	if m.chosen("c1") != "papers" || m.chosen("c2") != "notes" {
		t.Fatalf("after a restart: %q %q", m.chosen("c1"), m.chosen("c2"))
	}
}

// One not JSON, repaired in place while the Studio runs, is read at the
// next look, with no write needed first.
func TestWritePlacesRepairedInPlaceAreRead(t *testing.T) {
	m := bridgeStudio(t)
	m.choose("c1", "papers")
	file := filepath.Join(m.A.Cfg.IndexBase, "chat-write-places.json")
	good, _ := os.ReadFile(file)
	os.WriteFile(file, []byte("{not json"), 0o600)
	m.where = nil
	m.whereOnce = sync.Once{}
	if m.chosen("c1") != "" {
		t.Fatal("read a file not JSON")
	}
	os.WriteFile(file, good, 0o600)
	if m.chosen("c1") != "papers" {
		t.Fatal("not read once repaired")
	}
}
