package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The main library's index with the permissions of the folders it is of
// (docs/ACCESS-CONTROL.md). GUFI, run by an account other than root, gives
// an index folder its source folder's mode, and not its owner, its group or
// its access control list. Where an administrator asks for it, each index
// folder here is given those too, so the kernel lets in the same people to
// both. It changes nothing about who reads the library in the Studio, which
// reads the index as its own account. Other libraries keep what they have.

type accessState struct {
	moved  bool
	failed string // why the last pass closed the index
	report *posixaccess.Report
	// rereading is how many folders are read again since the record of
	// groups was lost (config.IndexGroups).
	rereading int
	// record is why the second record of the setting, outside INDEX_BASE,
	// could not be read or written again at start: a line on the page
	// where there is a choice, never the state.
	record string
	// gufi is why people's own accounts have no GUFI to run on the index
	// (bringGufi), and inUse what the read as the administrator who turned
	// it on said once the new tree was in use (checkInUse): lines on the
	// page, never the state. inUseWaits is the administrator that read
	// waits for, whose own key is not back yet (readInUse), and
	// inUseReading the one it is being read as, now that it is.
	gufi, inUse, inUseWaits, inUseReading string
}

// dueRead is the read once the tree is in use, waiting for owner's own key.
type dueRead struct{ owner, name string }

// inUseReadTime is how long that read, run once the key is back, may take
// (inUseReadSaid, on the card); a test shortens it.
var inUseReadTime = 2 * time.Minute

const inUseReadSaid = "two minutes"

// turn is a lock whose wait ends with a context.
type turn struct {
	once sync.Once
	free chan struct{}
}

func (t *turn) take(ctx context.Context) bool {
	t.once.Do(func() { t.free = make(chan struct{}, 1) })
	select {
	case t.free <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (t *turn) give() { <-t.free }

// notKnown is what the main library's index answers while whether it
// follows its folders' permissions is not known (Indexer.unknown).
const notKnown = "The shared library's access setting cannot be read, so its index is not built or synced. An administrator can turn it off under Settings, Indexing, Libraries."

// savedAccess is the choice saved, read from the file once; off where it
// cannot be read, which Indexer.unknown says.
func (ix *Indexer) savedAccess() config.IndexAccess {
	if a := ix.choice.Load(); a != nil {
		return *a
	}
	a, _ := config.ReadIndexAccess(ix.P.IndexBase)
	ix.choice.Store(&a)
	return a
}

// saveAccess saves the choice, and keeps it for savedAccess.
func (ix *Indexer) saveAccess(a config.IndexAccess) error {
	err := config.SaveIndexAccess(ix.P.IndexBase, a)
	if err != nil {
		// What the file holds now is not known: read it again.
		ix.choice.Store(nil)
		return err
	}
	ix.choice.Store(&a)
	return nil
}

// FollowsFiles reports whether the index in use is the main library's built
// with its source's permissions. It holds from the start to the end of the
// run: a choice saved since is for the next start.
func (ix *Indexer) FollowsFiles() bool { return ix.library == "" && ix.protected }

func (ix *Indexer) mirror() *posixaccess.Mirror {
	if !ix.FollowsFiles() {
		return nil
	}
	return ix.newMirror()
}

func (ix *Indexer) newMirror() *posixaccess.Mirror {
	return &posixaccess.Mirror{Src: ix.P.KBRoot, Made: madeFrom}
}

// madeFrom is the folder GUFI read as it made the index folder at index.
func madeFrom(index string) (f posixaccess.Folder, ok bool) {
	db, err := sql.Open("sqlite", sqliteuri.File(filepath.Join(index, "db.db"), "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return f, false
	}
	defer db.Close()
	var ino string
	var dev int64
	if db.QueryRow("SELECT CAST(inode AS TEXT), dev, crtime FROM summary WHERE isroot = 1 LIMIT 1").Scan(&ino, &dev, &f.Born) != nil {
		return f, false
	}
	f.Dev = uint64(dev)
	f.Ino, err = strconv.ParseUint(ino, 10, 64)
	return f, err == nil
}

func (ix *Indexer) movedAway() bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.access.moved
}

// stagingAt is the folder a job builds a tree for dest in: with the
// Studio's other data, or beside dest where it was given a place of its
// own, perhaps on another file system.
func (c *jobCtx) stagingAt(dest, name string) string {
	if within(c.ix.P.IndexDir, dest) {
		return filepath.Join(c.ix.P.IndexDir, name)
	}
	return filepath.Join(filepath.Dir(dest), "."+name)
}

// placing runs put, which gives a tree its permissions and puts it in the
// index in use, with no pass over that index meanwhile (Indexer.treeMu).
func (c *jobCtx) placing(put func() error) error {
	if !c.ix.treeMu.take(c.ctx) {
		return ErrCancelled
	}
	defer c.ix.treeMu.give()
	if c.aborted() {
		return ErrCancelled
	}
	return put()
}

// mirrorTo gives the index folder at tree, which is of the folder rel, its
// source's permissions, where the index takes them; fresh is one just
// built (posixaccess.Mirror.Tree). held is Report.Held.
func (c *jobCtx) mirrorTo(rel, tree string, alone, fresh bool) (held bool, err error) {
	if c.mirror == nil {
		return false, nil
	}
	rep, err := c.mirror.Tree(c.ctx, rel, tree, alone, fresh)
	if err == nil && fresh {
		// Before it opens: a pass after it has to know.
		err = c.ix.keepRelied(c.mirror.Relied(), c.mirror.Missed())
	}
	if err != nil {
		return false, fmt.Errorf("the index's permissions: %w", err)
	}
	if rel == "" && !alone {
		c.ix.keepReport(rep)
	}
	return rep.Held, nil
}

// withholdAttributes takes out of the index tree at built, just made of the
// folder src, the extended attributes of files that not everyone who can open
// their folder can read. GUFI 0.8.1 puts every file's in the folder's own
// database, whoever owns the file and whatever its mode.
func (c *jobCtx) withholdAttributes(built, src string) error {
	if c.mirror == nil {
		return nil
	}
	var firstErr error
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(sideBySide, max(c.threads-1, 1))
	err := filepath.WalkDir(built, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "db.db" {
			return err
		}
		if c.aborted() {
			return ErrCancelled
		}
		rel, err := filepath.Rel(built, filepath.Dir(p))
		if err != nil {
			return err
		}
		slots.run(&wg, func() {
			if err := withholdIn(c.mirror, p, filepath.Join(src, rel)); err != nil {
				mu.Lock()
				defer mu.Unlock()
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", p, err)
				}
			}
		})
		return nil
	})
	wg.Wait()
	if err == nil {
		err = firstErr
	}
	if err != nil {
		return fmt.Errorf("the files' attributes: %w", err)
	}
	return nil
}

// WithholdAttributes is withholdAttributes, one folder at a time, for an
// index tree built outside an indexing job, as a test's or a tool's is.
func WithholdAttributes(m *posixaccess.Mirror, built, src string) error {
	return filepath.WalkDir(built, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "db.db" {
			return err
		}
		rel, err := filepath.Rel(built, filepath.Dir(p))
		if err != nil {
			return err
		}
		return withholdIn(m, p, filepath.Join(src, rel))
	})
}

// withholdIn is withholdAttributes for one database, of the folder src.
func withholdIn(m *posixaccess.Mirror, db, src string) error {
	// secure_delete: the values leave the pages they were on.
	h, err := sql.Open("sqlite", sqliteuri.File(db, "_pragma=busy_timeout(60000)&_pragma=synchronous(0)&_pragma=secure_delete(1)"))
	if err != nil {
		return err
	}
	defer h.Close()
	h.SetMaxOpenConns(1)
	type entry struct {
		name, ino string
		from      posixaccess.Folder
	}
	var files []entry
	rs, err := h.Query("SELECT name, CAST(inode AS TEXT), dev, crtime FROM entries WHERE inode IN (SELECT inode FROM xattrs_pwd)")
	if err != nil {
		return err
	}
	defer rs.Close()
	for rs.Next() {
		var e entry
		var dev int64
		if err := rs.Scan(&e.name, &e.ino, &dev, &e.from.Born); err != nil {
			return err
		}
		e.from.Dev = uint64(dev)
		e.from.Ino, _ = strconv.ParseUint(e.ino, 10, 64)
		files = append(files, e)
	}
	if err := rs.Err(); err != nil || len(files) == 0 {
		return err
	}
	rs.Close()
	dir, _, dst, derr := posixaccess.Opened(src)
	held := derr == nil && dst.IsDir()
	if held {
		m.Judged(src, dir)
	}
	for _, e := range files {
		if held {
			// The file GUFI read, and not another by its name, asked what
			// its text is asked (mayRead).
			if file, now, fst, err := posixaccess.Opened(filepath.Join(src, e.name)); err == nil && fst.Mode().IsRegular() && now.Same(e.from) &&
				textAllowed(dst, fst) && m.CoversFile(dir, file) {
				continue
			}
		}
		if _, err := h.Exec("DELETE FROM xattrs_pwd WHERE inode = ?", e.ino); err != nil {
			return err
		}
	}
	return nil
}

// labelWithheld tells which of the main library's files keep a label put on
// them out of their folder's database, where it is written at once: those
// that not everyone who reads that can read, asked of the file and its
// folder opened as its text is asked. Nil where none does.
func (ix *Indexer) labelWithheld() func(dir, file *os.File, db string) bool {
	if ix.unknown != "" {
		// Nothing goes into an index not known to be protected.
		return func(*os.File, *os.File, string) bool { return true }
	}
	m := ix.mirror()
	if m == nil {
		return nil
	}
	return func(dir, file *os.File, db string) bool {
		dst, derr := dir.Stat()
		fst, ferr := file.Stat()
		if derr != nil || ferr != nil || !textAllowed(dst, fst) || !m.CoversDatabase(db, file) {
			return true
		}
		if err := ix.keepRelied(m.Relied(), m.Missed()); err != nil {
			ix.Log.Write("index: " + err.Error())
			return true
		}
		return false
	}
}

// closeOld closes the index folder at p, about to be replaced, to other
// accounts: it is moved aside under another name and removed, and its text
// may be of files that fewer people can read now.
func (c *jobCtx) closeOld(p string) {
	if c.mirror != nil {
		c.ix.closeTree(p)
	}
}

