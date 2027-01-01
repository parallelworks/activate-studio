package libapi

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// A library's list, or the list for all it follows, that is there but
// cannot be read: the library's build and sync wait and say why, its list
// is not written over nor written from the list for all, and its card says
// so; made readable again, the sync goes on.
func TestALibraryListThatCannotBeReadStopsItsPassesAndIsNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "share")
	put(t, filepath.Join(src, "intro.md"), "# Intro\nThe quokka survey.\n")
	if code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "label": "Share", "id": "share"}); code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	f.waitReady("share")
	b := f.s.builds
	mainDirs := b.ix().P.SkipFile
	// refused: the writes refused. With the list for all unreadable, a
	// library list of its own, which it does not need, is still written.
	for _, c := range []struct {
		name, file string
		refused    []map[string]any
	}{
		{"its own list", b.skipFile("share"), []map[string]any{{"dirs": []any{"Archive"}}, {"follow": true}}},
		{"the list for all", mainDirs, []map[string]any{{"follow": true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			own := b.skipFile("share")
			ownBefore, _ := os.ReadFile(own)
			os.Chmod(c.file, 0)
			t.Cleanup(func() { os.Chmod(c.file, 0o644) })
			held, _ := os.Stat(own)
			put(t, filepath.Join(src, "new-"+strings.ReplaceAll(c.name, " ", "-")+".md"), "# New\nThe numbat survey.\n")

			if code, raw := f.call("POST", "/api/libraries/share/rebuild", nil); code != 409 || !strings.Contains(raw["error"].(string), c.file) {
				t.Fatalf("rebuild: %d %v", code, raw)
			}
			changed, err := b.sync("share")
			if err != nil || len(changed) != 0 {
				t.Fatalf("the sync went on: %v %v", changed, err)
			}
			if code, raw := f.text("/api/libraries/share/log"); code != 200 || !strings.Contains(raw, "not synced: "+c.file+" cannot be read") {
				t.Fatalf("log: %d %s", code, raw)
			}
			_, s := f.call("GET", "/api/libraries/share/skip", nil)
			if u, _ := s["unread"].(string); !strings.Contains(u, c.file) {
				t.Fatalf("the card does not say so: %v", s)
			}
			for _, body := range c.refused {
				if code, raw := f.call("PUT", "/api/libraries/share/skip", body); code != 409 || !strings.Contains(raw["error"].(string), c.file) {
					t.Fatalf("put %v: %d %v", body, code, raw)
				}
			}
			now, _ := os.Stat(own)
			if now.Mode() != held.Mode() || now.ModTime() != held.ModTime() || now.Size() != held.Size() {
				t.Fatal("its list was written")
			}

			os.Chmod(c.file, 0o644)
			if got, _ := os.ReadFile(own); !slices.Equal(got, ownBefore) {
				t.Fatalf("its list is not as it was: %q", got)
			}
			if changed, err := b.sync("share"); err != nil || len(changed) == 0 {
				t.Fatalf("the sync did not go on: %v %v", changed, err)
			}
			if _, s := f.call("GET", "/api/libraries/share/skip", nil); s["unread"] != nil || !slices.Equal(strs(s["dirs"]), skipfile.Default) {
				t.Fatalf("after: %v", s)
			}
		})
	}
}
