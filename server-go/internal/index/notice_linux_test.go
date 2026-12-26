package index

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

func heldIndex(file string) []unread.Held {
	var out []unread.Held
	for _, h := range unread.HeldFiles() {
		if h.File == file {
			out = append(out, h)
		}
	}
	return out
}

// A file of what is indexed that the passes wait for is on the Notices
// page for administrators, with what the sync says (its Fix included), and
// leaves it once it reads, looked at again by the page.
func TestAFileOfWhatIsIndexedNotReadIsNoticed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	f := newFixture(t)
	p := f.ix.P
	for _, file := range []string{filepath.Join(p.IndexBase, "indexing.json"), p.SkipFile, p.DepthState, filepath.Join(p.IndexBase, embedendpoint.FileName)} {
		write(t, file, "{}")
		os.Chmod(file, 0)
		if !f.ix.unreadWaits() {
			t.Fatalf("%s: the passes do not wait", file)
		}
		h := heldIndex(file)
		if len(h) != 1 || h[0].Others != "" || !strings.Contains(h[0].Admin, "so nothing is indexed until it can be read") || !strings.Contains(h[0].Admin, "Make it readable by the Studio's account") || h[0].Again == nil {
			t.Fatalf("%s: %+v", file, h)
		}
		os.Chmod(file, 0o600)
		os.Remove(file)
		h[0].Again()
		if h := heldIndex(file); len(h) != 0 {
			t.Fatalf("%s: still held: %+v", file, h)
		}
	}
}
