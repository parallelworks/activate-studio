package search

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// What a search of a library on another computer was told is kept for its
// card, and goes once a search goes through.
func TestTheLastSearchOfALibraryElsewhereIsKept(t *testing.T) {
	e, idx, refuse := onLabIndex(t)
	libs, _, err := e.Reg.Scope(context.Background(), []string{"u-lab"}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 1 {
		t.Fatalf("scope %v %v", libs, err)
	}
	last := func() *libraries.LastSearch { return e.Reg.LastSearch(libs[0].IndexRoot) }

	labSearch(t, e, "lynx")
	if got := last(); got != nil {
		t.Fatalf("it went through: %+v", got)
	}

	shut := filepath.Join(idx, "shut")
	os.Chmod(shut, 0)
	t.Cleanup(func() { os.Chmod(shut, 0o755) })
	labSearch(t, e, "lynx")
	if got := last(); got == nil || !got.Partial || !strings.HasSuffix(got.Reason, " may not open a folder of its index, such as shut; the rest was searched") || got.At == "" {
		t.Fatalf("a folder shut: %+v", got)
	}

	os.Chmod(shut, 0o755)
	labSearch(t, e, "lynx")
	if got := last(); got != nil {
		t.Fatalf("a search that found nothing shut: %+v", got)
	}

	refuse()
	labSearch(t, e, "lynx")
	got := last()
	if got == nil || got.Partial || !strings.Contains(got.Reason, " refused the sign-in over ssh: press Check, or run ssh ") {
		t.Fatalf("sign-in refused: %+v", got)
	}

	// One the person stopped says nothing of the library.
	ctx, stop := context.WithCancel(context.Background())
	stop()
	e.SearchScope(ctx, libs, "lynx", 10, ScopeOpts{})
	if now := last(); now == nil || *now != *got {
		t.Fatalf("stopped: %+v", now)
	}
}
