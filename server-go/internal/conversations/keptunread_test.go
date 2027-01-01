package conversations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A kept file of the chats' endpoints that cannot be read is not written
// over: after a roll back the chats keep their endpoints once it reads
// again, as at a start.
func TestAKeptFileNotReadIsNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	a := onEndpoint(s, "", "s1")
	plain := s.CreateWith(nil, "", nil, &PWCodeLink{Site: "local", Session: "s3", Model: "platform/gpt-5"}).ID
	kept := filepath.Join(dir, keptFile)
	good, _ := os.ReadFile(kept)
	if !strings.Contains(string(good), a) {
		t.Fatalf("kept: %s", good)
	}
	writtenByV1236(t, dir, nil)
	os.Chmod(kept, 0)
	t.Cleanup(func() { os.Chmod(kept, 0o600) })

	again := New(dir, dir, Hooks{})
	if l := again.Get(a).PWCode; l.Endpoint != "" {
		t.Fatalf("read a file it cannot read: %+v", l)
	}
	again.SetTitle(plain, "renamed")
	if fi, _ := os.Stat(kept); fi.Mode().Perm() != 0 {
		t.Fatalf("written over: %v", fi.Mode())
	}
	os.Chmod(kept, 0o600)
	if b, _ := os.ReadFile(kept); string(b) != string(good) {
		t.Fatalf("changed: %s", b)
	}
	// Readable again: the next write puts the endpoint back and keeps it.
	again.SetTitle(plain, "renamed again")
	if l := again.Get(a).PWCode; l.Endpoint != "lab" || l.EndpointURL != "https://lab.example.org/v1" {
		t.Errorf("not put back: %+v", l)
	}
	writtenByV1236(t, dir, nil)
	if l := New(dir, dir, Hooks{}).Get(a).PWCode; l.Endpoint != "lab" {
		t.Errorf("after another roll back: %+v", l)
	}
}

// One not JSON is kept aside before the next write, not written over.
func TestAKeptFileNotJSONIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	onEndpoint(s, "", "s1")
	kept := filepath.Join(dir, keptFile)
	os.WriteFile(kept, []byte("{not json"), 0o600)
	again := New(dir, dir, Hooks{})
	if b, _ := os.ReadFile(kept); string(b) != "{not json" {
		t.Fatalf("a read wrote over it: %s", b)
	}
	onEndpoint(again, "", "s2")
	aside, _ := filepath.Glob(filepath.Join(dir, "unread", "*"))
	if len(aside) != 1 {
		t.Fatalf("aside: %v", aside)
	}
	if b, _ := os.ReadFile(aside[0]); string(b) != "{not json" {
		t.Errorf("kept aside: %s", b)
	}
	if b, _ := os.ReadFile(kept); !isKept(b) || !strings.Contains(string(b), `"session":"s2"`) {
		t.Errorf("written: %s", b)
	}
}
