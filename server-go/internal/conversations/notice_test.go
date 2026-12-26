package conversations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// heldFor is the notices of the chats file not read, from the list the
// Notices page reads.
func heldFor(file string) []unread.Held {
	var out []unread.Held
	for _, h := range unread.HeldFiles() {
		if h.File == file {
			out = append(out, h)
		}
	}
	return out
}

// A chats file the Studio cannot read is on the list the Notices page
// reads: for administrators its name, why, where it is kept and what to
// do, without the index folder's path; for the others one sentence. Once
// it reads, it is gone from the list.
func TestAChatsFileNotReadIsNoticed(t *testing.T) {
	noRoot(t)
	ix, _ := earlier(t)
	file := filepath.Join(ix, "conversations.json")
	os.Chmod(file, 0)
	s := New(ix, t.TempDir(), Hooks{})
	s.List()
	h := heldFor(file)
	if len(h) != 1 || h[0].Title != chatsTitle || !strings.Contains(h[0].Admin, "conversations.json in the Studio's data folder could not be read (permission denied)") ||
		!strings.Contains(h[0].Admin, "Make it readable by the Studio's account") || strings.Contains(h[0].Admin, ix) || h[0].Others == "" || strings.Contains(h[0].Others, "conversations.json") {
		t.Fatalf("%+v", h)
	}
	s.Create(strp("made meanwhile"), "bob")
	h = heldFor(file)
	if len(h) != 1 || !strings.Contains(h[0].Admin, "It is kept as conversations.json.unread/conversations.json.") || strings.Contains(h[0].Admin, ix) {
		t.Fatalf("set aside: %+v", h)
	}
	if h[0].At == file || !strings.HasPrefix(h[0].At, filepath.Join(ix, unreadDir)) || h[0].Again == nil {
		t.Fatalf("where it is: %+v", h)
	}
	aside, _ := filepath.Glob(filepath.Join(ix, unreadDir, "conversations.json.*"))
	for _, f := range aside {
		os.Chmod(f, 0o600)
	}
	// The Notices page looks again with the entry's own read, without
	// anyone opening the chats.
	h[0].Again()
	if h := heldFor(file); len(h) != 0 {
		t.Errorf("still on the list once read: %+v", h)
	}
}

// Two files set aside for the same reason are two entries, each named by
// where it is.
func TestTwoChatsFilesSetAsideAreTwo(t *testing.T) {
	noRoot(t)
	ix := t.TempDir()
	os.Mkdir(filepath.Join(ix, unreadDir), 0o700)
	for _, n := range []string{"conversations.json.1", "conversations.json.2"} {
		os.WriteFile(filepath.Join(ix, unreadDir, n), []byte(`[]`), 0)
	}
	s := New(ix, t.TempDir(), Hooks{})
	s.List()
	h := heldFor(filepath.Join(ix, "conversations.json"))
	if len(h) != 2 || h[0].Where() == h[1].Where() || h[0].Why != h[1].Why {
		t.Fatalf("%+v", h)
	}
	for _, x := range h {
		os.Chmod(x.Where(), 0o600)
	}
	s.List()
}

// One that is not JSON is to be repaired.
func TestAChatsFileNotJSONIsNoticed(t *testing.T) {
	ix := t.TempDir()
	file := filepath.Join(ix, "conversations.json")
	os.WriteFile(file, []byte(`[{"id":`), 0o600)
	s := New(ix, t.TempDir(), Hooks{})
	s.List()
	if h := heldFor(file); len(h) != 1 || !strings.Contains(h[0].Admin, "not JSON") || !strings.Contains(h[0].Admin, "Repair it as JSON") {
		t.Fatalf("%+v", h)
	}
	os.WriteFile(file, []byte(`[]`), 0o600)
	s.List()
	if h := heldFor(file); len(h) != 0 {
		t.Errorf("still on the list once read: %+v", h)
	}
}
