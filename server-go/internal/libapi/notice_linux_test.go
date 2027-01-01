package libapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// heldFor is what the Notices page holds for file.
func heldFor(file string) []unread.Held {
	var out []unread.Held
	for _, h := range unread.HeldFiles() {
		if h.File == file {
			out = append(out, h)
		}
	}
	return out
}

// A library's own list that cannot be read is on the Notices page for
// administrators, titled with the library's name, with what its log says;
// it goes once the list reads again, and when the library is removed.
func TestALibraryListNotReadIsNoticed(t *testing.T) {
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
	own := b.skipFile("share")
	os.Chmod(own, 0)
	t.Cleanup(func() { os.Chmod(own, 0o644) })

	if _, err := b.sync("share"); err != nil {
		t.Fatal(err)
	}
	held := heldFor(own)
	if len(held) != 1 || !strings.HasPrefix(held[0].Title, "Library Share: ") || !strings.Contains(held[0].Admin, "nothing is indexed until it can be read") || held[0].Again == nil {
		t.Fatalf("held: %+v", held)
	}
	os.Chmod(own, 0o644)
	held[0].Again()
	if held := heldFor(own); len(held) != 0 {
		t.Fatalf("still held once it reads: %+v", held)
	}

	// The list for all is held as the main index holds it, with its id.
	all := b.ix().P.SkipFile
	os.Chmod(all, 0)
	b.sync("share")
	if h := heldFor(all); len(h) != 1 || h[0].Title != filepath.Base(all)+" could not be read" {
		t.Fatalf("the list for all: %+v", h)
	}
	os.Chmod(all, 0o644)
	b.sync("share")
	if h := heldFor(all); len(h) != 0 {
		t.Fatalf("the list for all, read again: %+v", h)
	}

	os.Chmod(own, 0)
	b.sync("share")
	if len(heldFor(own)) != 1 {
		t.Fatal("not held again")
	}
	again := heldFor(own)[0].Again
	if code, _ := f.call("DELETE", "/api/libraries/share", nil); code != 200 {
		t.Fatalf("remove: %d", code)
	}
	if held := heldFor(own); len(held) != 0 {
		t.Fatalf("held after the library was removed: %+v", held)
	}
	// A look the page began before the removal does not hold it again.
	again()
	if held := heldFor(own); len(held) != 0 {
		t.Fatalf("held again after the removal: %+v", held)
	}
}

// A library's own file that cannot be read as the Studio starts is on the
// Notices page at once, not first at the library's first sync; and the
// Notices page names a library's own files by the library's name.
func TestALibraryListNotReadAtTheStartIsNoticedAtOnce(t *testing.T) {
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
	if unread.LibraryName == nil || unread.LibraryName("share") != "Share" {
		t.Error("the Notices page does not name the library's files by its name")
	}
	b := f.s.builds
	own := b.skipFile("share")
	os.Chmod(own, 0)
	t.Cleanup(func() { os.Chmod(own, 0o644); unread.Show("library:share", nil) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.startSync(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	end := time.Now().Add(5 * time.Second)
	for len(heldFor(own)) == 0 && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
	if h := heldFor(own); len(h) != 1 || !strings.HasPrefix(h[0].Title, "Library Share: ") {
		t.Fatalf("not noticed at the start: %+v", h)
	}
}
