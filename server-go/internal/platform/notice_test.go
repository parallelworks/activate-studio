package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

func heldOf(file string) []unread.Held {
	var out []unread.Held
	for _, h := range unread.HeldFiles() {
		if h.File == file {
			out = append(out, h)
		}
	}
	return out
}

// access.json not read is on the Notices page for administrators, with
// what holds until it reads, and leaves it once it reads, looked at again
// by the page.
func TestAnAccessChoiceNotReadIsNoticed(t *testing.T) {
	ix := t.TempDir()
	file := filepath.Join(ix, "access.json")
	os.WriteFile(file, []byte(`{"stopped": tru`), 0o644)
	New(Options{IndexBase: ix, Home: t.TempDir(), LookupEnv: func(string) (string, bool) { return "", false }})
	h := heldOf(file)
	if len(h) != 1 || h[0].Others != "" || !strings.Contains(h[0].Admin, "the computer's ACTIVATE credentials are not used") || h[0].Again == nil {
		t.Fatalf("%+v", h)
	}
	os.WriteFile(file, []byte(`{}`), 0o644)
	h[0].Again()
	if h := heldOf(file); len(h) != 0 {
		t.Fatalf("still held: %+v", h)
	}
}
