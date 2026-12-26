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
	aside, _ := filepath.Glob(filepath.Join(ix, unreadDir, "conversations.json.*"))
	for _, f := range aside {
		os.Chmod(f, 0o600)
	}
	s.List()
	if h := heldFor(file); len(h) != 0 {
		t.Errorf("still on the list once read: %+v", h)
	}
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
