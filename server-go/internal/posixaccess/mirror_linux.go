package posixaccess

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// CanMirror reports whether an index here can take its source's permissions.
const CanMirror = true

// Mirror gives an index tree the permissions of the folders it is of: each
// index folder is opened by those who may list and enter its source folder,
// and its db.db read by them alone.
type Mirror struct {
	// Foreign, where set, says whether the database at p, as st finds it,
	// holds what the Studio never writes in one, as GUFI's rollup does:
	// a pass closes it and its folder is read again (Report.Stale).
	Foreign func(p string, st os.FileInfo) bool
	// Src is the folder indexed, the top of it.
	Src string
	// Dry changes nothing, and only counts.
	Dry bool
	// Made, where set, is the folder an index folder was made from, as its
	// database has it. One whose source is another folder by now holds the
	// names of the first, and is kept to the Studio's account.
	Made func(index string) (Folder, bool)
	// Left are accounts no longer in a group by which they could read text in
	// the index (Relied). A database in use that one of them opens by name is
	// kept to the Studio's account, to be read again.
	Left map[uint32]bool
	// AllLeft is Left for every account but root: whose groups the text rests
	// on is not known.
	AllLeft bool
	// Ctx ends the questions about who is in which group; nil never does.
	Ctx context.Context

	noLists bool // for tests: a file system without access lists
	// between, for tests, is called between an index folder and those in it.
	between func(rel string)
	groups  groupCache

	mu     sync.Mutex
	judged map[string]Access
	relied map[uint32][]uint32
	missed map[uint32][]uint32
}

// Judged records that what is in the database of the source folder at abs
// was chosen for those dir lets in (CoversFile), so that its new database
// opens to nobody else, whatever has become of the folder since. Chosen
// twice, it is for those both let in.
func (m *Mirror) Judged(abs string, dir Access) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.judged == nil {
		m.judged = map[string]Access{}
	}
	abs = filepath.Clean(abs)
	if was, ok := m.judged[abs]; ok && !was.same(dir) {
		dir = was.both(dir, nil)
	}
	m.judged[abs] = dir
}

func (m *Mirror) judgedFor(abs string) (Access, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.judged[filepath.Clean(abs)]
	return a, ok
}

// Report is what a pass over an index found.
type Report struct {
	// Folders is how many index folders there are.
	Folders int `json:"folders"`
	// Open is how many let in someone their source folder does not, before
	// the pass.
	Open int `json:"open"`
	// Closed is how many are kept to the Studio's account, since who may
	// open their source folder cannot be read, or has a longer access list
	// than the index's file system takes; Narrowed, how many let in fewer
	// than their source, on a file system without access lists.
	// Examples names the first few of both, by their paths in the library.
	Closed   int `json:"closed"`
	Narrowed int `json:"narrowed"`
	// Unlisted is how many of Closed are of a folder the Studio's own
	// account cannot list and enter, so that it cannot read it again.
	Unlisted int      `json:"unlisted,omitempty"`
	Examples []string `json:"examples,omitempty"`
	// Restricted is how many folders of the library not everyone may list
	// and enter, by their own access (what is in them is closed with them);
	// Shut names the first few, with who may.
	Restricted int    `json:"restricted"`
	Shut       []Shut `json:"shut,omitempty"`
	// ModesOnly: the library's file system does not say whether its
	// folders have access lists, so their modes were taken as they are.
	ModesOnly bool `json:"modesOnly,omitempty"`
	// Stale are the folders whose database in use could open to more than
	// it does, once it is read again: it may hold the text of files they
	// may not read. By their paths in the library.
	Stale []string `json:"-"`
	// Held: a pass over a folder alone left it as closed as it was, where
	// its source lets in more, since the folders in it were not gone over.
	Held bool `json:"-"`
}

const reportExamples = 5

// groupsWithin is how long the system has to say who is in which groups, for
// all the accounts asked about together; groupsAgain, how long it is not asked
// after it did not.
const (
	groupsWithin = 5 * time.Second
	groupsAgain  = 30 * time.Second
)

// groupCache is each account's groups, asked of the system once.
type groupCache struct {
	mu    sync.Mutex
	m     map[uint32][]uint32
	until time.Time
}

