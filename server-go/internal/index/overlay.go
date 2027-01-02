package index

import (
	"context"
	"fmt"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// overlayTags is the files module's labels, which hold the overlay; nil
// before kb.Register runs, or in a server without it.
var overlayTags = func() *kb.Tags {
	if m := kb.Default; m != nil {
		return m.Tags
	}
	return nil
}

// reapplyOverlay is tags.ts reapplyTagOverlay: on a filesystem without
// xattrs the labels live only in the overlay, and an index rebuilt below
// prefix ("" is all of it) has lost them. It returns how many paths took
// their labels back. leftOut: folders of the library could not be read for
// the index, so a labeled file may be in one of them.
func reapplyOverlay(ctx context.Context, prefix string, leftOut bool) int {
	t := overlayTags()
	if t == nil {
		return 0
	}
	return t.ReapplyOverlay(ctx, prefix, leftOut)
}

// registerOverlay matches Node's two call sites: indexing.ts afterChange,
// after every build, sweep and folder pass this process runs, and main.ts
// once at start. The start pass runs where this process holds the index
// (Node-free, or STUDIO_GO_INDEX=1 beside Node), so labels on an index Go
// holds do not wait on Node's start.
func registerOverlay(a *app.App, ix *Indexer) {
	ix.OnChange(func(rel string) { reapplyOverlay(context.Background(), rel, ix.ReadDenied() != nil) })
	a.OnIndexWork("index: tag overlay", func(ctx context.Context) {
		if n := reapplyOverlay(ctx, "", ix.ReadDenied() != nil); n > 0 {
			a.Log.Info(fmt.Sprintf("tag overlay: re-applied %d labeled paths", n))
		}
	})
}
