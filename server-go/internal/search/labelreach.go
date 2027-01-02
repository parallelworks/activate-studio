package search

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// LabelReach is which files of a library a label limit leaves: those that
// carry one of the labels, their own or a folder's.
type LabelReach struct {
	// Part is why some of the library's labels could not be read, so a
	// labeled file may be missing; "" where all were.
	Part  string
	cover labelCover
	leads map[string]bool
	// carries reads a file's labels from the file, for the main library
	// with no GUFI, where which folders hold a labeled file is not known.
	carries func(rel string) bool
}

// Has is whether the file or folder rel is within the limit.
func (r *LabelReach) Has(rel string) bool {
	rel = strings.Trim(rel, "/")
	if r.carries != nil {
		return r.carries(rel)
	}
	return r.cover.has(rel)
}

// HasLike is Has for a path that fold, which makes names alike, makes the
// same as one within the limit: a disk may take the two for one.
func (r *LabelReach) HasLike(rel string, fold func(string) string) bool {
	if r == nil {
		return false
	}
	rel = fold(strings.Trim(rel, "/")) + "/"
	for p := range r.cover {
		if p == "" || strings.HasPrefix(rel, fold(p)+"/") {
			return true
		}
	}
	return false
}

// Leads is whether the folder dir is within the limit or holds something
// that is, at any depth; true where that is not known.
func (r *LabelReach) Leads(dir string) bool {
	dir = strings.Trim(dir, "/")
	return r.carries != nil || r.leads[dir] || r.cover.has(dir)
}

// LabelReach reads which files of l carry one of labels, in the time a
// search has; an error says why that could not be told, and then no file
// may be taken to carry one. Not for more than one goroutine at a time.
func (e *Engine) LabelReach(ctx context.Context, l libraries.Library, labels []string) (*LabelReach, error) {
	want := kb.WantedLabels(labels)
	if l.ID == libraries.PrimaryID && !e.personRoot(l.IndexRoot) && e.Tags != nil && !e.GufiInstalled() {
		carries, _, err := e.Tags.FilesCarry(want)
		if err != nil {
			return nil, err
		}
		return &LabelReach{carries: carries}, nil
	}
	paths, part, err := e.labelPathsInTime(ctx, l, want)
	if err != nil {
		return nil, err
	}
	r := &LabelReach{Part: part, cover: coverOf(paths), leads: map[string]bool{}}
	for _, p := range paths {
		for p != "" && !r.leads[parentOf(p)] {
			p = parentOf(p)
			r.leads[p] = true
		}
	}
	return r, nil
}

// labelPathsInTime is labelPaths in the time a search has; its error is
// why l's labels could not be read, as a person is told it.
func (e *Engine) labelPathsInTime(ctx context.Context, l libraries.Library, want []string) (paths []string, part string, err error) {
	lctx := ctx
	limit := e.TimeLimitMs(ScopeOpts{})
	if limit > 0 {
		var cancel context.CancelFunc
		lctx, cancel = context.WithTimeout(ctx, time.Duration(limit)*time.Millisecond)
		defer cancel()
	}
	paths, part, err = e.labelPaths(lctx, l, want)
	if err != nil {
		if ctx.Err() == nil && errors.Is(lctx.Err(), context.DeadlineExceeded) {
			return nil, "", fmt.Errorf("its labels were not read within %d s", (limit+999)/1000)
		}
		return nil, "", errors.New(e.labelWhy(ctx, l, err))
	}
	return paths, part, nil
}