// of are an account's groups, none where the system does not say. Root and
// this account are not asked about: what they may do does not rest on it.
func (c *groupCache) of(ctx context.Context, uid uint32) []uint32 {
	c.ask(ctx, []uint32{uid})
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[uid]
}

// ask has the cache know the groups of ids.
func (c *groupCache) ask(ctx context.Context, ids []uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[uint32][]uint32{0: nil, uint32(os.Geteuid()): nil}
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id uint32) bool { _, ok := c.m[id]; return ok })
	if len(ids) == 0 {
		return
	}
	if time.Now().After(c.until) {
		said, late := GroupsOf(ctx, ids)
		maps.Copy(c.m, said)
		if late {
			c.until = time.Now().Add(groupsAgain)
		}
	}
	for _, id := range ids {
		if _, ok := c.m[id]; !ok {
			c.m[id] = nil
		}
	}
}

// GroupsOf are the groups of the accounts ids, side by side: none for one
// there is not, and nothing of one the system does not say it of. late is
// that it did not answer in time.
func GroupsOf(ctx context.Context, ids []uint32) (said map[uint32][]uint32, late bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	within, cancel := context.WithTimeout(ctx, groupsWithin)
	defer cancel()
	said = map[uint32][]uint32{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if gs, ok := groupsOf(within, id); ok {
				mu.Lock()
				defer mu.Unlock()
				said[id] = gs
			}
		}()
	}
	wg.Wait()
	return said, within.Err() != nil && ctx.Err() == nil
}

// groupsOf asks the system, as its name service knows more than /etc/group.
func groupsOf(ctx context.Context, uid uint32) ([]uint32, bool) {
	ask := func(name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		// Not for one it started, either.
		cmd.WaitDelay = 100 * time.Millisecond
		b, err := cmd.Output()
		return string(b), err
	}
	entry, err := ask("getent", "passwd", strconv.FormatUint(uint64(uid), 10))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return nil, true // getent's answer for no such entry
	}
	name, _, _ := strings.Cut(entry, ":")
	if err != nil || name == "" {
		return nil, false
	}
	in, err := ask("id", "-G", "--", name)
	if err != nil {
		return nil, false
	}
	var out []uint32
	for _, f := range strings.Fields(in) {
		if n, err := strconv.ParseUint(f, 10, 32); err == nil {
			out = append(out, uint32(n))
		}
	}
	return out, true
}

// CoversFile is Access.Covers with this process as the Studio's account. An
// account that can read the file only by a group it is in now is kept, with
// that group, in Relied; one that might, whose groups the system does not say
// or that it does not know, in Missed.
func (m *Mirror) CoversFile(dir, file Access) bool {
	asked := map[uint32][]uint32{}
	covers := dir.Covers(file, uint32(os.Geteuid()), func(id uint32) []uint32 {
		asked[id] = m.groups.of(m.Ctx, id)
		return asked[id]
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := func(in *map[uint32][]uint32, id, g uint32) {
		if file.Groups[g]&permR == 0 || slices.Contains((*in)[id], g) {
			return
		}
		if *in == nil {
			*in = map[uint32][]uint32{}
		}
		(*in)[id] = append((*in)[id], g)
	}
	for id, in := range asked {
		for _, g := range in {
			if covers {
				keep(&m.relied, id, g)
			}
		}
		if !covers && len(in) == 0 {
			for g := range file.Groups {
				keep(&m.missed, id, g)
			}
		}
	}
	return covers
}

// Missed are the accounts CoversFile knew no groups of as it said no, with
// the groups by which it would have said yes.
func (m *Mirror) Missed() map[uint32][]uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.missed)
}

// Relied are the accounts by whose groups CoversFile said yes, with those
// groups. No file changes when one of them leaves.
func (m *Mirror) Relied() map[uint32][]uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.relied)
}

