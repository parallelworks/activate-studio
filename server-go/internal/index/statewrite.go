package index

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"os"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// syncWrite is new content for some of the sync state's files (what the
// next sync takes as already read): the folders' times, their ctimes and
// inodes, and the depth record. nil leaves one as it is.
type syncWrite struct {
	sweep, ctime, ino, depth []byte
}

// sweepWrite is the folders' times s with the scan's ctimes and inodes,
// recorded over those in ctimes (keep: Ctimes.Save).
func sweepWrite(s sweepState, ctimes Ctimes, scan Scan, keep func(string) bool) syncWrite {
	b, _ := s.MarshalJSON()
	ct, ino := ctimes.encode(scan, keep)
	return syncWrite{sweep: b, ctime: ct, ino: ino}
}

// depthWrite is the depth record r.
func depthWrite(r DepthRecord) syncWrite {
	b, _ := json.Marshal(r)
	return syncWrite{depth: b}
}

// with is w and o together, o's where both have one.
func (w syncWrite) with(o syncWrite) syncWrite {
	for _, p := range []struct {
		to   *[]byte
		from []byte
	}{{&w.sweep, o.sweep}, {&w.ctime, o.ctime}, {&w.ino, o.ino}, {&w.depth, o.depth}} {
		if p.from != nil {
			*p.to = p.from
		}
	}
	return w
}

// files are w's files by their names in config.SyncStateFiles.
func (w syncWrite) files() map[string][]byte {
	out := map[string][]byte{}
	for i, b := range [][]byte{w.sweep, w.ctime, w.ino, w.depth} {
		if b != nil {
			out[config.SyncStateFiles[i]] = b
		}
	}
	return out
}

// writeSyncState is the one writer of the sync state's files in
// INDEX_BASE: as main writes them without the folders' permissions; with
// them, for the protected tree in use, sealed with it at once, at a number
// raised first in its mark (sealedWrite). Nothing else writes those
// files (TestOneWriterOfTheSyncState).
func (ix *Indexer) writeSyncState(w syncWrite) error {
	if ix.protected && ix.library == "" {
		if ix.unknown != "" {
			// Nothing is synced while it is not known; its state stays as
			// the start found it.
			return nil
		}
		return ix.sealedWrite(ix.P.IndexBase, ix.P.GufiIndex, 0, w)
	}
	return w.writePlain(ix.P.SweepState, ix.P.DepthState)
}

// sealedWrite writes w in dir as the sync state of tree, sealed: at gen,
// which tree's mark carries already (a build), or with gen 0 at a number
// raised in the mark first. A stop anywhere leaves a state the seal
// names, never newer than the tree, so no whole build.
func (ix *Indexer) sealedWrite(dir, tree string, gen int64, w syncWrite) error {
	if gen == 0 {
		m, err := config.ReadIndexMark(tree)
		if err != nil {
			return fmt.Errorf("the index's mark cannot be read, so its sync state is not written: %w", err)
		}
		if dir == ix.P.IndexBase && tree == ix.P.GufiIndex {
			if why := ix.treeBehind(); why != "" {
				ix.treePutBack(why)
				return errors.New(why)
			}
		}
		was := m.Gen
		if s, err := config.ReadIndexSeal(dir); err == nil {
			was = max(was, s.Gen)
		}
		gen = config.NextGen(was)
		if err := config.WriteIndexMark(tree, tree, ix.P.KBRoot, gen); err != nil {
			return err
		}
	}
	return config.WriteSealedSyncState(dir, tree, gen, w.files(), posixaccess.OwnFile(0o644))
}

// writePlain writes w's files as main does: the folders' times and their
// ctimes and inodes in place, the depth record whole.
func (w syncWrite) writePlain(state, depth string) error {
	for _, f := range []struct {
		file string
		b    []byte
	}{{state, w.sweep}, {CtimePath(state), w.ctime}, {InoPath(state), w.ino}} {
		if f.b == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(f.file), posixaccess.OwnDir(0o755)); err != nil {
			return err
		}
		if err := os.WriteFile(f.file, f.b, posixaccess.OwnFile(0o644)); err != nil {
			return err
		}
	}
	if w.depth == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(depth), posixaccess.OwnDir(0o755)); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", depth, os.Getpid())
	if err := os.WriteFile(tmp, w.depth, posixaccess.OwnFile(0o644)); err != nil {
		return err
	}
	return os.Rename(tmp, depth)
}

// treeBehind is why the protected tree in use is older than the sync state
// sealed for it, as when it was put back from an older copy while the
// Studio runs; "" where it is not, or that cannot be read (the next start
// decides).
func (ix *Indexer) treeBehind() string {
	if !ix.protected || ix.library != "" {
		return ""
	}
	return config.TreeBehind(ix.P.IndexBase, ix.P.GufiIndex)
}

// treePutBack makes the run not known at once, as a start would: no state
// is written over the tree, which is closed to other accounts.
func (ix *Indexer) treePutBack(why string) {
	ix.closeTree(ix.P.GufiIndex)
	ix.notKnownNow(why)
}