func (ix *Indexer) closeTree(p string) {
	if err := os.Chmod(p, 0o700); err != nil && !errors.Is(err, fs.ErrNotExist) {
		ix.Log.Write("index: " + p + " could not be closed to other accounts: " + err.Error())
	}
}

// mirrorAll closes what the live index opens and its source no longer does:
// a folder's own change, or one of a folder above the library, which no
// sync sees. It answers the folders to read again before their databases
// open to more than they do. Where it cannot go over all of them, the index
// is closed to other accounts until a sync can.
func (ix *Indexer) mirrorAll(ctx context.Context, log func(string)) map[string]bool {
	if !ix.treeMu.take(ctx) {
		return nil
	}
	defer ix.treeMu.give()
	m := ix.mirror()
	if m == nil || ix.movedAway() {
		return nil
	}
	if !exists(filepath.Join(ix.P.GufiIndex, "db.db")) {
		ix.endLooking(log)
		return nil
	}
	if ix.passing != nil {
		ix.passing()
	}
	m.Ctx = ctx
	ix.reliedMu.Lock()
	groups, gerr := config.ReadIndexGroups(ix.P.IndexBase)
	ix.reliedMu.Unlock()
	if gerr != nil {
		groups.Unsure = true
		log("index: the record of the groups by which accounts may read the indexed text is lost: " + gerr.Error())
	}
	// What anyone who may have left a group can open is closed, and stays so
	// until it is read again.
	m.AllLeft = groups.Unsure
	// Each pass over the tree goes by what the one before it noted
	// (rollup.go): a database it closed is looked in again, and closed again.
	pass := func() (posixaccess.Report, error) {
		foreign, done := ix.rolls.pass(log)
		m.Foreign = foreign
		rep, err := m.Tree(ctx, "", ix.P.GufiIndex, false, false)
		if err == nil && ctx.Err() == nil && done(true) {
			ix.rolls.mu.Lock()
			seen := ix.rolls.seen
			ix.rolls.mu.Unlock()
			if err := ix.saveRolls(ix.P.GufiIndex, seen); err != nil {
				log("index: what the pass looked in is not noted, so the next start looks in every database: " + err.Error())
			}
		}
		return rep, err
	}
	rep, err := pass()
	if err == nil {
		// After what a folder alone decides, as the system may take its time
		// to say who is in which group.
		left, back := changedGroups(ctx, groups)
		m.Left = map[uint32]bool{}
		for _, in := range []map[uint32][]uint32{left, back} {
			for id := range in {
				m.Left[id] = true
			}
		}
		if len(m.Left) > 0 {
			log(fmt.Sprintf("index: %d account(s) left a group that lets them read files, or are in one again; the folders that name them are read again", len(m.Left)))
			first := rep
			if rep, err = pass(); err == nil {
				rep.Open += first.Open
				rep.Stale = append(rep.Stale, first.Stale...)
			}
		}
		if err == nil && (len(m.Left) > 0 || groups.Unsure) {
			err = ix.settleGroups(left, back)
		}
	}
	if err == nil && ctx.Err() == nil {
		ix.endLooking(log)
	}
	if err != nil {
		if ctx.Err() == nil {
			ix.closeTree(ix.P.GufiIndex)
			ix.mu.Lock()
			ix.access.failed = err.Error()
			starting := ix.looking
			ix.mu.Unlock()
			// The start's pass: it no longer opens by itself, but at the
			// next sync that can finish (endLooking, which it leaves to).
			if starting && ix.App != nil && ix.library == "" && ix.App.FolderState() == app.FoldersNotKnown {
				ix.App.SetFolderWaitsForSync()
			}
			log("index: its permissions could not all be brought in step with the library's, so it is closed to other accounts until a sync can: " + err.Error())
		}
		return nil
	}
	if rep.Open > 0 {
		log(fmt.Sprintf("index: %s of %s folders closed to accounts their source folder no longer lets in", enUS(rep.Open), enUS(rep.Folders)))
	}
	ix.keepReport(rep)
	stale := map[string]bool{}
	for _, rel := range rep.Stale {
		stale[rel] = true
	}
	ix.mu.Lock()
	if groups.Unsure || len(stale) == 0 {
		ix.access.rereading = len(stale)
	}
	ix.mu.Unlock()
	if groups.Unsure && len(stale) > 0 {
		log(fmt.Sprintf("index: the text of %s folder(s) is closed to other accounts and read again, for want of that record", enUS(len(stale))))
	}
	return stale
}

// changedGroups are the kept groups their accounts are no longer in (left),
// and those missed that they are in by now (back). An account whose groups
// the system cannot say just now is as it was.
func changedGroups(ctx context.Context, g config.IndexGroups) (left, back map[uint32][]uint32) {
	left, back = map[uint32][]uint32{}, map[uint32][]uint32{}
	ids := slices.AppendSeq(slices.Collect(maps.Keys(g.In)), maps.Keys(g.Missed))
	slices.Sort(ids)
	if ids = slices.Compact(ids); len(ids) == 0 {
		return left, back
	}
	said, _ := posixaccess.GroupsOf(ctx, ids)
	for id, now := range said {
		for _, was := range g.In[id] {
			if !slices.Contains(now, was) {
				left[id] = append(left[id], was)
			}
		}
		for _, was := range g.Missed[id] {
			if slices.Contains(now, was) {
				back[id] = append(back[id], was)
			}
		}
	}
	return left, back
}

// keepRelied adds to the kept groups (config.IndexGroups) those that text or
// a value now in the index rests on, and those missed. It makes the record
// where there is none; with an index in use that had one, what that said
// stays unknown until its text is read again.
func (ix *Indexer) keepRelied(used, missed map[uint32][]uint32) error {
	return ix.changeGroups(func(g *config.IndexGroups) bool {
		a, b := addGroups(&g.In, used), addGroups(&g.Missed, missed)
		return a || b
	})
}

// settleGroups keeps that left are no longer relied on, and that back are no
// longer missed, once the databases that name those accounts are closed.
func (ix *Indexer) settleGroups(left, back map[uint32][]uint32) error {
	return ix.changeGroups(func(g *config.IndexGroups) bool {
		g.Unsure = false
		dropGroups(g.In, left)
		dropGroups(g.Missed, back)
		addGroups(&g.Missed, left)
		return true
	})
}

// changeGroups gives the record to change, and keeps it where that says so.
func (ix *Indexer) changeGroups(change func(g *config.IndexGroups) bool) error {
	ix.reliedMu.Lock()
	defer ix.reliedMu.Unlock()
	g, err := config.ReadIndexGroups(ix.P.IndexBase)
	if err != nil {
		g = config.IndexGroups{In: map[uint32][]uint32{}, Unsure: ix.FollowsFiles() && exists(filepath.Join(ix.P.GufiIndex, "db.db"))}
	}
	if !change(&g) && err == nil {
		return nil
	}
	return config.SaveIndexGroups(ix.P.IndexBase, g)
}

func addGroups(to *map[uint32][]uint32, more map[uint32][]uint32) (changed bool) {
	for id, gs := range more {
		for _, g := range gs {
			if slices.Contains((*to)[id], g) {
				continue
			}
			if *to == nil {
				*to = map[uint32][]uint32{}
			}
			(*to)[id] = append((*to)[id], g)
			changed = true
		}
	}
	return changed
}

func dropGroups(from, gone map[uint32][]uint32) {
	if from == nil {
		return
	}
	for id, gs := range gone {
		from[id] = slices.DeleteFunc(from[id], func(g uint32) bool { return slices.Contains(gs, g) })
		if len(from[id]) == 0 {
			delete(from, id)
		}
	}
}

// accessFailed reports whether the last pass over the index closed it.
// Nothing but a pass over all of it opens it then.
func (ix *Indexer) accessFailed() bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.access.failed != ""
}

// openAtStart brings the index in step with what changed while the Studio
// was stopped, and opens one just moved, whether syncs run on their own or
// not.
func (ix *Indexer) openAtStart(ctx context.Context) {
	if ix.FollowsFiles() && ix.unknown == "" {
		ix.gufiAtStart()
	}
	ix.holdLook(ctx)
	if ix.FollowsFiles() && ix.unknown == "" {
		if ix.refusesIndexWork() == nil {
			ix.bringGufi(ctx)
		}
		a := ix.savedAccess()
		first := a.Leftover != "" || len(ix.plainTrees(a)) > 0
		ix.mirrorAll(ctx, ix.Log.Write)
		if ctx.Err() != nil {
			// The Studio stops: the next start looks again.
			return
		}
		ix.removeOpened()
		ix.RequestSweep(0)
		if first {
			ix.checkInUse(ctx)
		}
	}
}

// checkInUse reads the library as the administrator who turned it on, now
// that its new tree is in use, with the GUFI people run and the index's top
// (App.Providers.SharedReadCheck). What fails is said on the card and in
// the log, and nothing is closed by it: each person's reading says for
// itself what it cannot do.
func (ix *Indexer) checkInUse(ctx context.Context) {
	a := ix.savedAccess()
	if ix.App == nil || ix.App.Providers.SharedReadCheck == nil || a.ByID == "" {
		return
	}
	ix.readInUse(ctx, a.ByID, a.By, true)
}

// readInUse is that read as owner, named name on the card. With wait, where
// owner has no ACTIVATE key of their own in memory yet, as at the start
// after the restart that put the tree in use (their key comes back from
// their browser with their next request), it waits for that key and runs
// once it is set (Providers.OnOwnKey, ownKeyBack); the card says it waits.
func (ix *Indexer) readInUse(ctx context.Context, owner, name string, wait bool) {
	dir, why := ix.PeopleGufi()
	err := ix.App.Providers.SharedReadCheck(ctx, owner, dir, why, ix.P.GufiIndex)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// No answer in its time, as where the person's login on the
		// cluster hangs: said, so the card has its warning and Check again.
		err = fmt.Errorf("The cluster did not answer in %s.", inUseReadSaid)
	} else if ctx.Err() != nil {
		// The Studio stops: the next start looks again.
		return
	}
	var noKey *app.NoOwnKey
	if wait && errors.As(err, &noKey) && ix.App.Providers.OnOwnKey != nil {
		ix.mu.Lock()
		ix.access.inUse, ix.access.inUseWaits = "", name
		ix.inUseDue = &dueRead{owner: owner, name: name}
		hook := !ix.inUseHooked
		ix.inUseHooked = true
		ix.mu.Unlock()
		if hook {
			ix.App.Providers.OnOwnKey(ix.ownKeyBack)
		}
		return
	}
	line := ""
	if err != nil {
		msg := err.Error()
		var ae *apierr.Error
		if errors.As(err, &ae) {
			msg = ae.Message
		}
		line = fmt.Sprintf("Read as %s once this index was in use: %s Nothing was closed for it.", name, strings.TrimSpace(msg))
		ix.Log.Write("index: " + line)
	}
	ix.mu.Lock()
	ix.access.inUse, ix.access.inUseWaits, ix.access.inUseReading = line, "", ""
	ix.inUseDue = nil
	ix.mu.Unlock()
}