// CoversDatabase reports whether everyone who can read the database at db
// can read the file: what is of the file may be written there then.
func (m *Mirror) CoversDatabase(db string, file *os.File) bool {
	d, _, dm, derr := OfOpened(db)
	f, ferr := OfFile(file)
	st, serr := file.Stat()
	if derr != nil || ferr != nil || serr != nil || !dm.IsRegular() || !st.Mode().IsRegular() {
		return false
	}
	// Covers asks who can list and enter a folder.
	return m.CoversFile(d.each(func(p uint16) uint16 {
		if p&permR != 0 {
			return permRX
		}
		return 0
	}), f)
}

// source is who may open the index folder of rel ("" for the top), and its
// source folder: nobody, with why, where that cannot be read, there is no
// such folder, or this account cannot list and enter it. What is in the index
// of one like that cannot be read again as its files change.
func (m *Mirror) source(ctx context.Context, root, rel string) (Access, Folder, error) {
	p := filepath.Join(root, rel)
	a, f, err := ofFolder(p)
	if err == nil && rel == "" {
		a, err = m.reached(ctx, p, a)
	}
	if err != nil {
		return nobody(), f, err
	}
	return a, f, nil
}

// reached is a, of the top folder at p, narrowed to those who can pass the
// folders above it, which the index does not hold.
func (m *Mirror) reached(ctx context.Context, p string, a Access) (Access, error) {
	ups, err := above(p)
	if err != nil {
		return nobody(), err
	}
	all := append(slices.Clone(ups), a)
	if slices.ContainsFunc(all, Access.grouped) {
		// Together, so that they wait once.
		var ids []uint32
		for _, x := range all {
			ids = slices.AppendSeq(ids, maps.Keys(x.Users))
		}
		slices.Sort(ids)
		m.groups.ask(ctx, slices.Compact(ids))
	}
	in := func(id uint32) []uint32 { return m.groups.of(ctx, id) }
	up := Access{Other: permRX}
	for _, x := range ups {
		up = up.through(x, in)
	}
	return a.through(up, in), nil
}

// madeFrom reports whether the index folder at index was made from f.
func (m *Mirror) madeFrom(index string, f Folder, fresh bool) bool {
	if m.Made == nil {
		return true
	}
	was, ok := m.Made(index)
	return ok && was.is(f, fresh)
}

// Tree gives the index folder at index, which is of the folder rel of Src,
// its permissions, and with it every folder in it, or it alone, which is
// then only ever closed further (Report.Held). fresh is a tree just built
// and not in use. The database of any other is only ever
// closed further here, never opened (Report.Stale). A folder gone while
// this runs is passed over: a sync replaces them.
func (m *Mirror) Tree(ctx context.Context, rel, index string, alone, fresh bool) (Report, error) {
	root, err := filepath.EvalSymlinks(m.Src)
	if err != nil {
		return Report{}, err
	}
	// A folder inside one that is closed or gone is closed too, reached
	// through a link put in its place or not.
	known := true
	for d := filepath.Dir(rel); rel != "" && d != "."; d = filepath.Dir(d) {
		if st, err := os.Lstat(filepath.Join(root, d)); err != nil || !st.IsDir() {
			known = false
		}
	}
	w := &mirrorWalk{m: m, ctx: ctx, root: root, fresh: fresh, put: putter{noLists: m.noLists}, slots: make(chan struct{}, 15)}
	w.rep.ModesOnly = modesOnly(root)
	w.dir(rel, index, known, alone)
	if w.err == nil {
		w.err = ctx.Err()
	}
	return w.rep, w.err
}

// modesOnly reports whether p's file system says nothing of access lists,
// of either kind.
func modesOnly(p string) bool {
	for _, name := range []string{aclAccess, aclNFS4} {
		if _, err := getxattr(p, name); err == nil || errors.Is(err, syscall.ENODATA) {
			return false
		}
	}
	return true
}

type mirrorWalk struct {
	m     *Mirror
	ctx   context.Context
	root  string
	fresh bool
	put   putter
	slots chan struct{}
	mu    sync.Mutex
	rep   Report
	err   error
}

func (w *mirrorWalk) fail(err error) {
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err == nil {
		w.err = err
	}
}

func (w *mirrorWalk) stopped() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err != nil || w.ctx.Err() != nil
}

