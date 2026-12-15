package kb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// indexDir is what the cache holds of one index folder's db.db: the parts
// in has, each read when first asked for.
type indexDir struct {
	stamp  string
	has    part
	rolled bool
	// own and files are the folder's labels and its files' by name.
	own   []string
	files map[string][]string
	// counts and labelCounts are the rows the counts walks' per-folder
	// stages make in the folder: sizes by type with its totals, and label
	// counts.
	counts, labelCounts []aggRow
}

type part uint8

const (
	partLabels part = 1 << iota
	partCounts
	partLabelCounts
)

// with is d with more's parts too, when both are of the same db.db.
func (d *indexDir) with(more *indexDir) *indexDir {
	if d == nil || d.rolled || more.rolled || d.stamp != more.stamp {
		return more
	}
	n := *d
	n.has |= more.has
	if more.has&partLabels != 0 {
		n.own, n.files = more.own, more.files
	}
	if more.has&partCounts != 0 {
		n.counts = more.counts
	}
	if more.has&partLabelCounts != 0 {
		n.labelCounts = more.labelCounts
	}
	return &n
}

// aggRow is a key with a count and bytes, either NULL as SQL makes it.
type aggRow struct {
	k    string
	n, b sql.NullFloat64
}

// dirCacheMax bounds the folders kept; past it the cache starts over, and
// an index with more folders than this is read for its label maps by a
// walk, as before, not folder by folder.
const dirCacheMax = 65536

const sqlDirLabels = `SELECT 'd', '', CAST(x.value AS TEXT) FROM summary s JOIN xattrs_pwd x ON s.inode = x.inode WHERE CAST(x.name AS TEXT) = '` + TagXattr + `'` +
	` UNION ALL SELECT 'f', e.name, CAST(x.value AS TEXT) FROM entries e JOIN xattrs_pwd x ON e.inode = x.inode WHERE CAST(x.name AS TEXT) = '` + TagXattr + `';`

// ExtSQL is a file's type in the counts: what follows the last dot of its
// name, lowercased, or "".
const ExtSQL = `lower(CASE WHEN name LIKE '%.%' THEN replace(name, rtrim(name, replace(name, '.', '')), '') ELSE '' END)`

// sqlFolder is a folder's summary in one row: its row count; whether it is
// not plain (rolled up, holding rolled-up entries, or its row not its root),
// so its vrpentries is not its entries; and summaryRows' values.
const sqlFolder = "SELECT count(*), coalesce(max(isrolledup), 0) != 0 OR coalesce(max(isroot), 0) != 1 OR EXISTS (SELECT 1 FROM pentries_rollup)," +
	" sum(totfiles), sum(totsize), max(max(maxmtime), max(mtime)) FROM summary;"

// sqlExtRows and sqlLabelRows are, in a plain folder, the rows the counts
// walks (search's TreeStats, corpusStats) insert from its vrpentries, read
// from its entries: vrpentries makes the same rows through two nested views
// and a UNION, which cost a walk more than all its other queries.
const sqlExtRows = "SELECT " + ExtSQL + ", count(*), sum(size) FROM entries GROUP BY 1;"

const sqlLabelRows = "SELECT CAST(x.value AS TEXT), count(*) FROM entries v JOIN xattrs_pwd x ON v.inode = x.inode WHERE CAST(x.name AS TEXT) = '" + TagXattr + "' GROUP BY 1" +
	" UNION ALL SELECT CAST(x.value AS TEXT), count(*) FROM summary s JOIN xattrs_pwd x ON s.inode = x.inode WHERE CAST(x.name AS TEXT) = '" + TagXattr + "' GROUP BY 1;"

// summaryRows are the rows the counts walks insert after a folder's types.
func summaryRows(dirs int, files, bytes, mtime sql.NullFloat64) []aggRow {
	zero := sql.NullFloat64{Valid: true}
	return []aggRow{
		{k: "\x01summary", n: files, b: bytes},
		{k: "\x01dirs", n: sql.NullFloat64{Float64: float64(dirs), Valid: true}, b: zero},
		{k: "\x01mtime", n: mtime, b: zero},
	}
}

// dbStamp changes whenever db.db or its -wal is written.
func dbStamp(db string) (string, bool) { return stampOf(db, true) }

