package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// rollGuard finds the databases of the index in use that GUFI's rollup
// wrote in. gufi_rollup judges a folder by its mode, owner and group, and in
// an index that takes its folders' permissions every folder is the Studio
// account's, with who may open it in its access list: it would copy the
// names of a folder closed to someone into one they may open. The Studio
// never rolls the tree up; one an administrator rolled up by hand is closed
// by the next pass and read again by the sync.
//
// A pass looks in each database whose inode and change time are not the
// ones noted, and notes those it looked in. What is noted is kept in
// INDEX_BASE, so a start looks only in what changed while the Studio was
// stopped; without it, a start looks in every database (Indexer.looking).
type rollGuard struct {
	mu sync.Mutex
	// seen is each database's change time, by its inode, as noted: looked
	// in and holding nothing of a rollup, or written whole by the Studio.
	// nil where nothing is noted.
	seen map[uint64]int64
}

// rollTicks is how near to the moment a database was looked in its change
// time may be and still be noted: file systems keep it in ticks, some in
// whole seconds, so a rollup just after the look could leave it the same.
const rollTicks = 2 * time.Second

// rollNow is the clock for rollTicks; tests stand in for it.
var rollNow = time.Now

// notable is whether a database changed at ctime may be noted now.
func notable(ctime int64) bool {
	d := rollNow().UnixNano() - ctime
	return d >= int64(rollTicks) || d <= -int64(rollTicks)
}