// ownKeyBack is Providers.OnOwnKey's: the read waiting for owner's own key
// runs, once, now that it is set. The start that found it waiting is over
// by then, and its context with it: the read has one of its own.
func (ix *Indexer) ownKeyBack(owner string) {
	ix.mu.Lock()
	d := ix.inUseDue
	if d == nil || d.owner != owner {
		ix.mu.Unlock()
		return
	}
	ix.inUseDue = nil
	ix.access.inUseWaits, ix.access.inUseReading = "", d.name
	ix.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), inUseReadTime)
		defer cancel()
		ix.readInUse(ctx, d.owner, d.name, false)
	}()
}

// keyBackFor brings back the own key of the administrator asking in r from
// their browser where the read once the tree is in use waits for it, which
// then runs (ownKeyBack).
func (ix *Indexer) keyBackFor(r *http.Request) {
	u := auth.UserOf(r)
	ix.mu.Lock()
	d := ix.inUseDue
	ix.mu.Unlock()
	if u == nil || d == nil || d.owner != u.ID || ix.App.Providers.PersonalCred == nil {
		return
	}
	ix.App.Providers.PersonalCred(u.ID, r.Header.Get("Cookie"))
}

func (ix *Indexer) keepReport(rep posixaccess.Report) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.access.report, ix.access.failed = &rep, ""
}

// stagingDirs are the folders this index's jobs build in (stagingAt): with
// the Studio's other data, and beside the tree where it has its own place.
func (ix *Indexer) stagingDirs() []string {
	dirs := []string{ix.P.IndexDir}
	if ix.library == "" && !within(ix.P.IndexDir, ix.P.GufiIndex) {
		dirs = append(dirs, filepath.Dir(ix.P.GufiIndex))
	}
	return dirs
}

// removeLeftover finishes, as the server starts, what turning the index's
// permissions on or off left (startAccess), as config.ResolveIndex found
// it; nothing else decides which tree is in use. With no choice saved it
// does nothing. A tree is removed only where it is not the one in use, and
// is closed to other accounts first. Not known, nothing is removed or
// moved, and every tree it may concern is closed. For another main folder,
// that folder's tree stays closed until it is the main one again. Turned
// off, the plain tree in use opens and the protected one is removed. Turned
// on, the plain one it replaced stays closed until the new one has opened
// (openAtStart).
func (ix *Indexer) removeLeftover() {
	in := ix.inUse
	if ix.library != "" || (!in.Chosen && in.State == config.IndexOff) {
		return
	}
	ix.settleNextSync()
	// Not known where the sync state could not be put in place.
	in = ix.inUse
	a := ix.savedAccess()
	saved := a
	if in.State != config.IndexOff {
		// The plain trees of other main folders, put aside or at the
		// default place, hold text no folder's permissions chose: closed
		// while it is not off. One opens again with its folder, off
		// (ReconcileFolder).
		for _, p := range ix.otherPlainTrees() {
			ix.closeTree(p)
		}
	}
	if in.State == config.IndexNotKnown {
		for _, p := range ix.treesOf(a) {
			ix.closeTree(p)
		}
		return
	}
	if in.Other {
		// Another main folder's: its tree stays as it is, closed, until
		// that folder is the main one again; one a stop cut off is
		// removed.
		for _, p := range []string{a.Tree, filepath.Join(ix.stashDir(a.Root), "gufi")} {
			if p != "" && exists(p) {
				ix.closeTree(p)
			}
		}
		// Its copy of GUFI for everyone is made again with it.
		ix.removeGufiCopy(a.Tree)
		changed := false
		// Never the tree in use here: two main folders of one name share
		// the default place.
		if a.Pending != "" && a.Pending != a.Tree && a.Pending != ix.P.GufiIndex && ix.removeTree(a.Pending, "an index a stop cut off") {
			a.Pending, changed = "", true
		}
		if in.State == config.IndexOff && a.InUse != "" {
			// Off from this start, the library open to everyone: the
			// folders' permissions, back with that folder, are in use
			// from the start that puts them in use again.
			a.InUse, changed = "", true
		}
		if changed {
			if err := ix.saveAccess(a); err != nil {
				ix.Log.Write("index: " + err.Error())
			}
		}
		return
	}
	if ix.protected {
		ix.removeReplaced()
		// GUFI's format of the library, written before its folders'
		// permissions: its text, closed since it was turned on, goes at
		// the start that puts the new tree in use.
		if ext := filepath.Join(ix.P.IndexDir, "extdb"); exists(ext) {
			ix.removeTree(ext, "GUFI's format of the library from before its folders' permissions")
		}
	}
	changed := false
	if in.State == config.IndexOn && ix.unknown == "" && a.On && ix.forHere(a) {
		if a.InUse == "" {
			// The first start to put it in use since it was turned on:
			// the process's start, before any chat of it began.
			a.InUse, changed = ix.processStart(), true
		}
		if ix.App != nil {
			ix.App.SetFolderInUse(a.InUse)
		}
	}
	if a.Pending != "" && a.Pending != ix.P.GufiIndex && ix.pendingGone(a.Pending) {
		// A copy of GUFI made for it, where it was cut off before its
		// choice was saved.
		if a.Pending != a.Tree {
			ix.removeGufiCopy(a.Pending)
		}
		a.Pending, changed = "", true
	}
	if a.On {
		// The plain trees of this folder hold text its folders do not
		// open to all: closed until the new one has opened.
		for _, p := range ix.plainTrees(a) {
			ix.closeTree(p)
		}
	} else {
		// The plain tree is the one in use from this start: it opens as
		// GUFI makes it, with its source's mode.
		if st, err := os.Stat(ix.P.KBRoot); err == nil && exists(ix.P.GufiIndex) {
			if err := os.Chmod(ix.P.GufiIndex, st.Mode().Perm()); err != nil {
				ix.Log.Write("index: " + err.Error())
			}
		}
		if a.Leftover != "" && a.Leftover != ix.P.GufiIndex {
			if placeAway(a.Leftover) {
				// Its disk may not be mounted yet: kept in mind, and
				// closed and removed at a start that finds it.
				ix.Log.Write("index: the index with the folders' permissions at " + a.Leftover + " is not there now, nor anything beside it; it is removed once it is")
			} else if ix.removeTree(a.Leftover, "the index with the folders' permissions") {
				ix.removeGufiCopy(a.Leftover)
				a.Leftover, changed = "", true
			}
		}
		if a.Leftover == "" && a.Pending == "" {
			// Nothing of it is left. The choice that says off stays, and
			// decides: a record outside INDEX_BASE that comes back (a home
			// restored from a backup made while it was on) never makes it
			// lost. That record is removed after the choice.
			if err := config.RemoveIndexGroups(ix.P.IndexBase); err != nil {
				ix.Log.Write("index: the record of groups is left: " + err.Error())
				return
			}
			// Compared with the choice as saved: a has lost what was
			// removed at this start, which must be saved too.
			off := config.IndexAccess{Root: a.Root, KBRoot: a.KBRoot, At: a.At, By: a.By}
			if off != saved {
				if err := ix.saveAccess(off); err != nil {
					ix.Log.Write("index: " + err.Error())
					return
				}
			}
			if err := ix.removeRecord(ix.P.KBRoot); err != nil {
				ix.Log.Write("index: the record of the setting outside INDEX_BASE is left: " + err.Error())
			}
			return
		}
	}
	if changed {
		if err := ix.saveAccess(a); err != nil {
			ix.Log.Write("index: " + err.Error())
		}
	}
}

// pendingGone sets aside the tree a stop cut off at p, a place not in use,
// closed first, under a free name the staging copies' pattern matches in
// its own folder, and the copies beside it, and removes them in the
// background (removeAside): a large tree does not hold the start. It
// answers whether nothing of it is left there, so that the place stays in
// the record until a start finds neither it nor a copy beside it, since no
// other start looks there (removeStaging looks in the index folder and
// beside the tree in use at every start). Where the tree cannot be set
// aside (a disk that is read-only or full), it is removed now, as before;
// where that fails too, it stays, closed, and the log says so.
func (ix *Indexer) pendingGone(p string) bool {
	dir := filepath.Dir(p)
	left := false
	if exists(p) {
		like := ".gufi.staging-0"
		if dir == ix.P.IndexDir {
			like = "gufi.staging-0"
		}
		ix.closeTree(p)
		if _, err := setAsideAs(p, filepath.Join(dir, like)); err != nil {
			ix.Log.Write("index: an index a stop cut off at " + p + " could not be set aside, so it is removed now: " + err.Error())
			left = !ix.removeTree(p, "an index a stop cut off")
		}
	}
	if slices.Contains(ix.stagingDirs(), dir) {
		return !left
	}
	aside := ix.setAsideIn(dir)
	left = left || stagingIn(dir)
	ix.removeAside(aside, "what a stop cut off at and beside "+p)
	return !left
}

// stagingIn is whether a staging copy, set aside or not, is in dir.
func stagingIn(dir string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && stagingName.MatchString(e.Name()) {
			return true
		}
	}
	return false
}

