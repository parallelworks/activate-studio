package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The models people chose last are not written over while that file
// cannot be read: what is chosen or forgotten meanwhile is kept in memory,
// and joins the file's once it reads.
func TestLastModelsNotReadAreNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "pwcode-models.json")
	first := &lastModelStore{file: file}
	first.set("ann", lastModel{Model: "org:a", Allocation: "a1"})
	first.set("cy", lastModel{Model: "org:c"})
	good, _ := os.ReadFile(file)
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600) })

	s := &lastModelStore{file: file}
	if s.get("ann").Model != "" {
		t.Fatal("read a file it cannot read")
	}
	s.set("bob", lastModel{Model: "org:b"})
	s.set("cy", lastModel{})
	if s.get("bob").Model != "org:b" {
		t.Fatal("not kept in memory")
	}
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != string(good) {
		t.Fatalf("written over: %s", b)
	}
	if l := s.get("ann"); l.Model != "org:a" || l.Allocation != "a1" {
		t.Fatalf("not read again: %+v", l)
	}
	s.set("dee", lastModel{Model: "org:d"})
	var on map[string]lastModel
	b, _ := os.ReadFile(file)
	json.Unmarshal(b, &on)
	if on["ann"].Model != "org:a" || on["bob"].Model != "org:b" || on["dee"].Model != "org:d" {
		t.Errorf("written: %s", b)
	}
	if _, ok := on["cy"]; ok {
		t.Errorf("a model forgotten meanwhile came back: %s", b)
	}
}