// pass is Mirror.Foreign for one pass over the tree, and done, called with
// whether the pass went over all of it: it answers whether what is noted
// changed. A pass stopped before its end notes nothing.
func (g *rollGuard) pass(log func(string)) (foreign func(string, os.FileInfo) bool, done func(bool) bool) {
	g.mu.Lock()
	prev := g.seen
	g.mu.Unlock()
	var mu sync.Mutex
	next := map[uint64]int64{}
	changed := false
	foreign = func(p string, st os.FileInfo) bool {
		ino, ctime, ok := stampOf(st)
		if ok && prev != nil {
			if was, in := prev[ino]; in && was == ctime {
				mu.Lock()
				next[ino] = ctime
				mu.Unlock()
				return false
			}
		}
		// The stat from before the look is the one noted: a rollup after
		// it shows at the next pass.
		if why := openDatabase(p); why != "" {
			log("index: " + p + " " + why + ": it is closed, and its folder is read again")
			return true
		}
		if ok && notable(ctime) {
			mu.Lock()
			next[ino], changed = ctime, true
			mu.Unlock()
		}
		return false
	}
	done = func(whole bool) bool {
		if !whole {
			return false
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		changed = changed || len(next) != len(prev) || prev == nil
		g.seen = next
		return changed
	}
	return foreign, done
}

// openDatabase is rolledUp; tests count the databases opened.
var openDatabase = rolledUp

// rolledUp is why the database at p holds what GUFI's rollup writes and the
// Studio never does: a folder marked rolled up, the summaries of the
// folders in it, or their entries, attributes or attribute databases. ""
// where it holds none. One that cannot be read is read again all the same.
// GUFI 0.7 marks a folder by rollupscore, later ones by isrolledup; a
// rollup table a version does not have holds no rollup.
func rolledUp(p string) string {
	db, err := sql.Open("sqlite", sqliteuri.File(p, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return "cannot be read (" + err.Error() + ")"
	}
	defer db.Close()
	q, err := rollupQuery(db)
	if err != nil {
		return "cannot be read (" + err.Error() + ")"
	}
	var rolled bool
	switch err := db.QueryRow(q).Scan(&rolled); {
	case err != nil:
		return "cannot be read (" + err.Error() + ")"
	case rolled:
		return "holds what GUFI's rollup writes, which judges by mode, owner and group alone"
	}
	return ""
}

// rollupQuery is rolledUp's question for the database's own version of
// GUFI's tables.
func rollupQuery(db *sql.DB) (string, error) {
	names := func(q string) (map[string]bool, error) {
		rows, err := db.Query(q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return nil, err
			}
			out[n] = true
		}
		return out, rows.Err()
	}
	tables, err := names(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return "", err
	}
	cols, err := names(`SELECT name FROM pragma_table_info('summary')`)
	if err != nil {
		return "", err
	}
	if !cols["isroot"] {
		return "", errors.New("it has no summary of GUFI's")
	}
	mark := ""
	switch {
	case cols["isrolledup"]:
		mark = " OR isrolledup != 0"
	case cols["rollupscore"]:
		mark = " OR rollupscore > 0"
	}
	q := "SELECT EXISTS (SELECT 1 FROM summary WHERE isroot != 1" + mark + ")"
	for _, t := range []string{"pentries_rollup", "xattrs_rollup", "external_dbs_rollup"} {
		if tables[t] {
			q += " OR EXISTS (SELECT 1 FROM " + t + ")"
		}
	}
	return q, nil
}

// The file of what is noted: a line of JSON naming its tree, then each
// database's inode and change time, 16 bytes.
const rollFileVersion = 1

type rollHead struct {
	Version int    `json:"version"`
	Tree    string `json:"tree"`
	Root    string `json:"root"`
	// Top is the inode of the tree's top folder: a copy put in its place
	// is another tree.
	Top   uint64 `json:"top"`
	Count int    `json:"count"`
}

// rollDir is the folder, in INDEX_BASE, of the files of what is noted, one
// for each tree.
const rollDir = "rollup-seen"

// rollFile is the file of what is noted for tree.
func (ix *Indexer) rollFile(tree string) string {
	h := sha256.Sum256([]byte(tree))
	return filepath.Join(ix.P.IndexBase, rollDir, hex.EncodeToString(h[:8]))
}

func (ix *Indexer) rollHead(tree string, n int) (rollHead, bool) {
	st, err := os.Stat(tree)
	if err != nil {
		return rollHead{}, false
	}
	top, _, ok := stampOf(st)
	return rollHead{Version: rollFileVersion, Tree: tree, Root: ix.P.KBRoot, Top: top, Count: n}, ok
}

// loadRolls takes what is noted for the tree in use, and answers whether
// there was any: a file missing, cut short, or of another tree or version
// is none.
func (ix *Indexer) loadRolls() bool {
	tree := ix.P.GufiIndex
	b, err := os.ReadFile(ix.rollFile(tree))
	i := bytes.IndexByte(b, '\n')
	if err != nil || i < 0 {
		return false
	}
	var h rollHead
	want, ok := ix.rollHead(tree, 0)
	if json.Unmarshal(b[:i], &h) != nil || !ok || h.Version != want.Version || h.Tree != want.Tree || h.Root != want.Root || h.Top != want.Top {
		return false
	}
	body := b[i+1:]
	if h.Count < 0 || len(body) != 16*h.Count {
		return false
	}
	seen := make(map[uint64]int64, h.Count)
	for k := 0; k < len(body); k += 16 {
		seen[binary.LittleEndian.Uint64(body[k:])] = int64(binary.LittleEndian.Uint64(body[k+8:]))
	}
	ix.rolls.mu.Lock()
	ix.rolls.seen = seen
	ix.rolls.mu.Unlock()
	return true
}

// saveRolls keeps what is noted for tree, readable by the Studio's account
// alone and put in place whole.
func (ix *Indexer) saveRolls(tree string, seen map[uint64]int64) error {
	h, ok := ix.rollHead(tree, len(seen))
	if !ok {
		return os.ErrNotExist
	}
	head, _ := json.Marshal(h)
	b := make([]byte, 0, len(head)+1+16*len(seen))
	b = append(append(b, head...), '\n')
	for ino, ctime := range seen {
		b = binary.LittleEndian.AppendUint64(b, ino)
		b = binary.LittleEndian.AppendUint64(b, uint64(ctime))
	}
	file := ix.rollFile(tree)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// noteBuilt notes every database of tree, which the Studio has just written
// whole, so that the start that puts it in use need not look in them all.
func (ix *Indexer) noteBuilt(tree string) {
	// Nothing is noted that was not looked in: each database is looked in,
	// several at once as the pass does, with the stat from before the look.
	type db struct {
		p  string
		st fs.FileInfo
	}
	work := make(chan db)
	var mu sync.Mutex
	var wg sync.WaitGroup
	seen := map[uint64]int64{}
	for range min(8, max(1, runtime.GOMAXPROCS(0))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range work {
				ino, ctime, ok := stampOf(d.st)
				if !ok || !notable(ctime) || openDatabase(d.p) != "" {
					continue
				}
				mu.Lock()
				seen[ino] = ctime
				mu.Unlock()
			}
		}()
	}
	filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "db.db" {
			return nil
		}
		if st, err := d.Info(); err == nil {
			work <- db{p, st}
		}
		return nil
	})
	close(work)
	wg.Wait()
	if err := ix.saveRolls(tree, seen); err != nil {
		ix.Log.Write("index: what was built is not noted, so the next start looks in every database: " + err.Error())
	}
	if tree == ix.P.GufiIndex {
		ix.rolls.mu.Lock()
		ix.rolls.seen = seen
		ix.rolls.mu.Unlock()
	}
}