// placeAway is whether the tree at p is not there and its place is not
// there or empty, as a mount point is while its disk is not mounted.
func placeAway(p string) bool {
	if exists(p) {
		return false
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	return err != nil || len(entries) == 0
}

// treesOf is every tree the choice a may concern: those it names, this
// folder's plain one and one put aside, wherever they are.
func (ix *Indexer) treesOf(a config.IndexAccess) []string {
	var out []string
	for _, p := range []string{a.Tree, a.Leftover, a.Pending, ix.inUse.Record.Tree, ix.P.GufiIndex, ix.defaultTree(), filepath.Join(ix.stashDir(ix.P.KBRoot), "gufi")} {
		if p != "" && !slices.Contains(out, p) && exists(p) {
			out = append(out, p)
		}
	}
	return out
}

// otherPlainTrees are the trees of main folders other than this one, put
// aside or at the default place.
func (ix *Indexer) otherPlainTrees() []string {
	var out []string
	aside, _ := filepath.Glob(filepath.Join(ix.P.Stash, "*", "gufi"))
	here, _ := filepath.Glob(filepath.Join(ix.P.IndexDir, "gufi", "*"))
	for _, p := range append(aside, here...) {
		if p != ix.P.GufiIndex && p != ix.defaultTree() && p != filepath.Join(ix.stashDir(ix.P.KBRoot), "gufi") {
			out = append(out, p)
		}
	}
	return out
}

// plainTrees are this folder's trees built without the permissions, while
// the one in use is built with them: the one it replaced, and those at the
// default place or put aside for this folder.
func (ix *Indexer) plainTrees(a config.IndexAccess) []string {
	var out []string
	for _, p := range []string{a.Leftover, ix.defaultTree(), filepath.Join(ix.stashDir(ix.P.KBRoot), "gufi")} {
		if p != "" && p != ix.P.GufiIndex && !slices.Contains(out, p) && exists(p) {
			out = append(out, p)
		}
	}
	return out
}

// removeTree closes the tree at p to other accounts, then removes it, what
// is said in the log; true where it is gone. One that cannot be removed
// stays closed.
func (ix *Indexer) removeTree(p, what string) bool {
	if !exists(p) {
		return true
	}
	ix.closeTree(p)
	if err := removeWhole(p); err != nil {
		ix.Log.Write("index: " + what + " could not be removed, and is closed to other accounts: " + err.Error())
		return false
	}
	ix.Log.Write("index: removed " + what + " at " + p)
	return true
}

// removeOpened removes this folder's plain trees, closed since the start,
// once the one in use has opened at this start.
func (ix *Indexer) removeOpened() {
	a := ix.savedAccess()
	if ix.accessFailed() {
		return
	}
	for _, p := range ix.plainTrees(a) {
		ix.removeTree(p, "the earlier index")
	}
	if a.Leftover != "" && !exists(a.Leftover) {
		a.Leftover = ""
		if err := ix.saveAccess(a); err != nil {
			ix.Log.Write("index: " + err.Error())
		}
	}
}

// removeReplaced removes the trees the one in use replaced (swapIn) that a
// stop kept from being removed, where that one takes its source's
// permissions: the text in them was chosen for an earlier time.
func (ix *Indexer) removeReplaced() {
	for _, p := range swapLeftovers(ix.P.GufiIndex) {
		if _, rest, _ := strings.Cut(filepath.Base(p), ".old-"); !replacedName.MatchString(rest) {
			continue
		}
		if err := rmTree(p); err != nil {
			ix.Log.Write("index: an index no longer in use could not be removed: " + err.Error())
		}
	}
}

// closeOwn says whether the Studio's own files that name the main
// library's files or hold their text are its account's alone
// (posixaccess.OwnNames), and with on closes those there now. Off, those
// already closed stay so.
func (ix *Indexer) closeOwn(on bool) map[string]fs.FileMode {
	posixaccess.SetOwnClosed(on)
	if !on {
		return nil
	}
	was, err := posixaccess.CloseOwnFrom(ix.P.IndexBase, ix.P.IndexDir, filepath.Dir(ix.P.LogDir))
	if err != nil {
		ix.Log.Write("index: the Studio's own files could not all be closed to other accounts: " + err.Error())
	}
	return was
}

// replacedName is what swapIn adds: the process and the time.
var replacedName = regexp.MustCompile(`^\d+-\d+$`)

// defaultTree is the index tree's place with the Studio's other data.
func (ix *Indexer) defaultTree() string {
	return filepath.Join(ix.P.IndexDir, "gufi", filepath.Base(ix.P.KBRoot))
}

// accessOffered is why the choice cannot be made here; "" where it can.
func (ix *Indexer) accessOffered() string {
	switch {
	case ix.App != nil && !ix.App.Cfg.AuthEnabled():
		// Where one person uses the Studio, there is no one else to keep out.
		return "It is for a Studio people sign in to."
	case !posixaccess.CanMirror:
		return "It needs the Studio to run on Linux."
	case ix.Hooks.OtherFormat():
		return "The main library's text is kept in GUFI's common format, whose databases do not carry permissions yet."
	}
	if m, ok := mountOf(ix.P.IndexBase); ok && posixaccess.WithContainer(m.Kind) {
		return fmt.Sprintf("INDEX_BASE (%s) is on %s, a disk that goes with the container or the machine: the setting kept there would go with it, and the next one would start with the whole library open. Put INDEX_BASE on a volume that outlives it, such as a folder bound in from the host, and turn it on there.", ix.P.IndexBase, m.Kind)
	}
	return ""
}

// mountOf is posixaccess.MountOf; tests stand in for it.
var mountOf = posixaccess.MountOf

// mountWhy is what turning it on means where INDEX_BASE is on a disk of
// its own, not /'s, and the launch does not require it: a start without
// that disk, or with another there, cannot be told from a second Studio at
// the path, so it is off. "" where it is on /'s disk, where that is not
// known, or where the launch requires it (it then stays closed).
func (ix *Indexer) mountWhy() string {
	if ix.inUse.Required {
		return ""
	}
	m, ok := mountOf(ix.P.IndexBase)
	if !ok || m.Point == "/" {
		return ""
	}
	return fmt.Sprintf("INDEX_BASE (%s) is on a disk of its own, mounted at %s. A start without that disk cannot tell the setting was on, so everyone who signs in opens the whole library. Launched with STUDIO_FOLDER_PERMISSIONS=required, it stays closed instead.", ix.P.IndexBase, m.Point)
}

// place checks the folder an administrator names for the index tree, and
// is the tree it would hold.
func (ix *Indexer) place(raw string) (place, tree string, err error) {
	if raw == "" {
		return "", ix.defaultTree(), nil
	}
	if !filepath.IsAbs(raw) || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", "", apierr.New(400, "Give the folder's full path.")
	}
	place = filepath.Clean(raw)
	if _, err := os.Stat(filepath.Dir(place)); err != nil {
		// Never made here: a disk not mounted yet would have it made on
		// the folder it is mounted on.
		return "", "", apierr.New(400, "%s is not there. Make sure its disk is there (mounted), or make the folder first.", filepath.Dir(place))
	}
	// The part that is there already, its links followed.
	there := place
	for !exists(there) {
		there = filepath.Dir(there)
	}
	rest, _ := filepath.Rel(there, place)
	there = realPath(there)
	place = filepath.Join(there, rest)
	for _, d := range []struct{ p, what string }{{ix.P.KBRoot, "the main library"}, {ix.P.IndexBase, "the Studio's own data"}, {ix.P.IndexDir, "the Studio's own data"}} {
		if r := realPath(d.p); within(place, r) || within(r, place) {
			return "", "", apierr.New(400, "%s is in or around %s (%s). Choose a folder of its own.", place, d.what, d.p)
		}
	}
	if st, err := os.Lstat(place); err == nil && !st.IsDir() {
		return "", "", apierr.New(400, "%s is not a folder.", place)
	}
	if at, why := posixaccess.Loose(place); at != "" {
		return "", "", apierr.New(400, "The index cannot be kept at %s: %s, %s.", place, at, why)
	}
	if !writableDir(there) {
		return "", "", apierr.New(400, "The Studio's account cannot write in %s.", there)
	}
	tree = filepath.Join(place, filepath.Base(ix.P.KBRoot))
	if _, err := os.Lstat(tree); err == nil && tree != ix.P.GufiIndex {
		if ix.unknown == "" || !ix.inUse.Lost || tree != ix.inUse.Record.Tree {
			return "", "", apierr.New(400, "%s is there already. Choose another folder, or remove it.", tree)
		}
		// The tree of the setting that was lost: built beside it, which
		// is removed once the new one is in use.
		tree = ix.freeTree(place, tree)
	}
	return place, tree, nil
}

// freeTree is a tree name in place for the main folder that is neither
// there nor not, beside the tree it replaces.
func (ix *Indexer) freeTree(place, not string) string {
	base := filepath.Base(ix.P.KBRoot)
	tree := filepath.Join(place, base)
	for n := 2; exists(tree) || tree == not; n++ {
		tree = filepath.Join(place, fmt.Sprintf("%s-%d", base, n))
	}
	return tree
}

// placeFor is place; moved, the place the setting had, with a tree name
// free in it beside the tree of where the library was.
func (ix *Indexer) placeFor(raw string, moved bool) (place, tree string, err error) {
	if !moved {
		return ix.place(raw)
	}
	a := ix.savedAccess()
	if a.Place == "" {
		return "", "", apierr.New(409, "The setting names no place to build the index in.")
	}
	tree = ix.freeTree(a.Place, a.Tree)
	if at, why := posixaccess.Loose(a.Place); at != "" {
		return "", "", apierr.New(409, "The index cannot be kept at %s: %s, %s.", a.Place, at, why)
	}
	return a.Place, tree, nil
}

// reached says who can get to an index tree at all.
func reached(tree string) string {
	for !exists(filepath.Dir(tree)) {
		tree = filepath.Dir(tree)
	}
	at, err := posixaccess.Blocked(tree)
	if err != nil {
		return ""
	}
	if at == "" {
		return "Every account on this system can get to it."
	}
	return "Only the accounts " + at + " lets in can get to it."
}

// processStart is this process's start, as config.IndexAccess.InUse
// says a time; now where there is no App, or one made without app.New.
func (ix *Indexer) processStart() string {
	if ix.App == nil || ix.App.StartedAt().IsZero() {
		return isoNow()
	}
	return ix.App.StartedAt().UTC().Format("2006-01-02T15:04:05.000Z")
}

// forHere reports whether the choice a is for this main folder.
func (ix *Indexer) forHere(a config.IndexAccess) bool {
	if a.Root == "" {
		return false
	}
	same, err := config.SameRoot(a.Root, ix.P.KBRoot)
	return same && err == nil
}

