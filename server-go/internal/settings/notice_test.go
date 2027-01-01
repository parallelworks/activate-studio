package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

func heldSettings(file string) []unread.Held {
	var out []unread.Held
	for _, h := range unread.HeldFiles() {
		if h.File == file {
			out = append(out, h)
		}
	}
	return out
}

// The settings file not read is on the Notices page. Where it has not
// been read since the start, on a Studio people sign in to, the others
// are told that some features may be off; where it went bad after a read,
// the settings read before stay in use, so only administrators are told,
// and their text says which of the two it is. It opens Settings.
func TestSettingsNotReadAreNoticed(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	ix := t.TempDir()
	file := filepath.Join(ix, "settings.json")
	os.WriteFile(file, []byte(`{"aiEnabled":true}`), 0)
	s := Open(ix, t.TempDir(), true, func(string) (string, bool) { return "", false })
	s.Saved()
	h := heldSettings(file)
	if len(h) != 1 || h[0].Others == "" || !strings.Contains(h[0].Admin, "has not been read since the Studio started") || h[0].Href != "#view=settings" || h[0].Again == nil {
		t.Fatalf("never read: %+v", h)
	}
	os.Chmod(file, 0o600)
	h[0].Again()
	if h := heldSettings(file); len(h) != 0 {
		t.Fatalf("read: %+v", h)
	}
	os.WriteFile(file, []byte(`{"aiEnabled":`), 0o600)
	s.Saved()
	h = heldSettings(file)
	if len(h) != 1 || h[0].Others != "" || !strings.Contains(h[0].Admin, "The settings read before it went bad stay in use") {
		t.Fatalf("gone bad after a read: %+v", h)
	}
	os.WriteFile(file, []byte(`{"aiEnabled":true}`), 0o600)
	s.Saved()
}