// stampOf is dbStamp, the -wal looked for only when wal.
func stampOf(db string, wal bool) (string, bool) {
	st, err := os.Stat(db)
	if err != nil {
		return "", false
	}
	s := strconv.FormatInt(st.Size(), 10) + "." + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	if !wal {
		return s, true
	}
	if w, err := os.Stat(db + "-wal"); err == nil {
		s += "." + strconv.FormatInt(w.Size(), 10) + "." + strconv.FormatInt(w.ModTime().UnixNano(), 10)
	}
	return s, true
}

func readIndexDir(db, stamp string, parts part) (*indexDir, error) {
	conn, err := sql.Open("sqlite", sqliteuri.File(db, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	d := &indexDir{stamp: stamp, has: parts}
	var n, other int
	var files, bytes, mtime sql.NullFloat64
	if err := conn.QueryRow(sqlFolder).Scan(&n, &other, &files, &bytes, &mtime); err != nil {
		return nil, err
	}
	if n != 1 || other != 0 {
		return &indexDir{stamp: stamp, rolled: true}, nil
	}
	if parts&partLabels != 0 {
		rows, err := conn.Query(sqlDirLabels)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var kind, name, value string
			if err := rows.Scan(&kind, &name, &value); err != nil {
				return nil, err
			}
			if kind == "d" {
				d.own = splitTags(value)
			} else {
				if d.files == nil {
					d.files = map[string][]string{}
				}
				d.files[name] = splitTags(value)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		rows.Close()
	}
	if parts&partCounts != 0 {
		if d.counts, err = aggRows(conn, sqlExtRows, true); err != nil {
			return nil, err
		}
		d.counts = append(d.counts, summaryRows(n, files, bytes, mtime)...)
	}
	if parts&partLabelCounts != 0 {
		if d.labelCounts, err = aggRows(conn, sqlLabelRows, false); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func aggRows(conn *sql.DB, q string, withBytes bool) ([]aggRow, error) {
	rows, err := conn.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []aggRow
	for rows.Next() {
		var k sql.NullString
		var r aggRow
		dst := []any{&k, &r.n}
		if withBytes {
			dst = append(dst, &r.b)
		}
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		r.k = k.String
		out = append(out, r)
	}
	return out, rows.Err()
}

// indexDirs is readDirs of the main index, for labels.
func (t *Tags) indexDirs(rels []string) (map[string]*indexDir, bool) {
	return t.readDirs(context.Background(), t.Roots.GufiIndex, rels, nil, partLabels, nil)
}

// readDirs reads parts of the folders rels of the index at root (keyed by
// path relative to it), each from the cache while its db.db's stamp (from
// known, else a stat) is unchanged. When rels are every folder from *tree
// down and most lack a part, one walk reads what they lack (walkDirs). A
// folder the index lacks is absent from the answer; ok is false when one is
// rolled up or unreadable.
func (t *Tags) readDirs(ctx context.Context, root string, rels []string, known map[string]string, parts part, tree *string) (map[string]*indexDir, bool) {
	out := make(map[string]*indexDir, len(rels))
	var miss []string
	stamps := map[string]string{}
	kept := map[string]*indexDir{}
	var lack part
	t.mu.Lock()
	if t.dirs == nil || len(t.dirs) > dirCacheMax {
		t.dirs = map[string]*indexDir{}
	}
	cached := make(map[string]*indexDir, len(rels))
	for _, r := range rels {
		cached[r] = t.dirs[filepath.Join(root, r)]
	}
	t.mu.Unlock()
	for _, r := range rels {
		var s string
		var ok bool
		if known != nil {
			s, ok = known[r]
		} else {
			s, ok = dbStamp(filepath.Join(root, r, "db.db"))
		}
		if !ok {
			continue
		}
		c := cached[r]
		if c != nil && c.stamp == s {
			if c.rolled || c.has&parts == parts {
				out[r] = c
				continue
			}
			kept[r] = c
		}
		stamps[r] = s
		miss = append(miss, r)
		lack |= parts &^ kept[r].partsHeld()
	}
	read := make([]*indexDir, len(miss))
	errs := make([]error, len(miss))
	var left []int
	walked := map[string]*indexDir{}
	if tree != nil && t.Runner != nil && len(miss) > walkMin && len(miss)*walkShare > len(rels) {
		walked = t.walkDirs(ctx, root, *tree, stamps, lack)
	}
	for i, r := range miss {
		if read[i] = walked[r]; read[i] == nil {
			left = append(left, i)
		}
	}
	var wg sync.WaitGroup
	var next atomic.Int64
	for range min(8, len(left)) {
		wg.Go(func() {
			for {
				j := int(next.Add(1) - 1)
				if j >= len(left) {
					return
				}
				i := left[j]
				r := miss[i]
				read[i], errs[i] = readIndexDir(filepath.Join(root, r, "db.db"), stamps[r], parts&^kept[r].partsHeld())
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, false
		}
	}
	t.mu.Lock()
	for i, r := range miss {
		k := filepath.Join(root, r)
		// Parts another reader added meanwhile stay.
		d := t.dirs[k].with(kept[r].with(read[i]))
		out[r] = d
		t.dirs[k] = d
	}
	t.mu.Unlock()
	for _, d := range out {
		if d.rolled {
			return nil, false
		}
	}
	return out, true
}

// partsHeld is the parts d holds; none for no entry.
func (d *indexDir) partsHeld() part {
	if d == nil {
		return 0
	}
	return d.has
}

// A walk reads the missing folders when more than walkMin are missing and
// they are more than 1/walkShare of the subtree: opening a folder's db.db
// here costs about seven times what gufi_query's threads spend on it.
const (
	walkMin   = 16
	walkShare = 8
)

// walkDirs reads parts of the folders of the index at root from sub down
// that stamps holds (keyed by path relative to root), as readIndexDir
// would, in one gufi_query walk: each folder prints its rows tagged with
// its path, a last row marking it done. A folder the walk did not finish
// is absent; any line not in that form leaves the answer empty.
func (t *Tags) walkDirs(ctx context.Context, root, sub string, stamps map[string]string, parts part) map[string]*indexDir {
	// path() is the folder walked, as rpath(sname, sroll) of its root row
	// is when the folder is not rolled up (a rolled-up one fails the r row).
	var q string
	if parts&partLabels != 0 {
		q += "SELECT 'x', path(), * FROM (" + strings.TrimSuffix(sqlDirLabels, ";") + "); "
	}
	if parts&partCounts != 0 {
		q += "SELECT 'c', path(), * FROM (" + strings.TrimSuffix(sqlExtRows, ";") + "); "
	}
	if parts&partLabelCounts != 0 {
		q += "SELECT 'l', path(), *, NULL FROM (" + strings.TrimSuffix(sqlLabelRows, ";") + "); "
	}
	q += "SELECT 'r', path(), * FROM (" + strings.TrimSuffix(sqlFolder, ";") + ");"
	res, err := t.Runner.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Timeout: 60 * time.Second,
		Args: []string{"-n", localThreads, "-d", tagDelim, "-E", q, filepath.Join(root, sub)}})
	if err != nil {
		return nil
	}
	type folder struct {
		d    *indexDir
		done bool
	}
	got := map[string]*folder{}
	num := func(s string) sql.NullFloat64 {
		f, err := strconv.ParseFloat(s, 64)
		return sql.NullFloat64{Float64: f, Valid: s != "" && err == nil}
	}
	for l := range strings.SplitSeq(string(res.Stdout), "\n") {
		if l == "" {
			continue
		}
		f := strings.Split(l, tagDelim)
		want := 5
		if f[0] == "r" {
			want = 7
		}
		if len(f) != want {
			return nil
		}
		rel, ok := strings.CutPrefix(f[1], root)
		if !ok || (rel != "" && rel[0] != '/') {
			return nil
		}
		rel = strings.TrimPrefix(rel, "/")
		p := got[rel]
		if p == nil {
			p = &folder{d: &indexDir{stamp: stamps[rel], has: parts}}
			got[rel] = p
		}
		switch f[0] {
		case "x":
			if f[2] == "d" {
				p.d.own = splitTags(f[4])
			} else {
				if p.d.files == nil {
					p.d.files = map[string][]string{}
				}
				p.d.files[f[3]] = splitTags(f[4])
			}
		case "c":
			p.d.counts = append(p.d.counts, aggRow{k: f[2], n: num(f[3]), b: num(f[4])})
		case "l":
			p.d.labelCounts = append(p.d.labelCounts, aggRow{k: f[2], n: num(f[3])})
		case "r":
			p.done = true
			if f[2] != "1" || f[3] != "0" {
				p.d = &indexDir{stamp: stamps[rel], rolled: true}
			} else if parts&partCounts != 0 {
				p.d.counts = append(p.d.counts, summaryRows(1, num(f[4]), num(f[5]), num(f[6]))...)
			}
		default:
			return nil
		}
	}
	out := make(map[string]*indexDir, len(stamps))
	for rel, p := range got {
		if _, want := stamps[rel]; want && p.done {
			out[rel] = p.d
		}
	}
	return out
}

// folderMaps reads the label maps' rows from every index folder's db.db,
// each from the cache while that file is unchanged: a stat a folder where a
// walk opens and queries every one. ok is false when the walk must answer
// (a rolled-up or unreadable folder, or more folders than the cache holds).
func (t *Tags) folderMaps(ctx context.Context, m *tagMaps) bool {
	rels, stamps, ok := folderStamps(t.Roots.GufiIndex, "")
	if !ok {
		return false
	}
	top := ""
	idx, ok := t.readDirs(ctx, t.Roots.GufiIndex, rels, stamps, partLabels, &top)
	if !ok {
		return false
	}
	for _, r := range rels {
		if d := idx[r]; d != nil && d.own != nil {
			m.set(true, r, d.own)
		}
	}
	for _, r := range rels {
		d := idx[r]
		if d == nil {
			continue
		}
		names := make([]string, 0, len(d.files))
		for n := range d.files {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			p := n
			if r != "" {
				p = r + "/" + n
			}
			m.set(false, p, d.files[n])
		}
	}
	return true
}

// folderStamps is each folder of the index at root from sub down, relative
// to root, as gufi_query descends them, in filepath.WalkDir's order, with
// its db.db's stamp where it has one. Up to 8 folders are listed at once,
// and a folder's listing says whether it has a -wal to stat. ok is false
// past dirCacheMax folders, when one cannot be listed, and when sub is not a
// plain folder (a symlink one, which gufi_query follows).
func folderStamps(root, sub string) (rels []string, stamps map[string]string, ok bool) {
	rels, stamps, _, ok = listFolders(root, sub, nil)
	return rels, stamps, ok
}

// listFolders is folderStamps, with ext the folders holding a file other
// than db.db whose name external matches (nil matches none).
func listFolders(root, sub string, external func(string) bool) (rels []string, stamps map[string]string, ext map[string]bool, ok bool) {
	top, err := filepath.Rel(root, filepath.Join(root, sub))
	if err != nil {
		return nil, nil, nil, false
	}
	if st, err := os.Lstat(filepath.Join(root, top)); err != nil || !st.IsDir() {
		return nil, nil, nil, false
	}
	if top == "." {
		top = ""
	}
	stamps, ext = map[string]string{}, map[string]bool{}
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		failed atomic.Bool
		seen   atomic.Int64
	)
	slots := make(chan struct{}, 8)
	var list func(rel string)
	list = func(rel string) {
		defer wg.Done()
		if failed.Load() || seen.Add(1) > dirCacheMax {
			failed.Store(true)
			return
		}
		slots <- struct{}{}
		dir := filepath.Join(root, rel)
		es, err := os.ReadDir(dir)
		var subs []string
		var db, wal, x bool
		for _, e := range es {
			switch n := e.Name(); {
			case e.IsDir():
				subs = append(subs, path.Join(rel, n))
				db = db || n == "db.db"
			case n == "db.db":
				db = true
			default:
				wal = wal || n == "db.db-wal"
				x = x || (external != nil && external(n))
			}
		}
		var s string
		if err == nil && db {
			s, db = stampOf(filepath.Join(dir, "db.db"), wal)
		}
		<-slots
		if err != nil {
			failed.Store(true)
			return
		}
		mu.Lock()
		rels = append(rels, rel)
		if db {
			stamps[rel] = s
		}
		if x {
			ext[rel] = true
		}
		mu.Unlock()
		for _, d := range subs {
			wg.Add(1)
			go list(d)
		}
	}
	wg.Add(1)
	list(filepath.ToSlash(top))
	wg.Wait()
	if failed.Load() || len(rels) == 0 {
		return nil, nil, nil, false
	}
	slices.SortFunc(rels, walkOrder)
	return rels, stamps, ext, true
}

// SubtreeStamp changes whenever a folder of the index at root from sub down
// is added, removed or written; ok is false where folderStamps' is.
func SubtreeStamp(root, sub string) (string, bool) {
	rels, stamps, ok := folderStamps(root, sub)
	if !ok {
		return "", false
	}
	h := sha256.New()
	for _, r := range rels {
		h.Write([]byte(strconv.Quote(r) + " " + stamps[r] + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// walkOrder is the order filepath.WalkDir visits folders in: by name at
// each level, each before what it holds.
func walkOrder(a, b string) int {
	for i := range min(len(a), len(b)) {
		x, y := a[i], b[i]
		switch {
		case x == y:
			continue
		case x == '/':
			return -1
		case y == '/':
			return 1
		}
		return int(x) - int(y)
	}
	return len(a) - len(b)
}

// CountRows are the rows the counts walks print for root/sub: sizes by type
// with the \x01 totals (TreeStats's, with \x01mtime), and with labels the
// label counts. They are summed from each folder's rows, read again only
// where its db.db changed. ok is false when the walk must answer.
func (t *Tags) CountRows(ctx context.Context, root, sub string, labels bool) (counts, labelCounts [][]string, ok bool) {
	parts := partCounts
	if labels {
		parts |= partLabelCounts
	}
	idx, ok := t.subtreeDirs(ctx, root, sub, parts)
	if !ok {
		return nil, nil, false
	}
	var cs, ls []aggRow
	for _, d := range idx {
		cs = append(cs, d.counts...)
		if labels {
			ls = append(ls, d.labelCounts...)
		}
	}
	if !labels {
		return groupRows(cs, true), nil, true
	}
	return groupRows(cs, true), groupRows(ls, false), true
}

// FolderTotals are the files and bytes of each index folder of root/sub
// (its summary row's totfiles and totsize), keyed by path relative to root,
// read as CountRows reads them. ok is false when the walk must answer.
func (t *Tags) FolderTotals(ctx context.Context, root, sub string) (map[string][2]float64, bool) {
	idx, ok := t.subtreeDirs(ctx, root, sub, partCounts)
	if !ok {
		return nil, false
	}
	out := make(map[string][2]float64, len(idx))
	for r, d := range idx {
		for _, c := range d.counts {
			if c.k == "\x01summary" {
				out[r] = [2]float64{c.n.Float64, c.b.Float64}
			}
		}
	}
	return out, true
}

// FoldersWithEntries is, from the cache alone, each folder of the index at
// root that holds entries, the only folders where a walk over its files
// finds rows: absolute paths in walk order. fill is true when a folder's
// counts are not cached under its db.db's stamp (FolderTotals reads them).
// ok is false then, and when the tree cannot be listed or is not plain, or
// a folder's name holds a line break, which a list of paths can't carry,
// or a folder with entries holds a file external matches: gufi_query
// attaches a folder's external databases only while it lists the folder's
// subfolders, which a walk over a list of folders never does.
func (t *Tags) FoldersWithEntries(root string, external func(string) bool) (dirs []string, fill, ok bool) {
	rels, stamps, ext, ok := listFolders(root, "", external)
	if !ok {
		return nil, false, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range rels {
		if strings.ContainsAny(r, "\r\n") {
			return nil, false, false
		}
		s, has := stamps[r]
		if !has {
			continue
		}
		d := t.dirs[filepath.Join(root, r)]
		switch {
		case d == nil || d.stamp != s || (!d.rolled && d.has&partCounts == 0):
			return nil, true, false
		case d.rolled:
			return nil, false, false
		}
		// A folder's rows by type come before summaryRows' three.
		if len(d.counts) > 3 {
			if ext[r] {
				return nil, false, false
			}
			dirs = append(dirs, filepath.Join(root, r))
		}
	}
	return dirs, false, true
}

// subtreeDirs is readDirs of every index folder of root/sub.
func (t *Tags) subtreeDirs(ctx context.Context, root, sub string, parts part) (map[string]*indexDir, bool) {
	rels, stamps, ok := folderStamps(root, sub)
	if !ok {
		return nil, false
	}
	return t.readDirs(ctx, root, rels, stamps, parts, &sub)
}

// groupRows is a counts walk's last stage over rows: SELECT k, sum(n)
// (max(n) for \x01mtime)[, sum(b)] ... GROUP BY k, a NULL sum printed "".
func groupRows(rows []aggRow, withBytes bool) [][]string {
	type acc struct{ n, b sql.NullFloat64 }
	by := map[string]*acc{}
	for _, r := range rows {
		a := by[r.k]
		if a == nil {
			a = &acc{}
			by[r.k] = a
		}
		if r.n.Valid {
			switch {
			case !a.n.Valid:
				a.n = r.n
			case r.k == "\x01mtime":
				a.n.Float64 = max(a.n.Float64, r.n.Float64)
			default:
				a.n.Float64 += r.n.Float64
			}
		}
		if r.b.Valid {
			if a.b.Valid {
				a.b.Float64 += r.b.Float64
			} else {
				a.b = r.b
			}
		}
	}
	num := func(v sql.NullFloat64) string {
		if !v.Valid {
			return ""
		}
		return strconv.FormatFloat(v.Float64, 'f', -1, 64)
	}
	out := [][]string{}
	for _, k := range slices.Sorted(maps.Keys(by)) {
		row := []string{k, num(by[k].n)}
		if withBytes {
			row = append(row, num(by[k].b))
		}
		out = append(out, row)
	}
	return out
}

// withAncestors is p and each folder above it, the library's root first.
func withAncestors(p string) []string {
	parts := strings.Split(p, "/")
	out := make([]string, len(parts))
	for j := range parts {
		out[j] = strings.Join(parts[:j], "/")
	}
	return out
}

// plainRel is a path the walk could give: no empty, "." or ".." part.
func plainRel(p string) bool {
	if p == "" {
		return true
	}
	for _, s := range strings.Split(p, "/") {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	return true
}

// hitLookup gives the label maps' two lookups for paths and the folders
// above them without the maps: the overlay's entries at those paths and the
// index folders they need, read from their db.db. With self, a path that is
// a folder answers dir too. ok is false when the maps must answer.
func (t *Tags) hitLookup(paths []string, self bool) (file, dir func(string) ([]string, bool), ok bool) {
	want, need := map[string]bool{}, map[string]bool{}
	var rels []string
	add := func(a string) {
		want[a] = true
		if !need[a] {
			need[a] = true
			rels = append(rels, a)
		}
	}
	for _, p := range paths {
		if !plainRel(p) {
			return nil, nil, false
		}
		want[p] = true
		for _, a := range withAncestors(p) {
			add(a)
		}
		if self {
			add(p)
		}
	}
	ovFiles, ovDirs := map[string][]string{}, map[string][]string{}
	if !t.Overlay.Empty() {
		for _, e := range t.Overlay.atPaths(want) {
			if e.Dir {
				ovDirs[e.Path] = e.Tags
			} else {
				ovFiles[e.Path] = e.Tags
			}
		}
	}
	idx := map[string]*indexDir{}
	if t.gufiOK() {
		var ok bool
		if idx, ok = t.indexDirs(rels); !ok {
			return nil, nil, false
		}
	}
	file = func(p string) ([]string, bool) {
		if v, ok := ovFiles[p]; ok {
			return v, true
		}
		a := withAncestors(p)
		if d := idx[a[len(a)-1]]; d != nil {
			v, ok := d.files[p[strings.LastIndexByte(p, '/')+1:]]
			return v, ok
		}
		return nil, false
	}
	dir = func(a string) ([]string, bool) {
		if v, ok := ovDirs[a]; ok {
			return v, true
		}
		if d := idx[a]; d != nil && d.own != nil {
			return d.own, true
		}
		return nil, false
	}
	return file, dir, true
}
