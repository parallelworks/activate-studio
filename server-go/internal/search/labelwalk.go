package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A search limited to labels (ScopeOpts.Labels): which paths of each
// library carry one is read first, and its walk finds files among those
// alone (gufi's labels.go), so a labeled file is found however low it
// ranks. A library whose labels are not read in the search's time, or
// cannot be read, is left out and named: it is never searched without the
// limit. One where no path carries a label needs no walk.

// errNoLabels is a Studio with no label store to ask.
var errNoLabels = errors.New("its labels could not be read")

// labelPaths is the paths of a library that carry one of the labels want,
// none inside another; part, where only some of its labels were read; or
// why they were not.
func (e *Engine) labelPaths(ctx context.Context, l libraries.Library, want []string) (paths []string, part string, err error) {
	switch {
	case e.personRoot(l.IndexRoot):
		// What their own reading of the index gives, never what the
		// Studio keeps.
		m, err := e.PersonLabels(ctx, l.IndexRoot)
		if err != nil {
			return nil, "", err
		}
		return m.Carrying(want), "", nil
	case e.Tags == nil:
		return nil, "", errNoLabels
	case l.ID == libraries.PrimaryID:
		return e.Tags.MainCarrying(ctx, want)
	case e.Tags.Library == nil:
		return nil, "", errNoLabels
	}
	paths, err = e.Tags.Library.Carrying(kb.StateKey(l.ID, l.IndexRoot), want)
	return paths, "", err
}

// labelWhy is why l is left out where its labels could not be read.
func (e *Engine) labelWhy(ctx context.Context, l libraries.Library, err error) string {
	if e.readsAsPersonRoot(l.IndexRoot) {
		return e.failureReason(ctx, l, err)
	}
	return err.Error()
}

// parentOf is the folder of rel in its library, "" for the top one.
func parentOf(rel string) string { return rel[:max(0, strings.LastIndexByte(rel, '/'))] }

// labelCover is a library's labeled paths, to ask whether a path carries
// a label: its own or a folder's above it.
type labelCover map[string]bool

func coverOf(paths []string) labelCover {
	c := make(labelCover, len(paths))
	for _, p := range paths {
		c[p] = true
	}
	return c
}

func (c labelCover) has(rel string) bool {
	for ; rel != ""; rel = parentOf(rel) {
		if c[rel] {
			return true
		}
	}
	return c[""]
}

// namesIn is, for the folder dir of a library, whether all its files carry
// a label, else the names in it that do.
func (c labelCover) namesIn(dir string) (all bool, names []string) {
	if c.has(dir) {
		return true, nil
	}
	for p := range c {
		if parentOf(p) == dir {
			names = append(names, path.Base(p))
		}
	}
	sort.Strings(names)
	return false, names
}

// remoteLine is the most of a command sent to another computer: Linux
// takes 128 KiB for an argument, and a login that runs only gufi_query is
// sent its whole command as one. No file can be sent there, so a longer
// list of labeled paths is walked for in parts (labelParts). A variable for
// tests.
var remoteLine = 120 * 1024

// labelPartMin is the least room for a part's labeled paths, whatever the
// rest of the command takes.
var labelPartMin = 16 * 1024

// remoteWalksAtOnce is how many of one search's walks for such parts run
// at once there.
const remoteWalksAtOnce = 3