// database is the access to give the db.db at p, of the folder rel whose
// access is a, and whether it has to be read again to have all of it. The
// text in it was chosen for those who could open the folder then.
func (w *mirrorWalk) database(rel, p string, st os.FileInfo, a Access) (Access, bool, error) {
	want := a.database()
	me := uint32(os.Geteuid())
	if w.fresh {
		was, ok := w.m.judgedFor(filepath.Join(w.m.Src, rel))
		if ok && rel == "" {
			// As what is wanted is, so that the two say the same of each
			// account.
			var err error
			if was, err = w.m.reached(w.ctx, w.root, was); err != nil {
				return nobody(), true, nil
			}
		}
		if !ok || !want.wider(was.database(), me) {
			return want, false, nil
		}
		if was = was.database(); !was.wider(want, me) {
			return was, true, nil
		}
		return nobody(), true, nil
	}
	if w.m.Foreign != nil && w.m.Foreign(p, st) {
		return nobody(), true, nil
	}
	for id, p := range a.Users {
		if p&permRX == permRX && (w.m.Left[id] || w.m.AllLeft && id != 0 && id != me) {
			return nobody(), true, nil
		}
	}
	dry := w.put
	dry.dry = true
	changes, _, err := dry.put(p, st, want, 6)
	if err != nil || !changes {
		return want, false, err
	}
	now, err := OfStat(p, st)
	if err != nil {
		return Access{}, false, err
	}
	now = now.each(func(p uint16) uint16 { return p & permR })
	if rel == "" {
		if now, err = w.m.reached(w.ctx, w.root, now); err != nil {
			return nobody(), true, nil
		}
	}
	switch {
	case !want.wider(now, me):
		return want, false, nil
	case !now.wider(want, me):
		// As it is, less what is not an index's to give.
		delete(now.Users, me)
		return now, true, nil
	}
	return nobody(), true, nil
}

// putAt gives the index path p the access a, as it is now.
func (w *mirrorWalk) putAt(p string, a Access, own uint16) (narrowed bool, err error) {
	st, err := os.Lstat(p)
	if err != nil {
		return false, err
	}
	_, narrowed, err = w.put.put(p, st, a, own)
	return narrowed, err
}

// first is what the index folder at p, whose access is to be want, has until
// everything in it is done: want, or what it has now as well where want lets
// in more. opens says there is more to give it then.
func (w *mirrorWalk) first(p string, st os.FileInfo, want Access) (a Access, opens bool, err error) {
	dry := w.put
	dry.dry = true
	if changes, _, err := dry.put(p, st, want, 7); err != nil || !changes {
		return want, false, err
	}
	now, err := OfStat(p, st)
	if err != nil {
		return nobody(), true, nil
	}
	if now = now.folder(); !want.wider(now, uint32(os.Geteuid())) {
		return want, false, nil
	}
	return want.both(now, nil), true, nil
}

