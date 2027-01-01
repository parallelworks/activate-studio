package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// IndexAccess is an administrator's choice that the main library's index
// takes the permissions of the folders it is of, kept in INDEX_BASE: the
// folder it was made for, and where the index tree is then kept. It is read
// as the server starts, since the index's place is fixed while it runs
// (ResolveIndex).
type IndexAccess struct {
	On bool `json:"on"`
	// Root is the main folder it is for, as the file system knows it (its
	// links followed); another main folder is another library, for which
	// it is off. KBRoot is KB_ROOT as it was written, so that the same
	// KB_ROOT leading elsewhere is told from another library.
	Root   string `json:"root"`
	KBRoot string `json:"kbRoot,omitempty"`
	// Place is the folder the administrator named for the tree, and Tree
	// the tree in it; both "" while it is off.
	Place string `json:"place,omitempty"`
	Tree  string `json:"tree,omitempty"`
	// Leftover is the tree this one replaced, removed at the next start.
	Leftover string `json:"leftover,omitempty"`
	// Pending is a tree being built that is not in use yet; one a stop cut
	// off is removed at the next start.
	Pending string `json:"pending,omitempty"`
	// At and By are when it was last changed, and who did.
	At string `json:"at,omitempty"`
	// InUse is when the first start to put it in use began, once it was
	// turned on: a chat begun before may hold what the shared library gave
	// as it was then. It stays while the setting stays on (built again,
	// moved, checked again) and is "" while off and until a start puts it
	// in use.
	InUse string `json:"inUse,omitempty"`
	By    string `json:"by,omitempty"`
	// ByID is the account of who turned it on, whose reading is checked
	// again once its tree is in use.
	ByID string `json:"byId,omitempty"`
}

func indexAccessFile(indexBase string) string { return filepath.Join(indexBase, "index-access.json") }

// ReadIndexAccess is the choice kept in indexBase: off where there is no
// file, and an error where there is one that cannot be read or does not say
// which folder it is for, which is not taken as off.
func ReadIndexAccess(indexBase string) (IndexAccess, error) {
	b, err := os.ReadFile(indexAccessFile(indexBase))
	if errors.Is(err, fs.ErrNotExist) {
		return IndexAccess{}, nil
	}
	if err != nil {
		return IndexAccess{}, fmt.Errorf("%s cannot be read: %w", indexAccessFile(indexBase), err)
	}
	return parseIndexAccess(indexBase, b)
}

func parseIndexAccess(indexBase string, b []byte) (IndexAccess, error) {
	var a IndexAccess
	err := json.Unmarshal(b, &a)
	switch {
	case err != nil:
	case a.Root == "" || !filepath.IsAbs(a.Root):
		// {} and null among them: a file that says nothing is not off.
		err = errors.New("it does not say which folder it is for")
	case a.On && (a.Tree == "" || a.Place == "" || filepath.Dir(a.Tree) != a.Place):
		// On, it always has a place of its own.
		err = errors.New("it is on with no place of its own")
	}
	if err != nil {
		return IndexAccess{}, fmt.Errorf("%s cannot be read: %w", indexAccessFile(indexBase), err)
	}
	return a, nil
}

// RootOf is root as the file system knows it, for IndexAccess.Root.
func RootOf(root string) string {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		return r
	}
	return filepath.Clean(root)
}

// SameRoot reports whether chosen, an IndexAccess.Root, is the folder root
// names: the same path once links are followed, or the same folder by
// another path. An error where root cannot be read: then it is not known.
func SameRoot(chosen, root string) (bool, error) {
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false, err
	}
	if r == filepath.Clean(chosen) {
		return true, nil
	}
	st, err := os.Stat(r)
	if err != nil {
		return false, err
	}
	if was, err := os.Stat(chosen); err == nil && os.SameFile(st, was) {
		return true, nil
	}
	return false, nil
}

// IndexMark is what a tree built with its folders' permissions carries in
// its top folder, written as it is finished: the main folder it was made
// for, the tree it was made as, that its permissions are its source's, and
// the number of its last build or sync, which the seal beside its sync
// state carries too (IndexSeal). Only the Studio's account reads it.
type IndexMark struct {
	Root        string `json:"root"`
	Tree        string `json:"tree"`
	Permissions string `json:"permissions"`
	Gen         int64  `json:"gen"`
}

// IndexMarkName is the mark's file in the tree's top folder.
const IndexMarkName = ".studio-index.json"

// MarkSource is IndexMark.Permissions for a tree whose folders take their
// source's permissions.
const MarkSource = "source"

