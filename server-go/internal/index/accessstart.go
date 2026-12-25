package index

import (
	"fmt"
	"slices"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// places is what config.ResolveIndex is given for the main library.
func (ix *Indexer) places() config.IndexPlaces {
	p := config.IndexPlaces{IndexBase: ix.P.IndexBase, DefaultTree: ix.defaultTree(), Root: ix.P.KBRoot, Stash: ix.P.Stash, RootMark: ix.P.RootMark}
	if ix.App != nil {
		p.Records, p.Required = ix.App.Cfg.IndexRecords, ix.App.Cfg.FolderPermissionsRequired
	}
	return p
}

// records is where the record of the setting is kept outside INDEX_BASE.
func (ix *Indexer) records() string {
	if ix.App == nil {
		return ""
	}
	return ix.App.Cfg.IndexRecords
}

// removeRecord removes this INDEX_BASE's record for the main folder root,
// bounded by config.RecordWait; another INDEX_BASE's is never touched.
func (ix *Indexer) removeRecord(root string) error {
	return config.Bounded(func() error { return config.RemoveIndexRecord(ix.records(), root, ix.P.IndexBase) }, nil)
}

// recordOf is the record of the choice a, made for this main folder.
func (ix *Indexer) recordOf(a config.IndexAccess) config.IndexRecord {
	return config.IndexRecord{Root: config.RootOf(ix.P.KBRoot), KBRoot: ix.P.KBRoot, IndexBase: ix.P.IndexBase, Tree: a.Tree}
}

// rebuildAtStart builds the protected tree whole where all agreed but its
// sync state (config.ResolveIndex's Rebuild), as turning it on does: apart,
// closed, with its own sync state sealed in sync-next, and in use, on and
// opened, from the next start, which the Studio asks for where it can
// restart itself. Until that start nothing syncs it, so it never opens
// before: a file closed meanwhile would stay open in it. A sync never runs
// on the state that did not agree.
func (ix *Indexer) rebuildAtStart() {
	if !ix.inUse.Rebuild || ix.library != "" {
		return
	}
	rec, err := ix.enqueue("build", "", "Building the index again with the library's permissions", func(c *jobCtx) error {
		c.mirror, c.apart = ix.newMirror(), true
		c.mirror.Ctx = c.ctx
		// Moved as the job is done, before anything can see it ended.
		c.rec.doneLocked = func() { ix.access.moved = true }
		return c.buildAt(ix.P.GufiIndex, nil)
	}, "rebuild")
	if err != nil {
		ix.Log.Write("index: the index could not be built again: " + err.Error())
		return
	}
	go func() {
		<-rec.done
		ix.mu.Lock()
		done := rec.pub.State == "done"
		ix.mu.Unlock()
		if done && ix.App != nil {
			ix.Log.Write("index: built again whole with the library's permissions; in use from the next start")
			ix.App.RequestRestart(0)
		}
	}()
}

// writeRecord writes again, at start, the record of a choice that is on
// and has none (config.ResolveIndex's WriteRecord).
func (ix *Indexer) writeRecord() {
	if ix.library != "" {
		return
	}
	why := ix.inUse.RecordWhy
	if why != "" {
		// One line, whatever the state: with no choice it is off, as
		// without the setting.
		ix.Log.Write("index: " + why)
	}
	for _, r := range ix.inUse.Elsewhere {
		if ix.diskGone(r) {
			ix.Log.Write("index: " + diskGoneLine(r))
			continue
		}
		ix.Log.Write("index: " + elsewhereLine(r, !ix.chosenNow()))
	}
	if ix.inUse.WriteRecord {
		if err := config.Bounded(func() error { return config.WriteIndexRecord(ix.records(), ix.recordOf(ix.inUse.Choice)) }, nil); err != nil {
			why = fmt.Sprintf("The record of the setting outside INDEX_BASE, in %s, could not be written again: %v. Until it is, a setting lost with INDEX_BASE would not be noticed. Make that folder writable by the Studio's account and restart it.", ix.records(), err)
			ix.Log.Write("index: the record of the setting outside INDEX_BASE could not be written: " + err.Error())
		}
	}
	ix.mu.Lock()
	ix.access.record = why
	ix.mu.Unlock()
}

// notKnownNow makes this run not known, from what a start found after
// config.ResolveIndex: nothing is synced or opened, and the trees it may
// concern are closed (removeLeftover). The next start decides again.
func (ix *Indexer) notKnownNow(why string) {
	ix.mu.Lock()
	ix.unknown = why
	ix.inUse.State, ix.inUse.Why = config.IndexNotKnown, why
	ix.mu.Unlock()
	ix.closeOwn(true)
	if ix.App != nil {
		ix.App.SetFolderState(app.FoldersNotKnown)
		// An administrator decides now, not the start's pass.
		ix.App.SetFolderChecking(false)
	}
	ix.Log.Write("index: " + why + "; until the next start only administrators can open the library")
}

// elsewhereLine says that a record of this library is of another
// INDEX_BASE, which decides nothing here; with no choice here, that it can
// be turned on again.
func elsewhereLine(r config.IndexRecord, noChoice bool) string {
	line := fmt.Sprintf("The setting was on for this library in another index, at %s. It decides nothing for this Studio, whose own setting is kept in INDEX_BASE.", recordAt(r))
	if noChoice {
		line += " If that was this Studio, turn it on again."
	}
	return line
}

// diskGoneLine is the warning for a record of this INDEX_BASE's path and
// this main folder made on another disk, with no choice here: off, as for
// a second Studio at the path, which it cannot be told from.
func diskGoneLine(r config.IndexRecord) string {
	return fmt.Sprintf("Everyone who signs in can open the library now. The setting was on for this library at %s, on another disk than the one there now, as when the Studio starts before that disk is mounted or with another disk in its place; that cannot be told from another Studio at the same path, so it is off here. To close it at once, stop the Studio until the disk is there, then mount it and start the Studio. If this is that Studio and the disk is new, turn it on again. If this Studio never had it on, keep it off: that ends this warning and changes nothing of that index. A launch with STUDIO_FOLDER_PERMISSIONS=required stays closed instead.", recordAt(r))
}

// diskGone is whether r is a record diskGoneLine is for: of this path and
// main folder on another disk, with no choice here, so off.
func (ix *Indexer) diskGone(r config.IndexRecord) bool {
	return !ix.chosenNow() && ix.inUse.State == config.IndexOff && slices.Contains(ix.inUse.OnlyItsDisk, r)
}

// chosenNow is whether there is a choice here, from the start or saved
// since: a choice of off kept from the card ends the warning at once.
func (ix *Indexer) chosenNow() bool {
	return ix.inUse.Chosen || ix.forHere(ix.savedAccess())
}

// recordAt is where a record says the setting was: its INDEX_BASE, and the
// host's name where it has one, for the words only.
func recordAt(r config.IndexRecord) string {
	if r.Host != "" {
		return r.IndexBase + " on " + r.Host
	}
	return r.IndexBase
}
