package index

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// gufiState is the GUFI people's own accounts run on the shared library's
// index while it follows its folders' permissions: dir, the folder of its
// programs, or "" with why (for the administrator).
type gufiState struct{ dir, why string }

// gufiMaking is why there is no GUFI for people while its copy is being
// brought in step with the Studio's, as at a start after an update.
const gufiMaking = "the copy of GUFI that every account runs is being made ready"

// PeopleGufi is the folder of the GUFI programs that people's own accounts
// run on the shared library's index while it follows its folders'
// permissions: the Studio's own where every account may run it, else the
// copy beside the index (gufiCopyAt), once it is made and in step with the
// Studio's. dir is "" where there is none, and why then says why. While it
// is on, it is what the start and each sync found (bringGufi); before, for
// the check before it is turned on, what the Studio's own allows.
func (ix *Indexer) PeopleGufi() (dir, why string) {
	sys := ix.P.GufiBin
	if sys == "" {
		return "", "this Studio has no GUFI"
	}
	if ix.FollowsFiles() {
		st := ix.people.Load()
		if st == nil || st.why == gufiMaking {
			// Not looked at yet, as in a process that does not keep the
			// index, or made meanwhile, perhaps by the process that does.
			now := ix.gufiLook()
			if ix.people.CompareAndSwap(st, now) {
				return now.dir, now.why
			}
			st = ix.people.Load()
		}
		return st.dir, st.why
	}
	if whySys := posixaccess.RunnableByAll(sys); whySys != "" {
		return "", "the Studio's GUFI cannot be run by every account (" + whySys + "); a copy every account may run is made beside the index when it is built for the setting"
	}
	return sys, ""
}

// gufiCopyAt is the copy of GUFI for people beside the index tree.
func gufiCopyAt(tree string) string {
	return filepath.Join(filepath.Dir(tree), posixaccess.GufiCopyName)
}

// gufiFor is the GUFI people run on the tree: the Studio's own where every
// account may run it; else the copy beside the tree, made or brought in
// step (CopyGufi leaves one of the same files as it is).
func (ix *Indexer) gufiFor(ctx context.Context, tree string) gufiState {
	sys := ix.P.GufiBin
	if sys == "" {
		return gufiState{why: "this Studio has no GUFI"}
	}
	whySys := posixaccess.RunnableByAll(sys)
	if whySys == "" {
		return gufiState{dir: sys}
	}
	to := gufiCopyAt(tree)
	ix.gufiMu.Lock()
	defer ix.gufiMu.Unlock()
	if _, err := posixaccess.CopyGufi(ctx, sys, to); err != nil {
		return gufiState{why: fmt.Sprintf("the Studio's GUFI is not one every account may run, as far as the Studio can tell (%s), and a copy that every account may run could not be made at %s: %v", whySys, to, err)}
	}
	if w := posixaccess.GufiCopied(to); w != "" {
		return gufiState{why: fmt.Sprintf("the Studio's GUFI is not one every account may run, as far as the Studio can tell (%s), and %s", whySys, w)}
	}
	return gufiState{dir: filepath.Join(to, "bin")}
}

// gufiLook is the GUFI people run, as a look finds it without writing or
// running anything: the Studio's own where every account may run it, or
// the copy where a look at its files finds it in step; else none until it
// is (gufiMaking). The process that keeps the index makes the copy or
// checks it file by file (bringGufi).
func (ix *Indexer) gufiLook() *gufiState {
	sys, to := ix.P.GufiBin, gufiCopyAt(ix.P.GufiIndex)
	switch {
	case sys == "":
		return &gufiState{why: "this Studio has no GUFI"}
	case posixaccess.RunnableByAll(sys) == "":
		return &gufiState{dir: sys}
	case posixaccess.GufiCopyCurrent(sys, to):
		return &gufiState{dir: filepath.Join(to, "bin")}
	}
	return &gufiState{why: gufiMaking}
}

// gufiAtStart is the GUFI people run from this start, while it is on, as
// a look finds it (gufiLook), until the process that keeps the index has
// brought it in step (bringGufi).
func (ix *Indexer) gufiAtStart() { ix.people.Store(ix.gufiLook()) }

// bringGufi makes the GUFI people run what gufiFor finds now, and says in
// the log, and on the card, where there is none.
func (ix *Indexer) bringGufi(ctx context.Context) {
	st := ix.gufiFor(ctx, ix.P.GufiIndex)
	if ctx.Err() != nil && st.dir == "" {
		// The Studio stops: what was found stays.
		return
	}
	was := ix.people.Swap(&st)
	ix.mu.Lock()
	ix.access.gufi = st.why
	ix.mu.Unlock()
	if st.why != "" && (was == nil || was.why != st.why) {
		ix.Log.Write("index: the shared library cannot be read as each person: " + st.why)
	}
}

// gufiInStep, before a sync while it is on, brings the copy in step where
// a look at the files of the Studio's GUFI finds it is not, or where there
// was none: an update of the Studio brings new programs, and an old copy
// beside a new index is not run. The Studio's own, run by everyone, is
// looked at again at the next start.
func (ix *Indexer) gufiInStep(ctx context.Context) {
	st := ix.people.Load()
	if st != nil && st.dir == ix.P.GufiBin && st.dir != "" {
		return
	}
	if st != nil && st.dir != "" && posixaccess.GufiCopyCurrent(ix.P.GufiBin, gufiCopyAt(ix.P.GufiIndex)) {
		return
	}
	ix.bringGufi(ctx)
}

// removeGufiCopy removes the copy of GUFI beside tree, which was removed or
// put aside, where it is not beside the tree in use.
func (ix *Indexer) removeGufiCopy(tree string) {
	if tree == "" || (ix.protected && filepath.Dir(tree) == filepath.Dir(ix.P.GufiIndex)) {
		return
	}
	to := gufiCopyAt(tree)
	if !exists(to) {
		return
	}
	ix.gufiMu.Lock()
	defer ix.gufiMu.Unlock()
	if err := posixaccess.RemoveGufiCopy(to); err != nil {
		ix.Log.Write("index: the copy of GUFI for everyone at " + to + " could not be removed: " + err.Error())
		return
	}
	ix.Log.Write("index: removed the copy of GUFI for everyone at " + to)
}