// WriteIndexMark puts the mark of tree, made for root, at gen, in dir, the
// tree as it is built or synced.
func WriteIndexMark(dir, tree, root string, gen int64) error {
	return saveJSON(filepath.Join(dir, IndexMarkName), IndexMark{Root: RootOf(root), Tree: tree, Permissions: MarkSource, Gen: gen})
}

// ReadIndexMark is the mark in tree.
func ReadIndexMark(tree string) (IndexMark, error) {
	var m IndexMark
	b, err := os.ReadFile(filepath.Join(tree, IndexMarkName))
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	return m, err
}

// IndexState is whether the main library's index in use follows its
// folders' permissions.
type IndexState int

const (
	// IndexOff: as a Studio where it was never chosen.
	IndexOff IndexState = iota
	// IndexOn: the tree in use is the one built with the permissions.
	IndexOn
	// IndexNotKnown: something it rests on cannot be read or does not
	// agree, so nothing is taken as off.
	IndexNotKnown
)

// IndexInUse is ResolveIndex's answer, fixed for the run but for a whole
// build of a tree whose sync state did not agree (Rebuild).
type IndexInUse struct {
	State IndexState
	// Tree is the main library's index tree to use.
	Tree string
	// Why is why it is not known.
	Why string
	// Choice is the choice read; Chosen, that there is one.
	Choice IndexAccess
	Chosen bool
	// Other: the choice is for another main folder, so off for this one.
	Other bool
	// Rebuild: all agrees but the sync state, so the tree is built whole,
	// closed until then, and on once it is.
	Rebuild bool
	// SyncFrom is where the sync state of the tree in use is now, when
	// on: "" for INDEX_BASE, else the folder it comes from at this start
	// (sync-next, or this main folder's things put aside).
	SyncFrom string
	// Lost: the choice is gone while the record outside INDEX_BASE says
	// it was on (Record).
	Lost   bool
	Record IndexRecord
	// WriteRecord: the choice is on and its record is not there, so the
	// start writes it again.
	WriteRecord bool
	// MovedFrom is the folder the choice was made for, where the library
	// looks moved: the same KB_ROOT leading elsewhere, or that folder gone.
	MovedFrom string
	// Required: the launch asks for the folders' permissions, so off only
	// where an administrator turned it off.
	Required bool
	// PlaceMissing: the place, or the tree in it, is not there, as when
	// its disk is not mounted yet.
	PlaceMissing bool
	// RecordWhy is why the second record of the setting, outside
	// INDEX_BASE, cannot be read: a line for the administrator, never the
	// state.
	RecordWhy string
	// Elsewhere are the records of this library made for other
	// INDEX_BASEs: a line for the administrator, and nothing they name is
	// closed, moved or removed here.
	Elsewhere []IndexRecord
	// OnlyItsDisk are those of Elsewhere that differ from this Studio only
	// by INDEX_BASE's disk (IndexRecord.OnlyItsDisk).
	OnlyItsDisk []IndexRecord
}

// IndexPlaces are what ResolveIndex is given.
type IndexPlaces struct {
	// IndexBase holds the choice; DefaultTree is the tree without the
	// setting; Root is KB_ROOT as written.
	IndexBase, DefaultTree, Root string
	// Stash is where what goes with a main folder is put aside while
	// another is in use (ReconcileFolder).
	Stash string
	// Records is where the records outside INDEX_BASE are kept; "" for
	// none.
	Records string
	// RootMark names the main folder the plain index in INDEX_BASE is of
	// (indexed-root).
	RootMark string
	// Required: STUDIO_FOLDER_PERMISSIONS=required.
	Required bool
}