// otherFolder is the choice saved for another main folder, which leaves it
// off for this one; ok false for none.
func (ix *Indexer) otherFolder() (a config.IndexAccess, ok bool) {
	a = ix.savedAccess()
	if a.Root == "" || ix.unknown != "" || ix.forHere(a) {
		return a, false
	}
	return a, true
}

// accessAnswer is what the page shows: the state as config.ResolveIndex
// found it at start, and the choice saved since.
func (ix *Indexer) accessAnswer() *accessView {
	a := ix.savedAccess()
	on := a.On && ix.forHere(a)
	v := &accessView{On: on, State: "off", Why: ix.accessOffered(), Tree: ix.P.GufiIndex, Moved: ix.movedAway(), Restarts: app.CanRestart(), RestartBy: app.RestartBy(), Required: ix.inUse.Required}
	switch {
	case ix.unknown != "":
		v.State, v.Unknown = "notKnown", ix.unknown
		v.Closed = ix.treesOf(a)
		v.Unread = !ix.inUse.Chosen && !ix.inUse.Lost && (!ix.inUse.Required || ix.choiceThere() != nil)
		v.Lost, v.MovedFrom, v.PlaceMissing, v.Rebuild = ix.inUse.Lost, ix.inUse.MovedFrom, ix.inUse.PlaceMissing, ix.inUse.Rebuild
		v.CanTurnOn = ix.onWhileNotKnown()
	case ix.protected:
		v.State, v.InUse = "on", true
	}
	if o, ok := ix.otherFolder(); ok && o.On {
		v.Other = &otherView{Root: o.Root, Tree: o.Tree}
	}
	if !a.On && a.Leftover != "" && placeAway(a.Leftover) {
		v.Awaited = a.Leftover
	}
	if ix.inUse.Chosen {
		ix.mu.Lock()
		v.RecordWhy = ix.access.record
		ix.mu.Unlock()
	}
	if ix.App.FolderChecking() {
		v.Looking = checkingLine
		ix.mu.Lock()
		if ix.looking && ix.lookAll {
			v.Looking = lookingLine
		}
		ix.mu.Unlock()
	}
	for _, r := range ix.inUse.Elsewhere {
		if ix.diskGone(r) {
			v.DiskGone = append(v.DiskGone, diskGoneLine(r))
			continue
		}
		v.Elsewhere = append(v.Elsewhere, elsewhereLine(r, !ix.chosenNow()))
	}
	if on {
		v.Place, v.At, v.By = a.Place, a.At, a.By
		v.Reached = reached(a.Tree)
		v.ByHand = ix.sweepInterval() <= 0
	}
	ix.mu.Lock()
	v.Report, v.Failed, v.Rereading = ix.access.report, ix.access.failed, ix.access.rereading
	v.Changing = ix.changingTo
	if ix.protected {
		v.Gufi, v.InUseCheck, v.InUseWaits, v.InUseReading = ix.access.gufi, ix.access.inUse, ix.access.inUseWaits, ix.access.inUseReading
	}
	ix.mu.Unlock()
	return v
}

type accessView struct {
	// On is the choice saved. State is whether the index in use follows the
	// folders' permissions: "off", "on", or "notKnown", Unknown saying why;
	// InUse, that it is "on". A choice saved is in use from the next start.
	// Restarts: the Studio can restart itself (app.CanRestart).
	On       bool   `json:"on"`
	State    string `json:"state"`
	InUse    bool   `json:"inUse"`
	Unknown  string `json:"unknown,omitempty"`
	Restarts bool   `json:"restarts"`
	Why      string `json:"why,omitempty"`
	Place    string `json:"place,omitempty"`
	Tree     string `json:"tree"`
	Reached  string `json:"reached,omitempty"`
	At       string `json:"at,omitempty"`
	By       string `json:"by,omitempty"`
	Moved    bool   `json:"moved,omitempty"`
	// Failed is why the last sync closed the index to other accounts;
	// ByHand, that only a sync someone starts keeps it in step.
	Failed string `json:"failed,omitempty"`
	ByHand bool   `json:"byHand,omitempty"`
	// Rereading is how many folders are read again since the record of the
	// groups their text rests on was lost.
	Rereading int                 `json:"rereading,omitempty"`
	Report    *posixaccess.Report `json:"report,omitempty"`
	// Closed, while it is not known, are the trees it may concern, each
	// closed to other accounts; Unread, that the choice itself cannot be
	// read, so a tree in a place it named may be left besides.
	Closed []string `json:"closed,omitempty"`
	Unread bool     `json:"unread,omitempty"`
	// Other is a choice made for another main folder: off for this one,
	// and that folder's tree kept closed until it is the main one again or
	// an administrator removes it.
	Other *otherView `json:"other,omitempty"`
	// Required: the launch asks that the library follow its folders'
	// permissions (STUDIO_FOLDER_PERMISSIONS=required), so it is off only
	// once an administrator turns it off here.
	Required bool `json:"required,omitempty"`
	// Lost: the setting was on and INDEX_BASE no longer holds it.
	Lost bool `json:"lost,omitempty"`
	// MovedFrom is the folder the setting was made for, where the library
	// looks moved; "This is the same library, moved" builds it again.
	MovedFrom string `json:"movedFrom,omitempty"`
	// PlaceMissing: the index's place is not there now, as when its disk
	// is not mounted yet; once it is, a restart uses it.
	PlaceMissing bool `json:"placeMissing,omitempty"`
	// Rebuild: all agreed but the sync state, so the index is built again
	// whole, and on from the next start.
	Rebuild bool `json:"rebuild,omitempty"`
	// Awaited is an index turned off whose place is not there now, as
	// when its disk is not mounted: closed and removed once it is.
	Awaited string `json:"awaited,omitempty"`
	// CanTurnOn: not known, and it can be turned on all the same
	// (onWhileNotKnown).
	CanTurnOn bool `json:"canTurnOn,omitempty"`
	// RecordWhy: the second record of the setting could not be read or
	// written again at start. Where there is a choice, it decides; this
	// is for the administrator to put right.
	RecordWhy string `json:"recordWhy,omitempty"`
	// Elsewhere: records of this library made for other INDEX_BASEs, a
	// line each; they decide nothing here.
	Elsewhere []string `json:"elsewhere,omitempty"`
	// Looking: a start with no note of the tree's databases is looking in
	// every one, and only administrators open the library until it is done.
	Looking string `json:"looking,omitempty"`
	// DiskGone: those of them of this INDEX_BASE's path and this main
	// folder on another disk, where there is no choice here and so it is
	// off: a warning, first on the card.
	DiskGone []string `json:"diskGone,omitempty"`
	// Gufi: while it is on, why people's own accounts have no GUFI to run
	// on the index (bringGufi). InUseCheck: what the read as the
	// administrator who turned it on said once its tree was in use, where
	// it failed (checkInUse). Lines for the administrator; neither closes
	// anything.
	Gufi       string `json:"gufi,omitempty"`
	InUseCheck string `json:"inUseCheck,omitempty"`
	// InUseWaits: that read waits for the administrator's own key, which
	// comes back with their next request after a restart (checkInUse); the
	// name of the one it waits for.
	InUseWaits string `json:"inUseWaits,omitempty"`
	// InUseWaitsYou: the one it waits for is the administrator asking,
	// whose request did not bring their key back. InUseReading: their key
	// is back and the read is running, as the one named.
	InUseWaitsYou bool   `json:"inUseWaitsYou,omitempty"`
	InUseReading  string `json:"inUseReading,omitempty"`
	// Changing is the choice a build under way is putting in place, "on" or
	// "off": saved, and in use from the next start, once it is built.
	Changing string `json:"changing,omitempty"`
	// RestartBy is how it is restarted by hand where it cannot itself
	// (app.RestartBy).
	RestartBy string `json:"restartBy,omitempty"`
}

// onWhileNotKnown: while it is not known, turning it on is allowed where
// there is no choice to go by: the launch asks for it and it was never
// chosen, or the choice was lost with INDEX_BASE. The tree a lost choice's
// record names is removed once the new one is in use.
// Never over a choice that is there: only where there is no file
// (choiceThere).
func (ix *Indexer) onWhileNotKnown() bool {
	return !ix.inUse.Chosen && (ix.inUse.Required || ix.inUse.Lost) && ix.choiceThere() == nil
}

// choiceThere is why turning it on would write over a choice that is
// there (INDEX_BASE/index-access.json): nil only where there is no file.
// One there that cannot be read, or whose presence cannot be told, is
// never taken as none.
func (ix *Indexer) choiceThere() error {
	file := filepath.Join(ix.P.IndexBase, "index-access.json")
	bare := func(err error) error {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return pe.Err
		}
		return err
	}
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("whether %s is there cannot be told (%v), so turning it on, which writes it, could write over a setting that is there. Make it readable by the Studio's account, then try again", file, bare(err))
	}
	if _, err := os.ReadFile(file); err != nil {
		return fmt.Errorf("%s cannot be read (%v), so turning it on, which writes it, would write over the setting there. Make it readable by the Studio's account, or remove it, then try again", file, bare(err))
	}
	if _, err := config.ReadIndexAccess(ix.P.IndexBase); err != nil {
		return fmt.Errorf("%v, so turning it on, which writes it, would write over the setting there. Correct or remove it, then try again", err)
	}
	return fmt.Errorf("%s is there and can be read now, so turning it on would write over it. Restart the Studio so it goes by it", file)
}

type otherView struct {
	Root string `json:"root"`
	Tree string `json:"tree,omitempty"`
}