// dir goes over the index folder at index and those in it, and reports
// whether all of them have what they are to have. On the way down a folder
// is only ever closed; it opens on the way back up, once everything in it is
// done, so one closed inside another that opens is never reached between the
// two. Where something in it failed, or the pass was stopped, it stays so.
func (w *mirrorWalk) dir(rel, index string, known, alone bool) bool {
	if w.stopped() {
		return false
	}
	st, err := os.Lstat(index)
	if err != nil {
		w.fail(err)
		return errors.Is(err, fs.ErrNotExist)
	}
	if !st.IsDir() {
		return true
	}
	a, reread, unlisted := nobody(), false, false
	var from Folder
	if known {
		var err error
		a, from, err = w.m.source(w.ctx, w.root, rel)
		known, unlisted = err == nil, errors.Is(err, errUnlisted)
		if w.stopped() {
			return false // perhaps with nobody's groups known
		}
	}
	replaced := func() {
		a, known = nobody(), false
		_, err := os.Lstat(filepath.Join(index, "db.db"))
		reread = err == nil
	}
	if known && w.fresh && !w.m.madeFrom(index, from, true) {
		replaced()
	}
	me := uint32(os.Geteuid())
	open := false
	if now, err := OfStat(index, st); err == nil {
		open = now.folder().wider(a.folder(), me)
	}
	narrowed, stale, opens, shut, done := false, false, false, false, true
	if !w.m.Dry {
		var to Access
		if err = noDefault(index); err == nil {
			to, opens, err = w.first(index, st, a.folder())
		}
		// Only where it would open, as each check reads a database: one whose
		// source did not open is read again by the sync all the same.
		if err == nil && opens && !alone && !w.fresh && !w.m.madeFrom(index, from, false) {
			replaced()
			to, opens = a, false
		}
		if err == nil {
			_, narrowed, err = w.put.put(index, st, to, 7)
		}
		if shut = errors.Is(err, errShut); err != nil && !shut {
			w.fail(err)
			return errors.Is(err, fs.ErrNotExist)
		}
	}
	entries, err := os.ReadDir(index)
	if err != nil {
		w.fail(err)
		return errors.Is(err, fs.ErrNotExist)
	}
	failed := func(err error) {
		w.fail(err)
		done = done && errors.Is(err, fs.ErrNotExist)
	}
	for _, e := range entries {
		if e.IsDir() || e.Type()&fs.ModeSymlink != 0 || w.m.Dry {
			continue
		}
		p := filepath.Join(index, e.Name())
		fst, err := os.Lstat(p)
		if err != nil {
			failed(err)
			continue
		}
		if !fst.Mode().IsRegular() {
			continue
		}
		// Anything beside db.db is the Studio's own.
		fa := nobody()
		if e.Name() == "db.db" {
			if fa, stale, err = w.database(rel, p, fst, a); err != nil {
				failed(err)
				continue
			}
		}
		if _, _, err := w.put.put(p, fst, fa, 6); err != nil && !errors.Is(err, errShut) {
			failed(err)
		}
	}
	if !alone {
		if w.m.between != nil {
			w.m.between(rel)
		}
		done = w.inside(rel, index, entries, known) && done
	}
	if opens && !alone && done && !w.stopped() {
		// No more than its source gives by now.
		if now, f, err := w.m.source(w.ctx, w.root, rel); err == nil && f == from {
			to := a.folder()
			if to.wider(now.folder(), me) {
				to = to.both(now.folder(), nil)
			}
			narrowed, err = w.putAt(index, to, 7)
			if shut = errors.Is(err, errShut); err != nil && !shut {
				failed(err)
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if stale && !shut || reread {
		w.rep.Stale = append(w.rep.Stale, filepath.ToSlash(rel))
	}
	w.rep.Held = w.rep.Held || opens && alone
	w.rep.Folders++
	if known && a.everyone()&permRX != permRX {
		// Closed to some account: by its mode, or by an entry of its
		// access list that leaves one out.
		w.rep.Restricted++
		if w.m.Dry {
			// For the check alone, by number: Named gives the names.
			w.rep.Shut = nearestShut(w.rep.Shut, shutOf(filepath.ToSlash(rel), a))
		}
	}
	if open {
		w.rep.Open++
	}
	if unlisted {
		w.rep.Unlisted++
	}
	if !known || shut {
		w.rep.Closed++
	} else if narrowed {
		w.rep.Narrowed++
	}
	if (!known || shut || narrowed) && len(w.rep.Examples) < reportExamples {
		w.rep.Examples = append(w.rep.Examples, filepath.ToSlash(rel))
	}
	return done
}

// nearestShut is list with s, kept to the reportExamples folders nearest
// the top, by depth and then by path: the walk reaches them in no set
// order, and the check names the same ones each time.
func nearestShut(list []Shut, s Shut) []Shut {
	list = append(list, s)
	slices.SortFunc(list, func(a, b Shut) int {
		return cmp.Or(cmp.Compare(strings.Count(a.Path, "/"), strings.Count(b.Path, "/")), strings.Compare(a.Path, b.Path))
	})
	return list[:min(len(list), reportExamples)]
}

// shutOf is the folder rel, of access a, with who may open it.
func shutOf(rel string, a Access) Shut {
	s := Shut{Path: shown(rel)}
	for _, id := range slices.Sorted(maps.Keys(a.Users)) {
		if a.Users[id]&permRX == permRX {
			s.Users = append(s.Users, strconv.FormatUint(uint64(id), 10))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(a.Groups)) {
		if a.Groups[id]&permRX == permRX {
			s.Groups = append(s.Groups, strconv.FormatUint(uint64(id), 10))
		}
	}
	return s
}

// Named gives the accounts and groups of rep.Shut their names, as the
// system's name service has them: getent, as groupsOf asks, for names only
// LDAP or SSSD know, which Go's own lookup does not read in a build without
// cgo. One question for the accounts and one for the groups, of three
// seconds each; a number it does not answer stays a number.
func Named(ctx context.Context, rep *Report) {
	for _, db := range []string{"passwd", "group"} {
		var ids []string
		for _, s := range rep.Shut {
			ids = append(ids, map[string][]string{"passwd": s.Users, "group": s.Groups}[db]...)
		}
		if len(ids) == 0 {
			continue
		}
		names := namesOf(ctx, db, slices.Compact(slices.Sorted(slices.Values(ids))))
		for i := range rep.Shut {
			list := &rep.Shut[i].Users
			if db == "group" {
				list = &rep.Shut[i].Groups
			}
			for k, id := range *list {
				if n, ok := names[id]; ok {
					(*list)[k] = shown(n)
				}
			}
		}
	}
}

func namesOf(ctx context.Context, db string, ids []string) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "getent", append([]string{db}, ids...)...)
	cmd.WaitDelay = 100 * time.Millisecond
	// Exit 2 is some not found; the lines it gave are good.
	b, _ := cmd.Output()
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) >= 3 && f[0] != "" {
			out[f[2]] = f[0]
		}
	}
	return out
}

