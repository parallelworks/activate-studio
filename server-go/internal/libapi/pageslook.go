package libapi

import (
	"context"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// lookPages asks for a look over a library's extraction cache for the
// scanned documents it read in part (extract.NotePages), in the
// background, and puts the count on its card (BuildNotes.PagesNotRead).
// A library whose passes run leaves an entry with no record to the look
// after them.
func (b *builds) lookPages(id string) {
	d := b.s.Reg.AddedDef(id)
	if d == nil || d.Build == nil || d.SourceRoot == nil || *d.SourceRoot == "" || d.Build.CacheRoot == "" {
		return
	}
	src, cache := *d.SourceRoot, d.Build.CacheRoot
	v, _ := b.pagesLooks.LoadOrStore(id, &index.PagesLook{})
	busy := func() bool { return b.jobOf(id) != nil }
	v.(*index.PagesLook).Ask(b.ctx, busy, func(ctx context.Context) {
		c, keep := index.LookPages(ctx, extract.NoteOptions{KBRoot: src, CacheRoot: cache, Pace: index.PagesLookPace, Busy: busy})
		if keep || b.s.Reg.AddedDef(id) == nil {
			return
		}
		b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.PagesNotRead = c })
	})
}

// lookPagesAtStart looks over the cache of every library built here once
// the Studio starts: a cache from before the pages record gets it, and
// every card its count, with no build.
func (b *builds) lookPagesAtStart(context.Context) {
	for _, id := range b.builtIDs() {
		b.lookPages(id)
	}
}