// checkAccess is what turning it on at place would change.
func (ix *Indexer) checkAccess(ctx context.Context, raw string, moved bool) (*accessCheck, error) {
	place, tree, err := ix.placeFor(raw, moved)
	if err != nil {
		return nil, err
	}
	out := &accessCheck{Place: place, Tree: tree, Reached: reached(tree), Size: treeSize(ix.P.GufiIndex), FileSystem: posixaccess.FileSystemOf(filepath.Dir(place))}
	if m, ok := mountOf(filepath.Dir(place)); ok && posixaccess.WithContainer(m.Kind) {
		out.Goes = fmt.Sprintf("The folder is on %s, a disk that goes with the container or the machine. When it goes, the index goes with it, and only administrators can open the library until you turn it on again or off. A folder on a disk that outlives it is better.", m.Kind)
	}
	if sys := ix.P.GufiBin; sys != "" && !exists(gufiCopyAt(tree)) && posixaccess.RunnableByAll(sys) != "" {
		// The copy of GUFI every account runs, made beside the tree.
		out.GufiCopy = posixaccess.GufiCopySize(sys)
		out.Size += out.GufiCopy
	}
	if err := config.RecordsWritable(ix.records()); err != nil {
		out.RecordWhy = recordWhy(ix.records(), err)
	}
	out.GufiWhy = ix.gufiWhy()
	// The index the folders are read against: for the library moved, the
	// tree the choice names, which had its folders' permissions; the
	// default plain tree is not there.
	against := ix.P.GufiIndex
	if moved {
		against = ix.savedAccess().Tree
	}
	if against != "" && exists(filepath.Join(against, "db.db")) {
		rep, err := (&posixaccess.Mirror{Src: ix.P.KBRoot, Dry: true}).Tree(ctx, "", against, false, false)
		if err != nil {
			return nil, err
		}
		posixaccess.Named(ctx, &rep)
		out.Report = &rep
	}
	if !moved {
		out.Mount = ix.mountWhy()
	}
	if moved && against != "" {
		// Only "some before, none now" decides: each count stops past
		// narrowEnough.
		was, err := narrowInTree(ctx, against)
		if err != nil {
			return nil, err
		}
		now, err := narrowIn(ctx, ix.P.KBRoot)
		if err != nil {
			return nil, err
		}
		out.ClosedBefore, out.ClosedNow = &was.folders, &now.folders
		out.NarrowBefore, out.NarrowNow = &was.files, &now.files
		if was.unread > 0 {
			out.UnreadBefore = &was.unread
		}
		if now.folders+now.files == 0 {
			switch {
			case was.folders+was.files > 0:
				out.Opens = fmt.Sprintf("The index from before the library moved kept %s folders and %s files from some accounts, and the folder it is in now keeps none from anyone: a copy made without its folders' permissions, built again, opens all of it to everyone who signs in.", was.count(was.folders), was.count(was.files))
			case was.unread > 0:
				out.Opens = fmt.Sprintf("%d of the databases of the index from before the library moved cannot be read, so whether it kept folders or files from some accounts cannot be told, and the folder it is in now keeps none from anyone: if it did, a copy made without its folders' permissions, built again, opens all of it to everyone who signs in.", was.unread)
			}
		}
	}
	return out, nil
}

// narrowEnough is where a count of what keeps some accounts out stops:
// the decision needs only some or none.
const narrowEnough = 2000

// narrowed counts the folders that keep some account out and the files
// narrower than their folder, each up to narrowEnough (capped), with the
// databases that could not be read.
type narrowed struct {
	folders, files, unread int
	capped                 bool
}

func (n *narrowed) full() bool {
	n.capped = n.capped || n.folders+n.files >= narrowEnough
	return n.capped
}

// count is n for the words: "at least" where the count stopped.
func (n narrowed) count(c int) string {
	if n.capped {
		return fmt.Sprintf("at least %d", c)
	}
	return strconv.Itoa(c)
}

// closedMode is whether a folder's mode keeps others out: they can neither
// read nor enter it.
func closedMode(m fs.FileMode) bool { return m.Perm()&0o005 != 0o005 }

// narrowIn counts under root, root left out: the folders that keep some
// account out, and the files narrower than their folder (the folder lets
// others read and enter it, the file does not let them read it).
func narrowIn(ctx context.Context, root string) (narrowed, error) {
	var n narrowed
	// The folders from root down to the one walked, and whether each is
	// open: the walk goes depth first, so a file's folder is among them.
	type folder struct {
		path string
		open bool
	}
	var up []folder
	openAt := func(dir string) bool {
		for len(up) > 0 && up[len(up)-1].path != dir {
			up = up[:len(up)-1]
		}
		return len(up) > 0 && up[len(up)-1].open
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if n.full() {
			return filepath.SkipAll
		}
		if err != nil {
			return nil
		}
		i, err := d.Info()
		if err != nil {
			return nil
		}
		switch {
		case d.IsDir():
			if p != root {
				openAt(filepath.Dir(p))
			}
			up = append(up, folder{p, !closedMode(i.Mode())})
			if p != root && closedMode(i.Mode()) {
				n.folders++
			}
		case d.Type().IsRegular() && openAt(filepath.Dir(p)) && i.Mode().Perm()&0o004 == 0:
			n.files++
		}
		return nil
	})
	return n, err
}

// narrowInTree is narrowIn of the library as the index tree at tree
// recorded it: a folder's mode is its index folder's, and each folder's
// database holds its files' modes and its own.
func narrowInTree(ctx context.Context, tree string) (narrowed, error) {
	var n narrowed
	err := filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if n.full() {
			return filepath.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if i, err := d.Info(); err == nil && p != tree && closedMode(i.Mode()) {
				n.folders++
			}
			return nil
		}
		if d.Name() != "db.db" {
			return nil
		}
		c, err := narrowInDatabase(ctx, p)
		if err != nil {
			n.unread++
			return nil
		}
		n.files += c
		return nil
	})
	return n, err
}

func narrowInDatabase(ctx context.Context, p string) (int, error) {
	db, err := sql.Open("sqlite", sqliteuri.File(p, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var c int
	err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM entries WHERE type = 'f' AND (mode & 4) = 0 AND (SELECT mode & 5 FROM summary WHERE isroot = 1 LIMIT 1) = 5").Scan(&c)
	return c, err
}

type accessCheck struct {
	Place   string              `json:"place,omitempty"`
	Tree    string              `json:"tree"`
	Reached string              `json:"reached,omitempty"`
	Report  *posixaccess.Report `json:"report,omitempty"`
	// Size is the bytes of the index in use: the new one, built beside it,
	// takes about as much until the next start removes one. GufiCopy, in
	// it, is the bytes of the copy of GUFI every account runs, where the
	// Studio's own cannot be and there is no copy at the place yet.
	Size     int64 `json:"size"`
	GufiCopy int64 `json:"gufiCopy,omitempty"`
	// FileSystem is the kind of file system the place is on, and where
	// it is mounted.
	FileSystem string `json:"fileSystem,omitempty"`
	// Goes: the place is on a disk that goes with the container or the
	// machine (posixaccess.WithContainer), and what that means. A warning;
	// it is not refused.
	Goes string `json:"goes,omitempty"`
	// RecordWhy is why the record of the setting cannot be kept outside
	// INDEX_BASE, which turning it on needs.
	RecordWhy string `json:"recordWhy,omitempty"`
	// For the library moved: the folders the index from before kept from
	// some accounts, and those the folder now keeps; Opens says so where
	// the first had some and the second none, and building it again then
	// needs a second yes (confirmOpens).
	// Mount: INDEX_BASE is on a disk of its own (mountWhy); turning it
	// on then needs a second yes (confirmMount).
	Mount string `json:"mount,omitempty"`
	// NarrowBefore and NarrowNow: the files narrower than their folder,
	// in that index and in the library now (narrowFiles); both counts go
	// into Opens.
	NarrowBefore *int `json:"narrowBefore,omitempty"`
	// UnreadBefore: databases of that index that could not be read, so
	// not counted.
	UnreadBefore *int   `json:"unreadBefore,omitempty"`
	NarrowNow    *int   `json:"narrowNow,omitempty"`
	ClosedBefore *int   `json:"closedBefore,omitempty"`
	ClosedNow    *int   `json:"closedNow,omitempty"`
	Opens        string `json:"opens,omitempty"`
	// ReadCheck is why the administrator asking cannot read the library
	// as themselves, which turning it on would close to them: "" where
	// they can, or where there is no such check.
	ReadCheck string `json:"readCheck,omitempty"`
	// GufiWhy is why the Studio's GUFI programs, the folders on the way to
	// them or the loader they name could be changed by another account
	// than the Studio's and root (gufiWhy), which refuses turning it on.
	GufiWhy string `json:"gufiWhy,omitempty"`
}

// gufiWhy is why the setting is not turned on with the Studio's GUFI: the
// Studio runs the loader its programs name to list what they load, so the
// programs, the folders on the way to them and the loader must be ones
// only the Studio's account or root can change. "" where they are, or
// where there is no GUFI.
func (ix *Indexer) gufiWhy() string {
	if ix.P.GufiBin == "" {
		return ""
	}
	why := posixaccess.GufiChangeable(ix.P.GufiBin)
	if why == "" {
		return ""
	}
	return fmt.Sprintf("%s%s. The setting needs GUFI programs, folders on the way to them and a loader they name that only the Studio's account or root can change, since the Studio runs that loader.", strings.ToUpper(why[:1]), why[1:])
}

// recordWhy says why the record cannot be kept in records.
func recordWhy(records string, err error) string {
	return fmt.Sprintf("The record of the setting cannot be kept outside INDEX_BASE, in %s: %v. Turning it on needs it, so that the setting lost with INDEX_BASE is not taken as off.", records, err)
}

// readCheck is App.Providers.SharedReadCheck for the administrator asking,
// before the setting is turned on, so that it closes no one out who turns
// it on: "" where they can read the library's top as themselves, or where
// there is no check; else what failed. The index is not built yet, so it
// is not read; nor is GUFI where every account cannot run the Studio's,
// since the copy for everyone is made with the index ("" and "").
func (ix *Indexer) readCheck(ctx context.Context, r *http.Request) string {
	check := ix.App.Providers.SharedReadCheck
	if check == nil {
		return ""
	}
	owner := ""
	if u := auth.UserOf(r); u != nil {
		owner = u.ID
	}
	gufiDir, _ := ix.PeopleGufi()
	err := check(ctx, owner, gufiDir, "", "")
	if err == nil {
		return ""
	}
	var ae *apierr.Error
	if errors.As(err, &ae) {
		return ae.Message
	}
	return err.Error()
}

// treeSize is the bytes of the files in the tree at p.
func treeSize(p string) int64 {
	var n int64
	filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if i, err := d.Info(); err == nil {
				n += i.Size()
			}
		}
		return nil
	})
	return n
}