// shown is s with each control or direction character as its code, so a
// name or a path cannot change how the page around it reads.
func shown(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			fmt.Fprintf(&b, "\\u%04X", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// inside is dir for the folders in index, side by side where there is room.
func (w *mirrorWalk) inside(rel, index string, entries []fs.DirEntry, known bool) bool {
	var wg sync.WaitGroup
	var undone atomic.Bool
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		each := func() {
			if !w.dir(filepath.Join(rel, e.Name()), filepath.Join(index, e.Name()), known, false) {
				undone.Store(true)
			}
		}
		select {
		case w.slots <- struct{}{}:
			wg.Add(1)
			go func() {
				defer func() { <-w.slots; wg.Done() }()
				each()
			}()
		default:
			each()
		}
	}
	wg.Wait()
	return !undone.Load()
}

// Blocked is the first folder above p, from the top, that not everyone on
// this system may pass; "" where everyone reaches p's folder.
func Blocked(p string) (string, error) {
	out := ""
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		a, _, err := Of(d)
		if err != nil {
			return "", err
		}
		all := a.floor()
		for _, u := range a.Users {
			all &= u
		}
		if all&permX == 0 {
			out = d
		}
		if d == filepath.Dir(d) {
			return out, nil
		}
	}
}

// Loose is the first of dir and the folders above it in which another
// account could put something else in dir's place, or in dir itself, with
// why; "" for none. A folder above that is sticky keeps what is in it to
// who owns it, and one not there yet is passed over.
func Loose(dir string) (at, why string) {
	me := uint32(os.Geteuid())
	for d := dir; ; d = filepath.Dir(d) {
		st, err := os.Lstat(d)
		if errors.Is(err, fs.ErrNotExist) {
			// Not made yet: its maker's, in what is there.
			continue
		}
		if err != nil {
			return d, "it cannot be read"
		}
		uid, _, _, ok := idsOf(st)
		a, err := OfStat(d, st)
		switch {
		case !ok || err != nil:
			return d, "who may write in it cannot be read"
		case !st.IsDir():
			return d, "it is not a folder"
		case uid != me && (uid != 0 || d == dir):
			return d, "it belongs to another account"
		}
		if d == dir || st.Mode()&os.ModeSticky == 0 {
			write := a.Other
			for id, p := range a.Users {
				if id != me && id != 0 {
					write |= p
				}
			}
			for id, p := range a.Groups {
				if id != 0 {
					write |= p
				}
			}
			if write&2 != 0 {
				return d, "other accounts can write in it"
			}
		}
		if d == filepath.Dir(d) {
			return "", ""
		}
	}
}
