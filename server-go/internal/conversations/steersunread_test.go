package conversations

import (
	"os"
	"path/filepath"
	"testing"
)

// The steers kept for chats, words a person wrote that piko has not shown
// landing, are not written over or removed while that file cannot be
// read: one given meanwhile is kept in memory, and joins the file's once
// it reads.
func TestSteersNotReadAreNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	s.AddPikoSteer("c1", PikoSteer{Session: "s1", Note: "note-1", At: "1", Text: "slower"})
	file := filepath.Join(dir, "piko-steers.json")
	good, _ := os.ReadFile(file)
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600) })

	again := New(dir, dir, Hooks{})
	if len(again.PikoSteers("c1")) != 0 {
		t.Fatal("read a file it cannot read")
	}
	again.AddPikoSteer("c2", PikoSteer{Session: "s2", Note: "note-1", At: "2", Text: "faster"})
	again.DropPikoSteers("c2", func(PikoSteer) bool { return true })
	again.AddPikoSteer("c3", PikoSteer{Session: "s3", Note: "note-1", At: "3", Text: "stop"})
	os.Chmod(file, 0o600)
	if b, err := os.ReadFile(file); err != nil || string(b) != string(good) {
		t.Fatalf("written over or removed: %v %s", err, b)
	}
	if l := again.PikoSteers("c1"); len(l) != 1 || l[0].Text != "slower" {
		t.Fatalf("not read again: %+v", l)
	}
	// Written at that look: a restart right after keeps the one given
	// meanwhile.
	if l := New(dir, dir, Hooks{}).PikoSteers("c3"); len(l) != 1 || l[0].Text != "stop" {
		t.Fatalf("after a restart: %+v", l)
	}
	again.AddPikoSteer("c3", PikoSteer{Session: "s3", Note: "note-2", At: "4", Text: "go on"})
	third := New(dir, dir, Hooks{})
	if len(third.PikoSteers("c1")) != 1 || len(third.PikoSteers("c3")) != 2 || len(third.PikoSteers("c2")) != 0 {
		t.Errorf("written: c1 %v c3 %v c2 %v", third.PikoSteers("c1"), third.PikoSteers("c3"), third.PikoSteers("c2"))
	}
}

// One not JSON, repaired in place while the Studio runs, is read at the
// next look.
func TestSteersRepairedInPlaceAreRead(t *testing.T) {
	dir := t.TempDir()
	New(dir, dir, Hooks{}).AddPikoSteer("c1", PikoSteer{Session: "s1", Note: "note-1", At: "1", Text: "slower"})
	file := filepath.Join(dir, "piko-steers.json")
	good, _ := os.ReadFile(file)
	os.WriteFile(file, []byte("{not json"), 0o600)
	s := New(dir, dir, Hooks{})
	if len(s.PikoSteers("c1")) != 0 {
		t.Fatal("read a file not JSON")
	}
	os.WriteFile(file, good, 0o600)
	if len(s.PikoSteers("c1")) != 1 {
		t.Fatal("not read once repaired")
	}
}
