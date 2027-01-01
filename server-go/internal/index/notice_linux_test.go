package index

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// A file of what is indexed that cannot be read as the Studio starts is on
// the Notices page and in the status at once, not first at the first sweep
// (an interval after the start).
func TestAFileOfWhatIsIndexedNotReadAtTheStartIsNoticedAtOnce(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	f := newFixture(t)
	file := filepath.Join(f.ix.P.IndexBase, "indexing.json")
	write(t, file, "{}")
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600); unread.Show("index:"+f.ix.P.DepthState, nil) })
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		f.ix.Start(ctx, nil)
		close(stopped)
	}()
	defer func() { cancel(); <-stopped }()
	end := time.Now().Add(5 * time.Second)
	for len(heldIndex(file)) == 0 && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
	if h := heldIndex(file); len(h) != 1 {
		t.Fatalf("not noticed at the start: %+v", h)
	}
	f.ix.mu.Lock()
	last := f.ix.status.LastError
	f.ix.mu.Unlock()
	if last == nil || !strings.Contains(*last, "indexing.json") {
		t.Errorf("the status says %v", last)
	}
}
