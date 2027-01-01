package chat

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The calls waiting on a person's approval are not written over while
// that file cannot be read: one held meanwhile is kept in memory, those of
// the file cannot be answered until it reads, and none is released twice.
func TestHeldCallsNotReadAreNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	dir := t.TempDir()
	call := func(id string) *HeldCall {
		return &HeldCall{ConversationID: "c1", ToolCallID: id, Tool: "write_kb_file", ExpiresAt: isoMS(time.Now().Add(time.Hour))}
	}
	first := newHeldStore(dir)
	first.hold(call("t1"))
	file := filepath.Join(dir, "held-tool-calls.json")
	good, _ := os.ReadFile(file)
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600) })

	s := newHeldStore(dir)
	if s.get("c1", "t1") != nil || s.release(call("t1")) {
		t.Fatal("a call in a file it cannot read was answered")
	}
	s.hold(call("t2"))
	s.hold(call("t3"))
	if !s.release(call("t2")) {
		t.Fatal("a call held meanwhile is not kept")
	}
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != string(good) {
		t.Fatalf("written over: %s", b)
	}
	// Known at the next look, and written then: a restart right after
	// keeps t3, held meanwhile.
	if s.get("c1", "t1") == nil || newHeldStore(dir).get("c1", "t3") == nil {
		t.Fatal("not read again, or not written at that look")
	}
	if !s.release(call("t1")) || s.release(call("t1")) || s.release(call("t2")) {
		t.Fatal("released twice, or not once")
	}
	again := newHeldStore(dir)
	if again.get("c1", "t1") != nil || again.get("c1", "t2") != nil || again.get("c1", "t3") == nil {
		t.Errorf("written: %v %v %v", again.get("c1", "t1"), again.get("c1", "t2"), again.get("c1", "t3"))
	}
}

// One not JSON, repaired in place while the Studio runs, is read at the
// next look: a call in it can be answered, once.
func TestHeldCallsRepairedInPlaceCanBeAnswered(t *testing.T) {
	dir := t.TempDir()
	first := newHeldStore(dir)
	first.hold(&HeldCall{ConversationID: "c1", ToolCallID: "t1", Tool: "write_kb_file", ExpiresAt: isoMS(time.Now().Add(time.Hour))})
	file := filepath.Join(dir, "held-tool-calls.json")
	good, _ := os.ReadFile(file)
	os.WriteFile(file, []byte("[not json"), 0o600)
	s := newHeldStore(dir)
	if s.get("c1", "t1") != nil {
		t.Fatal("read a file not JSON")
	}
	os.WriteFile(file, good, 0o600)
	r := &HeldCall{ConversationID: "c1", ToolCallID: "t1"}
	if !s.release(r) || s.release(r) {
		t.Fatal("not answered once, once repaired")
	}
}