// removeRolls removes what is noted for any tree but keep.
func (ix *Indexer) removeRolls(keep ...string) {
	files, _ := filepath.Glob(filepath.Join(ix.P.IndexBase, rollDir, "*"))
	for _, f := range files {
		mine := false
		for _, t := range keep {
			mine = mine || t != "" && (f == ix.rollFile(t) || f == ix.rollFile(t)+".tmp")
		}
		if !mine {
			os.Remove(f)
		}
	}
}

// lookingLine is what the card and the log say while a start looks in every
// database.
const lookingLine = "The Studio is checking every database of the index for what GUFI's rollup writes, as at every start that has no note of them. The library opens to people by itself when that is done; no administrator needs to do anything."

// checkingLine is what the card says while a start checks the index in a
// shorter way: what changed while the Studio was stopped, or, for up to 20
// seconds, whether another Studio on the same INDEX_BASE does the index
// work.
const checkingLine = "The Studio is checking the index as it starts. The library opens to people by itself when that is done; no administrator needs to do anything."

// beginLooking is the start of the process that does the index work (holds
// the index lock), before anything else of it: on, the tree's top folder is
// closed to other accounts and the pass looks in each database changed
// while the Studio was stopped, every one where none is noted (openAtStart,
// endLooking); off, nothing is noted. Not known keeps what is noted.
func (ix *Indexer) beginLooking() {
	if ix.App == nil || ix.library != "" || ix.P.GufiIndex != ix.App.Cfg.GufiIndex {
		return
	}
	switch ix.inUse.State {
	case config.IndexOff:
		// Turned off: what the passes noted goes. Never on, nothing was.
		if ix.inUse.Chosen {
			os.RemoveAll(filepath.Join(ix.P.IndexBase, rollDir))
		}
	case config.IndexOn:
		all := !ix.loadRolls()
		ix.mu.Lock()
		ix.looking, ix.lookAll = true, all
		ix.mu.Unlock()
		if all {
			ix.Log.Write("index: " + lookingLine)
		}
		ix.closeTree(ix.P.GufiIndex)
		ix.removeRolls(ix.P.GufiIndex, ix.inUse.Choice.Tree)
	}
}

// othersIndex is the start of a process that does not do the index work,
// as another Studio on the same INDEX_BASE holds the index lock (or an old
// process of this one still does): it closes nothing, looks in nothing and
// notes nothing, and is on at once. While the other looks, the system
// refuses what people read of the tree by itself.
func (ix *Indexer) othersIndex() {
	if ix.App == nil || ix.library != "" || ix.P.GufiIndex != ix.App.Cfg.GufiIndex {
		return
	}
	ix.App.SetFolderChecking(false)
	// What LookAtStart found is kept up by this process's syncs, and it has
	// none: the Studio that does the index work keeps its own.
	ix.mu.Lock()
	ix.folderEmpty, ix.folderOther, ix.heldFolders = false, false, nil
	ix.mu.Unlock()
	if ix.inUse.State == config.IndexOn && ix.unknown == "" && ix.App.FolderState() == app.FoldersNotKnown {
		ix.App.SetFolderState(app.FoldersOn)
	}
}

// holdLook holds the start's look while STUDIO_INDEX_HOLD_FILE is there,
// for the bed to see a Studio while it looks.
func (ix *Indexer) holdLook(ctx context.Context) {
	for ix.holdFile != "" && exists(ix.holdFile) && ctx.Err() == nil {
		ix.mu.Lock()
		looking := ix.looking
		ix.mu.Unlock()
		if !looking {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// endLooking opens the library to people once a pass has looked in every
// database of the tree, after a start that had no note of them.
func (ix *Indexer) endLooking(log func(string)) {
	ix.mu.Lock()
	was := ix.looking
	all := ix.lookAll
	ix.looking, ix.lookAll = false, false
	ix.mu.Unlock()
	if ix.App != nil && ix.library == "" {
		ix.App.SetFolderChecking(false)
	}
	if was && ix.protected && ix.unknown == "" && ix.App != nil && ix.App.FolderState() == app.FoldersNotKnown {
		ix.App.SetFolderState(app.FoldersOn)
		if all {
			log("index: every database of the index has been looked in; the library opens to people as their folders allow")
		}
	}
}