// startAccess builds the main library's index anew, with its source's
// permissions or without them, in another place than the one in use: with
// them, at the place an administrator names; without, at the default one.
// It is in use from the next start (config.Load), which removes the one it
// replaces (removeLeftover, openAtStart); until then the one in use is
// closed to other accounts, and no sync runs. It is built, not changed in
// place: the text of a file narrower than its folder is in the index there
// is.
func (ix *Indexer) startAccess(on bool, raw, by, byID string) (IndexJob, error) {
	return ix.startAccessAs(on, raw, by, byID, false)
}

// startAccessAs is startAccess; moved, for the same library moved to where
// the main folder is now: built again with the permissions in the place it
// had, beside its tree there, which is removed once the new one is in use.
func (ix *Indexer) startAccessAs(on bool, raw, by, byID string, moved bool) (job IndexJob, err error) {
	if err := ix.requireIndexWork(); err != nil {
		return IndexJob{}, err
	}
	// One change at a time, from before its record is written to its
	// job's end: a second, sent with the first, would write the record
	// over the first's and, failing, remove the tree the first saved.
	release, releaseLocked, err := ix.claimAccessChangeHeld()
	if err != nil {
		return IndexJob{}, err
	}
	queued := false
	defer func() {
		if !queued {
			release()
		}
	}()
	place, tree, err := ix.placeFor(raw, moved)
	if err != nil {
		return IndexJob{}, err
	}
	if on && place == "" {
		return IndexJob{}, apierr.New(400, "%s", needsPlace)
	}
	// Not known, the tree in use is not trusted: the plain one is built
	// at the default place over what is there, closed, and one the choice
	// or its record named is removed at the next start. Turned on where
	// the launch asks for it and it was never chosen, the plain tree is
	// the one it replaces.
	leftover := ix.P.GufiIndex
	if ix.unknown != "" {
		leftover = ix.savedAccess().Tree
		if leftover == "" {
			leftover = ix.inUse.Record.Tree
		}
		if on && leftover == "" {
			leftover = ix.P.GufiIndex
		}
		if leftover == tree {
			leftover = ""
		}
	} else if tree == ix.P.GufiIndex {
		return IndexJob{}, apierr.New(409, "The index cannot be built where the one in use is.")
	}
	root := config.RootOf(ix.P.KBRoot)
	next := config.IndexAccess{On: on, Root: root, KBRoot: ix.P.KBRoot, At: isoNow(), By: by, Leftover: leftover}
	if prev := ix.savedAccess(); on && prev.On && (moved || ix.unknown == "" && ix.forHere(prev)) {
		// Still on, built again for the library moved: in use since as
		// before, and closed to all but administrators meanwhile.
		next.InUse = prev.InUse
	}
	label := "Building the index without the folders' permissions"
	if on {
		label = "Building the index with the library's permissions"
		next.Place, next.Tree, next.ByID = place, tree, byID
	}
	step := func(s string) error {
		if ix.accessStep != nil {
			return ix.accessStep(s)
		}
		return nil
	}
	// The record outside INDEX_BASE first, then the choice: a choice that
	// says on never stands without it. One that cannot be written refuses
	// turning it on.
	had, hadRecord, _ := config.ReadIndexRecord(ix.records(), ix.P.KBRoot, ix.P.IndexBase)
	unrecord := func() {
		if !on {
			return
		}
		if hadRecord {
			config.Bounded(func() error { return config.WriteIndexRecord(ix.records(), had) }, nil)
		} else {
			ix.removeRecord(ix.P.KBRoot)
		}
	}
	if on {
		// A write that ends after it was given up on is taken back: a
		// record without its choice would make the setting look lost.
		err := config.Bounded(func() error { return config.WriteIndexRecord(ix.records(), ix.recordOf(next)) }, func(err error) {
			if err == nil {
				unrecord()
			}
		})
		if err != nil {
			return IndexJob{}, apierr.New(409, "%s", recordWhy(ix.records(), err))
		}
	}
	movedFrom := ix.inUse.MovedFrom
	wasOff := ix.inUse.State == config.IndexOff
	// Before the job is queued, as its end clears it (releaseLocked); a
	// refusal clears it too.
	ix.mu.Lock()
	ix.changingTo = map[bool]string{true: "on", false: "off"}[on]
	ix.mu.Unlock()
	rec, err := ix.enqueue("build", "", label, func(c *jobCtx) (err error) {
		// Let go as the job is marked ended, once its writes are done: a
		// change sent as soon as it reads done is not refused.
		c.rec.endLocked = releaseLocked
		c.mirror, c.apart = nil, true
		saved, madeCopy := false, false
		if on {
			// The Studio's own files that name the library's files are its
			// account's alone from now: those there closed, new ones made so.
			reopen := ix.closeOwn(true)
			if wasOff {
				defer func() {
					if err != nil && !saved {
						// Off, as before: made as main makes them again.
						posixaccess.SetOwnClosed(false)
						if rerr := posixaccess.ReopenOwn(reopen); rerr != nil {
							c.log("the Studio's own files are left closed to other accounts: " + rerr.Error())
						}
					}
				}()
			}
			c.mirror = ix.newMirror()
			c.mirror.Ctx = c.ctx
			// Passed by everyone, and written in by the Studio alone; what
			// is in the tree is each folder's own to say.
			if err := os.MkdirAll(place, 0o755); err != nil {
				return err
			}
			if at, why := posixaccess.Loose(place); at != "" {
				return fmt.Errorf("the index cannot be kept at %s: %s, %s", place, at, why)
			}
		}
		// A choice not for this folder, or none, is left as it was where
		// this fails; meanwhile the file names the tree being built.
		was := ix.savedAccess()
		kept := was
		switch {
		case moved:
			// Still on, for where it is now: a stop before the new tree is
			// saved leaves it not known, not off.
			was.Root, was.KBRoot = root, ix.P.KBRoot
		case !ix.forHere(was):
			was = config.IndexAccess{Root: root, KBRoot: ix.P.KBRoot, At: isoNow(), By: by}
		}
		was.Pending = tree
		if err := ix.saveAccess(was); err != nil {
			return err
		}
		if err := step("pending"); err != nil {
			return err
		}
		err = c.buildAt(tree, func() error {
			if err := step("built"); err != nil {
				return err
			}
			if on {
				// The GUFI people's own accounts run on it, before the
				// choice is saved: where the Studio's cannot be run by every
				// account, a copy beside the tree that can.
				had := exists(gufiCopyAt(tree))
				st := ix.gufiFor(c.ctx, tree)
				madeCopy = !had && exists(gufiCopyAt(tree))
				if st.why != "" {
					return fmt.Errorf("people's own accounts would have no GUFI to read the index with: %s. Make the Studio's GUFI one every account may run, or keep the index where every account may pass to it, then turn it on again", st.why)
				}
				c.log("people's own accounts run GUFI from " + st.dir)
			}
			if err := ix.saveAccess(next); err != nil {
				return err
			}
			saved = true
			if moved && movedFrom != "" {
				if err := ix.removeRecord(movedFrom); err != nil {
					c.log("the record of the setting for " + movedFrom + " is left: " + err.Error())
				}
			}
			if err := step("saved"); err != nil {
				return err
			}
			// The one in use answers the Studio until the next start, and
			// nobody else.
			ix.closeTree(ix.P.GufiIndex)
			ix.mu.Lock()
			ix.access.moved = true
			ix.mu.Unlock()
			c.log("the index is at " + tree + " from the next start")
			return step("closed")
		})
		if err != nil && !saved {
			// The index in use is as it was; nothing of this one stays.
			// Built where the one in use is (turned off from not known,
			// with no choice saved), it is that tree: closed, never
			// removed.
			ix.closeTree(tree)
			if madeCopy {
				ix.removeGufiCopy(tree)
			}
			var rerr error
			if tree == ix.P.GufiIndex {
				c.log("the index in use at " + tree + " is kept, closed to other accounts")
			} else {
				rerr = rmTree(tree)
			}
			if rerr != nil {
				c.log("an index not in use is left at " + tree + ", closed to other accounts: " + rerr.Error())
			} else if kept.Root == "" {
				config.RemoveIndexAccess(ix.P.IndexBase)
				ix.choice.Store(&kept)
			} else {
				ix.saveAccess(kept)
			}
			// After the choice, as it was.
			unrecord()
		}
		return err
	}, "access")
	if err != nil {
		unrecord()
		return IndexJob{}, err
	}
	queued = true
	go func() {
		<-rec.done
		release()
		if ix.movedAway() && ix.App != nil {
			ix.App.RequestRestart(0)
		}
	}()
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return rec.pub.clone(), nil
}

// claimAccessChange claims the one change of the setting that may be under
// way, checked and claimed in one step, and returns its release. A change
// under way, or a job of the setting's queued or running (the rebuild a
// start began), refuses it.
func (ix *Indexer) claimAccessChange() (func(), error) {
	release, _, err := ix.claimAccessChangeHeld()
	return release, err
}

// claimAccessChangeHeld is claimAccessChange, with also the release to call
// where ix.mu is held. Either lets the claim go once: one called after the
// other does nothing, so it never lets go a later change's claim.
func (ix *Indexer) claimAccessChangeHeld() (release, releaseLocked func(), err error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	busy := ix.changingAccess
	for _, r := range append([]*jobRec{ix.current}, ix.queue...) {
		if r != nil && (r.key == "access" || r.key == "rebuild") {
			busy = true
		}
	}
	if busy {
		return nil, nil, apierr.New(409, "%s", changingNow)
	}
	ix.changingAccess = true
	var once sync.Once
	releaseLocked = func() {
		once.Do(func() { ix.changingAccess, ix.changingTo = false, "" })
	}
	release = func() {
		ix.mu.Lock()
		defer ix.mu.Unlock()
		releaseLocked()
	}
	return release, releaseLocked, nil
}

// changingNow is why a change of the setting waits for the one under way.
const changingNow = "The setting is being changed already. Wait for that to end, then look again."

// needsPlace is why turning it on asks for a folder.
const needsPlace = "Give a folder to keep the index in. With the folders' permissions the index has a place of its own, apart from the Studio's other data, so that the plain index stays where it is until the new one is in use."