// labelParts is roots' labeled paths in as many lists as it takes for
// each to be under most bytes as a shell word of a command: each list is
// of a walk of its own, and no path is in two.
func labelParts(roots []gufi.LabeledRoot, most int) [][]gufi.LabeledRoot {
	// A quote is doubled for SQL, each then closed and opened again for
	// the shell; JSON escapes a backslash, a double quote and a newline.
	cost := func(s string) int {
		return len(s) + 7*strings.Count(s, "'") + strings.Count(s, `"`) + strings.Count(s, `\`) + 5*strings.Count(s, "\n")
	}
	var out [][]gufi.LabeledRoot
	var now []gufi.LabeledRoot
	n := 0
	for _, r := range roots {
		started, dir := false, ""
		for _, p := range r.Paths {
			d, name := path.Split(p)
			file, folder, root := cost(name)+4, cost(d)+6, cost(r.Root)+160
			c := file
			if !started || d != dir {
				c += folder
			}
			if !started {
				c += root
			}
			if n > 0 && n+c > most {
				out, now, n, started = append(out, now), nil, 0, false
				c = file + folder + root
			}
			if !started {
				now = append(now, gufi.LabeledRoot{Root: r.Root})
				started = true
			}
			last := &now[len(now)-1]
			last.Paths = append(last.Paths, p)
			dir = d
			n += c
		}
	}
	if len(now) > 0 {
		out = append(out, now)
	}
	return out
}

// labeledWalk is WalkSearch of roots for the files that carry a label:
// paths is each root's labeled paths. One walk here, and as the person,
// whose list travels with the query's other values; on another computer
// as many as the list takes. Any that fails fails them all, so no library
// is answered in part without that being said.
func (e *Engine) labeledWalk(ctx context.Context, text string, lim gufi.WalkLimits, roots []string, paths map[string][]string, vectors []gufi.QueryVector, refine *gufi.RefineSpec) ([]gufi.WalkRow, error) {
	var set []gufi.LabeledRoot
	given := map[string]string{}
	for _, r := range roots {
		if len(paths[r]) == 0 {
			continue
		}
		at, err := e.printedRoot(r)
		if err != nil {
			return nil, err
		}
		given[at] = r
		set = append(set, gufi.LabeledRoot{Root: at, Paths: paths[r]})
	}
	if len(set) == 0 {
		return nil, nil
	}
	parts := [][]gufi.LabeledRoot{set}
	if strings.HasPrefix(roots[0], libraries.RemotePrefix) && !e.personRoot(roots[0]) {
		l := lim
		l.Labels = &gufi.LabelSet{}
		var printed []string
		for _, s := range set {
			printed = append(printed, s.Root)
		}
		rest := 0
		for _, a := range append(gufi.OnePassStages(text, l, printed, vectors, refine), printed...) {
			rest += len(remote.ShellWord(a)) + 1
		}
		// A line some shells cannot take in quotes is sent encoded, a
		// third longer (remote.DirectCommand).
		parts = labelParts(set, max(labelPartMin, remoteLine*3/4-rest))
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	rows := make([][]gufi.WalkRow, len(parts))
	slots := make(chan struct{}, remoteWalksAtOnce)
	var wg sync.WaitGroup
	var once sync.Once
	var failed error
	for i, p := range parts {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			err := ctx.Err()
			if err == nil {
				l := lim
				l.Labels = &gufi.LabelSet{Roots: p}
				var at []string
				for _, r := range p {
					at = append(at, given[r.Root])
				}
				rows[i], err = e.WalkSearch(ctx, text, l, at, vectors, refine)
			}
			if err != nil {
				// The first to fail says why; the others stop for it.
				once.Do(func() { failed = err })
				stop()
			}
		})
	}
	wg.Wait()
	if failed != nil {
		return nil, failed
	}
	return slices.Concat(rows...), nil
}

// printedRoot is an index's root as its walk prints it.
func (e *Engine) printedRoot(root string) (string, error) {
	if strings.HasPrefix(root, libraries.RemotePrefix) {
		return e.RemoteIndexRoot(root)
	}
	return filepath.Abs(root)
}

// startsMax is the most characters of the folders a limited walk here
// starts from, which are on its command line; past it, the whole tree is
// walked.
func startsMax() int {
	if commandLineMax > 0 {
		return 2000
	}
	return 256 * 1024
}

// labelStarts is the index folders a walk here has to go through for the
// labeled paths of set, none inside another: a labeled folder's own, a
// labeled file's folder. The whole trees where that is no less, or where
// it cannot be told; none where the index has none of the paths, which are
// of files gone since.
func labelStarts(set *gufi.LabelSet) []string {
	var whole, out []string
	for _, r := range set.Roots {
		whole = append(whole, r.Root)
	}
	size := 0
	for _, r := range set.Roots {
		dir := func(rel string) string { return filepath.Join(r.Root, filepath.FromSlash(rel)) }
		if ok, err := isIndexDir(r.Root); err != nil || !ok {
			// Walked, so that the walk says what is wrong with it.
			return whole
		}
		at := map[string]bool{}
		for _, p := range r.Paths {
			if p == "" {
				return whole
			}
			ok, err := isIndexDir(dir(p))
			if err == nil && !ok {
				p = parentOf(p)
				ok, err = isIndexDir(dir(p))
			}
			if err != nil || p == "" {
				return whole
			}
			if ok {
				at[p] = true
			}
		}
		for p := range at {
			inside := false
			for a := parentOf(p); a != "" && !inside; a = parentOf(a) {
				inside = at[a]
			}
			if !inside {
				out = append(out, dir(p))
				size += len(dir(p)) + 3
			}
		}
		if size > startsMax() {
			return whole
		}
	}
	sort.Strings(out)
	return out
}

// isIndexDir is whether dir is a folder of an index.
func isIndexDir(dir string) (bool, error) {
	_, err := os.Stat(filepath.Join(dir, "db.db"))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return err == nil, err
}

// labelInline is the most bytes of labeled paths a walk here is given in
// its command; more are read from a file (labelsInFile). All are on
// Windows, whose programs are given little.
func labelInline() int {
	if argMax > 0 {
		return 0
	}
	return 48 * 1024
}

// labelsInFile is set with its labeled paths in a file made for this walk
// alone, where they are too long for its command here; done removes it.
func (e *Engine) labelsInFile(set *gufi.LabelSet) (*gufi.LabelSet, func(), error) {
	keys := set.LabelKeys()
	size := 0
	for _, k := range keys {
		size += len(k) + 6
	}
	if size <= labelInline() {
		return set, func() {}, nil
	}
	p, done, err := e.walkValuesFile()
	if err == nil {
		if err = writeLabelsDB(p, keys); err != nil {
			done()
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("the file its labeled paths are read from could not be written: %v", err)
	}
	return &gufi.LabelSet{Roots: set.Roots, File: sqlPlace(p)}, done, nil
}

// writeLabelsDB writes keys as table lb (k) of the SQLite file at p.
func writeLabelsDB(p string, keys []string) error {
	db, err := sql.Open("sqlite", p)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=OFF; CREATE TABLE lb (k TEXT PRIMARY KEY) WITHOUT ROWID"); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.Prepare("INSERT OR IGNORE INTO lb VALUES (?)")
	if err != nil {
		return err
	}
	defer st.Close()
	for _, k := range keys {
		if _, err := st.Exec(k); err != nil {
			return err
		}
	}
	return tx.Commit()
}
