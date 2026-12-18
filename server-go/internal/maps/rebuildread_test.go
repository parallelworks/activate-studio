package maps_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/maps"
)

// While a rebuild replaces a map, between its swap's two renames or while it
// writes overview.json, the routes keep answering with the map last read,
// and say it is being built.
func TestMapReadWhileItIsReplaced(t *testing.T) {
	w := newWorld(t)
	write(t, filepath.Join(w.dir, "kb", "notes", "a.md"), "# a\n")
	w.index(filepath.Join(w.dir, "kb"), filepath.Join(w.dir, "ix", "gufi"))
	builds := 0
	gone, release := make(chan struct{}), make(chan struct{})
	w.m.Build = func(tg maps.Target) error {
		builds++
		os.MkdirAll(tg.Out, 0o755)
		if builds > 1 {
			// The old map moved aside, the new one not yet in place.
			os.Remove(filepath.Join(tg.Out, "overview.json"))
			close(gone)
			<-release
		}
		write(t, filepath.Join(tg.Out, "overview.json"), `{"version":3,"available":true,"files":8,"shown":8,"clusters":[],"points":[],"links":[]}`)
		return nil
	}
	w.m.DelayScale = 1
	w.m.Schedule("kb", 0)
	for end := time.Now().Add(10 * time.Second); w.get("/api/kb/semantic-map")["available"] != true; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the first map was never made")
		}
	}

	w.m.Schedule("kb", 0)
	<-gone
	r := w.get("/api/kb/semantic-map")
	close(release)
	eq(t, []any{r["available"], r["files"], r["building"]}, []any{true, 8.0, true}, "the map last read, while it is replaced")
}