// removeOther removes what a choice made for another main folder left: its
// trees, each closed first, and the choice, so that this folder is as one
// where it was never chosen. That folder, made the main one again, starts
// with it off.
func (ix *Indexer) removeOther() error {
	release, err := ix.claimAccessChange()
	if err != nil {
		return err
	}
	defer release()
	a, ok := ix.otherFolder()
	if !ok {
		return apierr.New(409, "There is no setting for another folder.")
	}
	for _, p := range []string{a.Tree, a.Pending, a.Leftover, ix.stashDir(a.Root)} {
		if p != "" && p != ix.P.GufiIndex && !ix.removeTree(p, "the index of "+a.Root) {
			return apierr.New(500, "The index at %s could not be removed; it is closed to other accounts. See the indexing log.", p)
		}
	}
	ix.removeGufiCopy(a.Tree)
	if err := config.RemoveIndexGroups(ix.P.IndexBase); err != nil {
		return err
	}
	if err := config.RemoveIndexAccess(ix.P.IndexBase); err != nil {
		return err
	}
	ix.choice.Store(&config.IndexAccess{})
	// After the choice, as when it is turned off.
	if err := ix.removeRecord(a.Root); err != nil {
		ix.Log.Write("index: the record of the setting for " + a.Root + " is left: " + err.Error())
	}
	return nil
}

// offNow turns the choice off where the index in use is not the protected
// one and is known (on from the next start): nothing needs building, the
// plain index is used at the next start. A tree it names is removed then.
func (ix *Indexer) offNow(by string) error {
	release, err := ix.claimAccessChange()
	if err != nil {
		return err
	}
	defer release()
	a := ix.savedAccess()
	next := config.IndexAccess{Root: config.RootOf(ix.P.KBRoot), At: isoNow(), By: by, Pending: a.Pending}
	if a.Tree != "" && a.Tree != ix.defaultTree() {
		next.Leftover = a.Tree
	}
	if err := ix.saveAccess(next); err != nil {
		return err
	}
	ix.mu.Lock()
	ix.access.moved = true
	ix.mu.Unlock()
	if ix.App != nil {
		ix.App.RequestRestart(0)
	}
	return nil
}

func (ix *Indexer) registerAccess(mux *http.ServeMux, wrap func(func(http.ResponseWriter, *http.Request) error) http.HandlerFunc) {
	mux.HandleFunc("GET /api/index/access", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireAdmin(r); err != nil {
			return err
		}
		ix.keyBackFor(r)
		v := ix.accessAnswer()
		if u := auth.UserOf(r); u != nil && v.InUseWaits != "" {
			ix.mu.Lock()
			v.InUseWaitsYou = ix.inUseDue != nil && ix.inUseDue.owner == u.ID
			ix.mu.Unlock()
		}
		return writeOK(w, v)
	}))
	// Without confirm it answers what would change, and changes nothing.
	mux.HandleFunc("POST /api/index/access", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if sessions.OtherSite(r, os.Getenv("STUDIO_SELF_URL"), ix.App.Cfg.OIDC.RedirectURI) {
			return apierr.New(403, "A page of another site cannot change who can open the index."+sessions.OtherSiteRemedy)
		}
		if err := ix.requireAdmin(r); err != nil {
			return err
		}
		body := readBody(r)
		if body["readAgain"] == true {
			// The read once the tree is in use, again, as the administrator
			// asking, with the key their request brings.
			if !ix.protected || ix.App.Providers.SharedReadCheck == nil {
				return apierr.New(409, "The library does not follow its folders' permissions now, so there is nothing to read again.")
			}
			u := auth.UserOf(r)
			if u == nil {
				return apierr.New(401, "Sign in first.")
			}
			ix.keyBackFor(r)
			name := u.Username
			if name == "" {
				name = u.ID
			}
			ctx, cancel := context.WithTimeout(r.Context(), inUseReadTime)
			defer cancel()
			ix.readInUse(ctx, u.ID, name, false)
			return writeOK(w, ix.accessAnswer())
		}
		if body["recheck"] == true {
			// What a start would find now, as when the place's disk came
			// after the Studio started: a restart uses it.
			in := config.ResolveIndex(ix.places())
			state := map[config.IndexState]string{config.IndexOff: "off", config.IndexOn: "on", config.IndexNotKnown: "notKnown"}[in.State]
			restarts := false
			if in.State != config.IndexNotKnown && app.CanRestart() && ix.App != nil {
				switch {
				case ix.movedAway():
					// A change made meanwhile asked for the restart
					// already (startAccessAs, offNow).
					restarts = true
				case ix.unknown != "":
					restarts = true
					ix.App.RequestRestart(0)
				}
			}
			return writeOK(w, map[string]any{"recheck": map[string]any{"state": state, "why": in.Why, "restarts": restarts, "restartBy": app.RestartBy()}})
		}
		if body["moved"] == true {
			switch {
			case ix.inUse.MovedFrom == "":
				return apierr.New(409, "The library does not look moved.")
			case ix.Running():
				return apierr.New(409, "Indexing is running; stop it or wait for it to finish.")
			case body["confirm"] != true:
				// The check turning it on shows: a copy made without its
				// folders' permissions is opened as it is now.
				ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
				defer cancel()
				c, err := ix.checkAccess(ctx, "", true)
				if err != nil {
					return err
				}
				c.ReadCheck = ix.readCheck(ctx, r)
				return writeOK(w, map[string]any{"from": ix.inUse.MovedFrom, "check": c})
			case body["confirmOpens"] != true:
				// A copy that keeps no folder from anyone, where the index
				// from before kept some: a second yes.
				ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
				defer cancel()
				c, err := ix.checkAccess(ctx, "", true)
				if err != nil {
					return err
				}
				if c.Opens != "" {
					return apierr.New(409, "%s Confirm again to build it all the same.", c.Opens)
				}
			}
			if why := ix.gufiWhy(); why != "" {
				return apierr.New(409, "%s", why)
			}
			if why := ix.readCheck(r.Context(), r); why != "" {
				return apierr.New(409, "%s", why)
			}
			by, byID := "", ""
			if u := auth.UserOf(r); u != nil {
				by, byID = u.Username, u.ID
			}
			job, err := ix.startAccessAs(true, "", by, byID, true)
			if err != nil {
				return err
			}
			return writeOK(w, map[string]any{"job": job, "moves": true, "restarts": app.CanRestart()})
		}
		if body["keepOff"] == true {
			// Off, as a choice of this Studio's own, where the card warns of
			// a record of this path on another disk: it ends the warning, and
			// touches nothing the record names, neither it nor its tree.
			if ix.chosenNow() || ix.inUse.State != config.IndexOff || len(ix.inUse.OnlyItsDisk) == 0 {
				return apierr.New(409, "There is no warning of another disk to end here.")
			}
			if err := ix.requireIndexWork(); err != nil {
				return err
			}
			release, err := ix.claimAccessChange()
			if err != nil {
				return err
			}
			defer release()
			if err := ix.saveAccess(config.IndexAccess{Root: config.RootOf(ix.P.KBRoot), KBRoot: ix.P.KBRoot}); err != nil {
				return err
			}
			return writeOK(w, ix.accessAnswer())
		}
		if body["removeOther"] == true {
			if err := ix.requireIndexWork(); err != nil {
				return err
			}
			if ix.Running() {
				return apierr.New(409, "Indexing is running; stop it or wait for it to finish.")
			}
			if err := ix.removeOther(); err != nil {
				return err
			}
			return writeOK(w, ix.accessAnswer())
		}
		on, isBool := body["on"].(bool)
		if !isBool {
			return apierr.New(400, "on: true or false")
		}
		place, _ := body["place"].(string)
		place = strings.TrimSpace(place)
		a := ix.savedAccess()
		saved := a.On && ix.forHere(a)
		other, isOther := ix.otherFolder()
		if on {
			switch why := ix.accessOffered(); {
			case why != "":
				return apierr.New(409, "%s", why)
			case ix.unknown != "" && !ix.inUse.Chosen && (ix.inUse.Required || ix.inUse.Lost) && ix.choiceThere() != nil:
				return apierr.New(409, "%s.", ix.choiceThere().Error())
			case ix.unknown != "" && !ix.onWhileNotKnown():
				return apierr.New(409, "Whether it is on cannot be read. Turn it off first.")
			case isOther:
				return apierr.New(409, "The setting was made for %s, the main folder before. Remove what it left first, or make that folder the main one again.", other.Root)
			case saved && !ix.protected:
				return apierr.New(409, "It is on from the next start. Restart the Studio.")
			case saved:
				return apierr.New(409, "It is on. Turn it off first to keep the index elsewhere.")
			case place == "":
				return apierr.New(400, "%s", needsPlace)
			}
		} else if place = ""; !ix.protected && ix.unknown == "" && !saved {
			return apierr.New(409, "The index does not take the library's permissions now.")
		}
		if ix.Running() {
			return apierr.New(409, "Indexing is running; stop it or wait for it to finish.")
		}
		if body["confirm"] != true {
			if !on {
				return writeOK(w, map[string]any{"check": &accessCheck{Tree: ix.defaultTree(), Size: treeSize(ix.P.GufiIndex)}})
			}
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
			defer cancel()
			c, err := ix.checkAccess(ctx, place, false)
			if err != nil {
				return err
			}
			c.ReadCheck = ix.readCheck(ctx, r)
			return writeOK(w, map[string]any{"check": c})
		}
		if on {
			if why := ix.gufiWhy(); why != "" {
				return apierr.New(409, "%s", why)
			}
			if why := ix.readCheck(r.Context(), r); why != "" {
				return apierr.New(409, "%s", why)
			}
		}
		if why := ix.mountWhy(); on && why != "" && body["confirmMount"] != true {
			return apierr.New(409, "%s Confirm again to turn it on all the same.", why)
		}
		by := ""
		if u := auth.UserOf(r); u != nil {
			by = u.Username
		}
		restarts := app.CanRestart()
		if !on && !ix.protected && ix.unknown == "" {
			// Nothing to build: the plain index is the one in use.
			if err := ix.requireIndexWork(); err != nil {
				return err
			}
			if err := ix.offNow(by); err != nil {
				return err
			}
			return writeOK(w, map[string]any{"job": nil, "moves": true, "restarts": restarts})
		}
		byID := ""
		if u := auth.UserOf(r); u != nil {
			byID = u.ID
		}
		job, err := ix.startAccess(on, place, by, byID)
		if err != nil {
			return err
		}
		return writeOK(w, map[string]any{"job": job, "moves": true, "restarts": restarts})
	}))
}
