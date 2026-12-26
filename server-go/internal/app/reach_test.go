package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// A library kept in the very folder the state is in opens none of the
// chats' files: the chats, their endpoints, and the chats files that
// could not be read and were moved aside (internal/conversations).
func TestTheChatsFilesAreTheStudiosOwn(t *testing.T) {
	d := t.TempDir()
	own := ownFiles(config.Config{IndexBase: d, IndexDir: d, KBRoot: d})
	for _, n := range []string{"conversations.json", "conversations-endpoints.json", "conversations.json.unread"} {
		if !slices.Contains(own, filepath.Join(d, n)) {
			t.Errorf("%s is not the Studio's own", n)
		}
	}
}