// ResolveIndex is the one place that says, at start, which index tree the
// main library uses and whether it follows its folders' permissions. It
// rests on the choice in INDEX_BASE and its record outside it, the mark in
// the tree the choice names, the place that tree is in, the main folder,
// and the sync state of the tree. On needs all to agree. Off needs no
// choice and no record of one, a choice that says off, or one for another
// library; with the launch asking for the permissions, only a choice that
// says off. Anything else is not known. Never on, it reads two files that
// are not there and writes nothing.
func ResolveIndex(p IndexPlaces) IndexInUse {
	out := IndexInUse{Tree: p.DefaultTree, Required: p.Required}
	notKnown := func(why string) IndexInUse {
		out.State, out.Why = IndexNotKnown, why
		return out
	}
	// The second record is never the state where it cannot be read: with
	// no choice, the default; with one, the choice decides. Either way it
	// is a line for the administrator.
	found := findRecord(p.Records, p.Root, p.IndexBase)
	rec, hasRec := found.own, found.ok
	if found.err != nil {
		out.RecordWhy = fmt.Sprintf("the record of the setting in %s cannot be read: %v", p.Records, found.err)
	}
	out.Elsewhere = found.others
	if len(found.others) > 0 {
		here := recordHere(p.Root, p.IndexBase)
		for _, r := range found.others {
			if r.OnlyItsDisk(here) {
				out.OnlyItsDisk = append(out.OnlyItsDisk, r)
			}
		}
	}
	b, err := os.ReadFile(indexAccessFile(p.IndexBase))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(indexAccessFile(p.IndexBase)); lerr == nil || errors.Is(lerr, fs.ErrNotExist) {
			// A choice that is there and cannot be read.
			return notKnown(fmt.Sprintf("%s cannot be read: %v", indexAccessFile(p.IndexBase), err))
		}
		// INDEX_BASE cannot be listed: whether there is a choice is not
		// known. Turning it on writes the record first, so with records
		// that were all read and none for this INDEX_BASE it was never on.
		// A record that cannot be read, is not one, or does not answer
		// says nothing of that: not known, never off.
		why := fmt.Sprintf("%s cannot be read, so whether this library's index follows its folders' permissions cannot be read there: %v", p.IndexBase, err)
		if hasRec {
			return notKnown(why + "; the record of the setting kept outside it says it was turned on")
		}
		if found.err != nil {
			return notKnown(why + "; and " + out.RecordWhy + ", so whether it was ever turned on is not known")
		}
		out.RecordWhy = why + "; there is no record that it was ever turned on, so it is off"
		err = fs.ErrNotExist
	}
	if err != nil {
		// No choice.
		if hasRec {
			// Its own record and no choice: not known, always. Turning it
			// off leaves a choice that says off.
			out.Lost, out.Record = true, rec
			return notKnown(fmt.Sprintf("the setting was on for this library, and %s no longer holds it", indexAccessFile(p.IndexBase)))
		}
		if p.Required {
			return notKnown("the launch asks that the library follow its folders' permissions, and this Studio has no setting for it yet")
		}
		return out
	}
	a, err := parseIndexAccess(p.IndexBase, b)
	if err != nil {
		return notKnown(err.Error())
	}
	out.Choice, out.Chosen = a, true
	same, err := SameRoot(a.Root, p.Root)
	switch {
	case err != nil:
		return notKnown(fmt.Sprintf("the main folder %s cannot be read: %v", p.Root, err))
	case !same:
		if a.On {
			_, gone := os.Lstat(a.Root)
			if a.KBRoot != "" && filepath.Clean(a.KBRoot) == filepath.Clean(p.Root) {
				out.MovedFrom = a.Root
				return notKnown(fmt.Sprintf("KB_ROOT (%s) leads to another folder than the one the setting was made for, %s", p.Root, a.Root))
			}
			if errors.Is(gone, fs.ErrNotExist) {
				out.MovedFrom = a.Root
				return notKnown(fmt.Sprintf("the folder the setting was made for, %s, is not there: the library may have moved", a.Root))
			}
		}
		out.Other = true
		if p.Required {
			return notKnown("the launch asks that the library follow its folders' permissions, and the setting is for another folder, " + a.Root)
		}
		return out
	case !a.On:
		return out
	}
	out.WriteRecord = !hasRec
	// Never the default place: a tree that does not agree is not known,
	// and nothing is built in its stead.
	out.Tree = a.Tree
	if why := placeWhy(a.Place, a.Tree); why != "" {
		_, perr := os.Lstat(a.Place)
		_, terr := os.Lstat(a.Tree)
		out.PlaceMissing = errors.Is(perr, fs.ErrNotExist) || errors.Is(terr, fs.ErrNotExist)
		return notKnown(why)
	}
	m, err := ReadIndexMark(a.Tree)
	if err != nil {
		return notKnown(fmt.Sprintf("the index at %s does not say it was built with the folders' permissions: %v", a.Tree, err))
	}
	if m.Permissions != MarkSource || m.Tree != a.Tree {
		return notKnown(fmt.Sprintf("the index at %s was not built as the one the setting names", a.Tree))
	}
	if same, err := SameRoot(m.Root, p.Root); err != nil || !same {
		return notKnown(fmt.Sprintf("the index at %s was built for another folder, %s", a.Tree, m.Root))
	}
	if _, err := os.Stat(filepath.Join(a.Tree, "db.db")); err != nil {
		return notKnown(fmt.Sprintf("the index at %s cannot be read: %v", a.Tree, err))
	}
	// Its sync state, where it is at this start: kept apart for a tree
	// just built, in INDEX_BASE, or put aside with this main folder.
	from, why := "", ""
	next := filepath.Join(p.IndexBase, "sync-next")
	stash := ""
	if p.Stash != "" {
		stash = StashOf(p.Stash, p.Root)
	}
	// The newest that agrees with the mark, wherever it is: an older one
	// in sync-next, left by a build no start put in use, does not hide a
	// newer one in INDEX_BASE, nor one that does not agree one that does.
	var newest int64 = -1
	for _, d := range []string{next, p.IndexBase, stash} {
		if d == "" {
			continue
		}
		if s, err := ReadIndexSeal(d); err == nil && s.Tree == a.Tree {
			need, w := sealNeed(d, a.Tree, m.Gen)
			switch {
			case w == "" && need > newest:
				from, why, newest = d, "", need
			case w != "" && from == "":
				from, why = d, w
			}
		}
	}
	if from == "" {
		why = sealWhy(p.IndexBase, a.Tree, m.Gen)
	}
	if why != "" {
		out.Rebuild = true
		return notKnown(fmt.Sprintf("the index at %s is not known to be in step with the library: %s. It is built again whole", a.Tree, why))
	}
	if from != p.IndexBase {
		out.SyncFrom = from
	}
	out.State = IndexOn
	return out
}

