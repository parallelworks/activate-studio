package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// The folder of files the Studio could not read is its own: no library
// kept in the state folder itself opens it, and it is closed with the
// files that hold what people do.
func TestTheFolderOfFilesNotReadIsTheStudiosOwn(t *testing.T) {
	d := t.TempDir()
	if own := ownFiles(config.Config{IndexBase: d, IndexDir: d, KBRoot: d}); !slices.Contains(own, filepath.Join(d, unread.Dir)) {
		t.Error("a library in the state folder opens it")
	}
	if !posixaccess.OwnNames[posixaccess.OwnName(unread.Dir)] {
		t.Error("not closed with the Studio's own files")
	}
}