// placeWhy is why the place, and the tree in it, cannot be trusted to keep
// the tree as it was built; "" where they can: folders, not links, in which
// no other account can put something else.
func placeWhy(place, tree string) string {
	for _, p := range []string{place, tree} {
		st, err := os.Lstat(p)
		switch {
		case err != nil:
			return fmt.Sprintf("%s cannot be read: %v", p, err)
		case !st.IsDir():
			return fmt.Sprintf("%s is not a folder", p)
		}
	}
	if at, why := posixaccess.Loose(place); at != "" {
		return fmt.Sprintf("the index's place cannot be trusted: %s, %s", at, why)
	}
	return ""
}

// RemoveIndexAccess removes the choice, once nothing of it is left on disk:
// the Studio is then as one where it was never made.
func RemoveIndexAccess(indexBase string) error {
	if err := os.Remove(indexAccessFile(indexBase)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// SaveIndexAccess keeps the choice in indexBase, readable by the Studio's
// account alone.
func SaveIndexAccess(indexBase string, a IndexAccess) error {
	return saveJSON(indexAccessFile(indexBase), a)
}

// IndexGroups is what the text in an index that takes its source's
// permissions rests on besides files: who is in which group. Nothing about a
// file changes when that does, so no sync would see it. The record is there
// from the first such index on; without it, that is not known.
type IndexGroups struct {
	// In are the accounts that can read a file whose text is in the index
	// only by a group they are in, with those groups
	// (posixaccess.Mirror.Relied).
	In map[uint32][]uint32 `json:"in"`
	// Missed are those whose text would be there were they in one of these
	// groups: they left it, or the system did not know them just then.
	Missed map[uint32][]uint32 `json:"missed,omitempty"`
	// Unsure: the record was lost, and the text that may rest on it was not
	// read again yet.
	Unsure bool `json:"unsure,omitempty"`
}

func indexGroupsFile(indexBase string) string {
	return filepath.Join(indexBase, "index-access-groups.json")
}

// ReadIndexGroups is the record kept in indexBase; an error, fs.ErrNotExist
// among them, where there is none that can be read.
func ReadIndexGroups(indexBase string) (IndexGroups, error) {
	b, err := os.ReadFile(indexGroupsFile(indexBase))
	if err != nil {
		return IndexGroups{}, err
	}
	var g IndexGroups
	if err := json.Unmarshal(b, &g); err != nil {
		return IndexGroups{}, err
	}
	if g.In == nil {
		return IndexGroups{}, errors.New(indexGroupsFile(indexBase) + " holds no record of groups")
	}
	return g, nil
}

// RemoveIndexGroups removes the record, for an index built without the
// folders' permissions, which relies on no group.
func RemoveIndexGroups(indexBase string) error {
	if err := os.Remove(indexGroupsFile(indexBase)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SaveIndexGroups keeps g in indexBase, readable by the Studio's account
// alone.
func SaveIndexGroups(indexBase string, g IndexGroups) error {
	return saveJSON(indexGroupsFile(indexBase), g)
}

// syncWrites: saveJSON waits for the disk; only the tests that write
// thousands of these do not.
var syncWrites = true

// saveJSON puts v at file whole, or leaves what is there.
func saveJSON(file string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".index-access-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil && syncWrites {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}
