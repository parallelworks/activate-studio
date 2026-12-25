package config

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// SyncStateFiles are the files of a sync state, by their names in the
// folder that holds them (INDEX_BASE, sync-next, or a main folder's things
// put aside): what the next sync takes as already read.
var SyncStateFiles = []string{"sweep-state.json", "sweep-state-ctime.json", "sweep-state-ino.json", "index-depth.json"}

// IndexSealName is the seal's file beside a sync state.
const IndexSealName = "sync-seal.json"

// IndexSeal ties a sync state to the protected tree it is of: the tree, the
// number the tree's mark carried when it was written (IndexMark.Gen), a
// hash of each of the state's files, and the version that was in place
// before it (Prev). A protected tree is in use only where each of the
// state's files is as the seal or its Prev says, and the version that
// makes is no newer than the tree's mark: a state newer than the tree,
// missing, or changed by anything but a sync of that tree, would have the
// next sync skip what changed. A state older than the tree only has the
// next sync read again what changed since.
type IndexSeal struct {
	Tree  string            `json:"tree"`
	Gen   int64             `json:"gen"`
	Files map[string]string `json:"files"`
	// Prev is the version in place when this one was written: a stop
	// before all of this one's files are in place leaves some of it.
	Prev *SealedVersion `json:"prev,omitempty"`
}

// SealedVersion is a sync state as a seal names it: the mark's number it
// goes with, and its files' hashes.
type SealedVersion struct {
	Gen   int64             `json:"gen"`
	Files map[string]string `json:"files"`
}

// syncStateSums are the hashes of the state's files in dir, "" for one
// that is not there.
func syncStateSums(dir string) (map[string]string, error) {
	out := map[string]string{}
	for _, name := range SyncStateFiles {
		f, err := os.Open(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			out[name] = ""
			continue
		}
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return nil, err
		}
		out[name] = hex.EncodeToString(h.Sum(nil))
	}
	return out, nil
}

// accepts is the mark's number the state with the hashes sums needs, each
// of its files as the seal or its Prev says; false where one is neither,
// or not there. A file the same in both is taken as the seal's own, the
// newer: it may stand for what the tree had at the seal's number and not
// before (an account that left a group, with no file changed).
func (s IndexSeal) accepts(sums map[string]string) (int64, bool) {
	var need int64
	for _, name := range SyncStateFiles {
		have := sums[name]
		switch {
		case have == "":
			// What a sync takes for a state not there is "all read now".
			return 0, false
		case s.Files[name] == have:
			need = max(need, s.Gen)
		case s.Prev != nil && s.Prev.Files[name] == have:
			need = max(need, s.Prev.Gen)
		default:
			return 0, false
		}
	}
	return need, true
}

// SealSyncState seals the sync state now in dir as that of tree at gen,
// with nothing before it: for a state written whole where nothing reads
// it until the seal is there (a tree built apart).
func SealSyncState(dir, tree string, gen int64) error {
	sums, err := syncStateSums(dir)
	if err != nil {
		return err
	}
	return saveJSON(filepath.Join(dir, IndexSealName), IndexSeal{Tree: tree, Gen: gen, Files: sums})
}

// WriteSealedSyncState puts files, by their names in SyncStateFiles, in
// dir as the sync state of tree at gen, with mode: each written apart and
// flushed, then the seal naming them and the version in place now, then
// each put in place, and the folder flushed. The tree's mark must carry
// gen, or a later number, before: a stop anywhere leaves files the seal
// names, of a version no newer than the tree, and so no whole build.
func WriteSealedSyncState(dir, tree string, gen int64, files map[string][]byte, mode fs.FileMode) error {
	if err := os.MkdirAll(dir, posixaccess.OwnDir(0o755)); err != nil {
		return err
	}
	now, err := syncStateSums(dir)
	if err != nil {
		return err
	}
	var prev *SealedVersion
	if s, err := ReadIndexSeal(dir); err == nil && s.Tree == tree {
		if g, ok := s.accepts(now); ok {
			prev = &SealedVersion{Gen: g, Files: now}
		}
	}
	next := maps.Clone(now)
	tmps := map[string]string{}
	defer func() {
		for _, t := range tmps {
			os.Remove(t)
		}
	}()
	for _, name := range SyncStateFiles {
		b, ok := files[name]
		if !ok {
			continue
		}
		t, err := writeApart(dir, name, b, mode)
		if err != nil {
			return err
		}
		tmps[name] = t
		sum := sha256.Sum256(b)
		next[name] = hex.EncodeToString(sum[:])
		if err := sealStep("apart " + name); err != nil {
			return err
		}
	}
	if err := saveJSON(filepath.Join(dir, IndexSealName), IndexSeal{Tree: tree, Gen: gen, Files: next, Prev: prev}); err != nil {
		return err
	}
	for _, name := range SyncStateFiles {
		t, ok := tmps[name]
		if !ok {
			continue
		}
		if err := sealStep("seal"); err != nil {
			return err
		}
		if err := os.Rename(t, filepath.Join(dir, name)); err != nil {
			return err
		}
		delete(tmps, name)
	}
	return syncDir(dir)
}

// sealStep is called between the steps of WriteSealedSyncState; a test
// stops the write there with an error.
var sealStep = func(string) error { return nil }

// writeApart writes b beside name in dir, flushed, and is its file.
func writeApart(dir, name string, b []byte, mode fs.FileMode) (string, error) {
	f, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return "", err
	}
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(b)
	}
	if err == nil && syncWrites {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// syncDir flushes the folder dir's entries.
func syncDir(dir string) error {
	if !syncWrites {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// ReadIndexSeal is the seal in dir.
func ReadIndexSeal(dir string) (IndexSeal, error) {
	var s IndexSeal
	b, err := os.ReadFile(filepath.Join(dir, IndexSealName))
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	return s, err
}

// sealWhy is why the sync state in dir is not one of tree no newer than
// the tree's mark, at gen, says; "" where it is.
func sealWhy(dir, tree string, gen int64) string {
	_, why := sealNeed(dir, tree, gen)
	return why
}

// sealNeed is sealWhy, and the mark's number the state in dir is of.
func sealNeed(dir, tree string, gen int64) (int64, string) {
	s, err := ReadIndexSeal(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, "its sync state is not there"
	case err != nil:
		return 0, "its sync state's seal cannot be read: " + err.Error()
	case s.Tree != tree:
		return 0, "its sync state is of another index"
	}
	sums, err := syncStateSums(dir)
	if err != nil {
		return 0, "its sync state cannot be read: " + err.Error()
	}
	need, ok := s.accepts(sums)
	switch {
	case !ok:
		return 0, "its sync state was changed by something other than its syncs, or is not all there"
	case need > gen:
		return need, "its sync state is newer than the index"
	}
	return need, ""
}

// NextGen is the number for the next seal and mark after had: never the
// same as one before, and so never that of an older copy of the tree.
func NextGen(had int64) int64 {
	return max(time.Now().UnixNano(), had+1)
}

// StashOf is where ReconcileFolder puts aside what goes with the main
// folder root while another one is in use.
func StashOf(stash, root string) string {
	abs, _ := filepath.Abs(root)
	h := sha1.Sum([]byte(abs))
	return filepath.Join(stash, hex.EncodeToString(h[:])[:16])
}

// IndexRecord is kept outside INDEX_BASE, in the Studio's account's config
// folder, while the main folder's index follows its folders' permissions:
// so that the choice lost with INDEX_BASE is not taken as off. A record is
// this Studio's own only where three things agree (isOwn): INDEX_BASE's
// path with its links followed, the disk INDEX_BASE is on, and the main
// folder as it was. Any other is another's, which decides nothing here and
// is never removed.
type IndexRecord struct {
	// Root is the main folder as the file system knows it, KBRoot as
	// KB_ROOT is written.
	Root   string `json:"root"`
	KBRoot string `json:"kbRoot"`
	// IndexBase is the INDEX_BASE whose choice it stands for, as given,
	// IndexBaseReal with its links followed, and IndexBaseDisk the disk it
	// is on. Tree is the protected tree.
	IndexBase     string `json:"indexBase"`
	IndexBaseReal string `json:"indexBaseReal,omitempty"`
	IndexBaseDisk DiskID `json:"indexBaseDisk"`
	Tree          string `json:"tree,omitempty"`
	// Ino and Born (its birth time, 0 where its file system keeps none)
	// are the main folder's, on the disk RootDisk, which a rename keeps: a
	// library renamed is still found, and a folder made later with the
	// inode of one removed is not taken for it.
	// As strings: a tool that reads JSON numbers as doubles (jq, a
	// script) would round a creation time in nanoseconds, or a 64-bit
	// inode, and the record would no longer be this Studio's.
	Ino      uint64 `json:"ino,omitempty,string"`
	Born     int64  `json:"born,omitempty,string"`
	RootDisk DiskID `json:"rootDisk"`
	// Host is the host that wrote it, for the page's words alone: it
	// decides nothing.
	Host string `json:"host,omitempty"`
}

// recordHere is what a record of this Studio's, for the main folder root
// and indexBase, says of them now.
func recordHere(root, indexBase string) IndexRecord {
	r := IndexRecord{Root: RootOf(root), KBRoot: root, IndexBase: indexBase, IndexBaseReal: realPath(indexBase)}
	if r.IndexBaseReal != "" {
		r.IndexBaseDisk = DiskOf(r.IndexBaseReal)
	}
	if ino, born, ok := mainID(root); ok {
		r.Ino, r.Born, r.RootDisk = ino, born, DiskOf(root)
	}
	return r
}

// mainID names the main folder in a record made here: its inode and
// creation time. Tests stand in for it.
var mainID = folderID

// identified is why a record made here could not be told from another
// Studio's; "" where it can.
func (r IndexRecord) identified() string {
	switch {
	case r.IndexBaseReal == "":
		return "INDEX_BASE's path cannot be read"
	case !r.IndexBaseDisk.Known():
		return "the disk INDEX_BASE is on cannot be named"
	case r.Ino == 0 || !r.RootDisk.Known():
		return "the main folder, or the disk it is on, cannot be named"
	}
	return ""
}

// isOwn is whether r is the record of the Studio here (recordHere): its
// INDEX_BASE's path with links followed, the disk INDEX_BASE is on, and
// the main folder (its inode and birth time, on the same disk) all agree.
// Where one cannot be named it is not: another's, and the default wins.
func (r IndexRecord) isOwn(here IndexRecord) bool {
	if r.IndexBaseReal == "" || r.IndexBaseReal != here.IndexBaseReal {
		return false
	}
	if same, known := SameDisk(r.IndexBaseDisk, here.IndexBaseDisk); !same || !known {
		return false
	}
	return r.sameMain(here)
}

// OnlyItsDisk is whether r is of this INDEX_BASE's path and this main
// folder, and of another disk at that path, or one that cannot be told:
// as where the Studio starts before INDEX_BASE's disk is mounted, or with
// another disk there. That cannot be told from a second Studio at the
// path, so it is another's, but the card says so first. The main folder
// is compared without its disk's machine id: a machine or container made
// again has another, and a library on its own disks is the same library.
// That is for the card's words alone; whose record it is (isOwn) still
// counts the id.
func (r IndexRecord) OnlyItsDisk(here IndexRecord) bool {
	r.RootDisk.Machine, here.RootDisk.Machine = "", ""
	if r.IndexBaseReal == "" || r.IndexBaseReal != here.IndexBaseReal || !r.sameMain(here) {
		return false
	}
	same, known := SameDisk(r.IndexBaseDisk, here.IndexBaseDisk)
	return !same || !known
}

// sameMain is whether r and here are of one main folder, as it was: its
// disk, its inode, and its creation time (or, with none on either side,
// its path).
func (r IndexRecord) sameMain(here IndexRecord) bool {
	if same, known := SameDisk(r.RootDisk, here.RootDisk); !same || !known {
		return false
	}
	if r.Ino == 0 || r.Ino != here.Ino {
		return false
	}
	if r.Born != 0 || here.Born != 0 {
		return r.Born == here.Born
	}
	// No birth time on either side: the same inode at the same path.
	same, err := SameRoot(r.Root, here.Root)
	return err == nil && same
}

// ofLibrary is whether r is of the library here at all, own or another's:
// the folder it leads to, the same KB_ROOT, or the same folder renamed.
func (r IndexRecord) ofLibrary(here IndexRecord) bool {
	if same, err := SameRoot(r.Root, here.Root); err == nil && same {
		return true
	}
	if r.KBRoot == here.KBRoot {
		return true
	}
	same, known := SameDisk(r.RootDisk, here.RootDisk)
	return same && known && r.Ino != 0 && r.Ino == here.Ino && r.Born != 0 && r.Born == here.Born
}

// RecordsDir is where the records are kept, in the config folder dir.
func RecordsDir(dir string) string {
	if !filepath.IsAbs(dir) {
		// None: never a folder found from wherever the server started.
		return ""
	}
	return filepath.Join(dir, "activate-studio", "index-access")
}

// recordFile is the file of the record r, named by all that makes it this
// Studio's: another Studio's record of the same paths is another file.
func recordFile(records string, r IndexRecord) string {
	h := sha1.Sum([]byte(strings.Join([]string{r.IndexBaseReal, r.IndexBaseDisk.key(), fmt.Sprint(r.Ino, r.Born), r.RootDisk.key()}, "\x00")))
	return filepath.Join(records, hex.EncodeToString(h[:])[:16]+".json")
}

// hostName is this host's name, for the page's words.
var hostName = func() string {
	h, _ := os.Hostname()
	return h
}

// RecordWait bounds each read or write of the records: a home on a file
// server that does not answer holds nothing up longer, and no answer is
// taken as no record.
var RecordWait = 2 * time.Second

// errNoAnswer is a read or write of the records that did not end in
// RecordWait.
var errNoAnswer = errors.New("no answer")

// Bounded runs fn, and gives up waiting for it after RecordWait. late,
// if not nil, is called with fn's error once it ends after that.
func Bounded(fn func() error, late func(error)) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(RecordWait):
		if late != nil {
			go func() { late(<-done) }()
		}
		return fmt.Errorf("%w in %s", errNoAnswer, RecordWait)
	}
}

// WriteIndexRecord keeps the record for r.Root and r.IndexBase in records,
// whole or not at all, readable by the Studio's account alone: as this
// Studio's own, with what names it here. Refused where that cannot be
// named, since it could not be told from another Studio's.
func WriteIndexRecord(records string, r IndexRecord) error {
	if records == "" {
		return errors.New("there is no config folder to keep the record of the setting in")
	}
	here := recordHere(r.KBRoot, r.IndexBase)
	if why := here.identified(); why != "" {
		return fmt.Errorf("%s, so a record of the setting could not be told from another Studio's", why)
	}
	here.Tree, here.Host = r.Tree, hostName()
	if err := os.MkdirAll(records, 0o700); err != nil {
		return err
	}
	return saveJSON(recordFile(records, here), here)
}

// RemoveIndexRecord removes this Studio's own record for root and
// indexBase, after the choice it stands for. Another's is never removed.
func RemoveIndexRecord(records, root, indexBase string) error {
	if records == "" {
		return nil
	}
	// Only what is read and found to be this Studio's own: never a file
	// by its name alone.
	for range 16 {
		found := findRecordFile(records, root, indexBase)
		if !found.ok {
			return found.err
		}
		if err := os.Remove(found.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// recordsFound is what the records say of a main folder: the record of
// its INDEX_BASE, if any (own, in file), and those of other INDEX_BASEs,
// which never decide anything here.
type recordsFound struct {
	own    IndexRecord
	file   string
	ok     bool
	others []IndexRecord
	err    error
}

// findRecord is findRecordFile, bounded by RecordWait.
func findRecord(records, root, indexBase string) recordsFound {
	var found recordsFound
	err := Bounded(func() error {
		found = findRecordFile(records, root, indexBase)
		return nil
	}, nil)
	if err != nil {
		return recordsFound{err: err}
	}
	return found
}

// findRecordFile reads the records of the library at root: this
// Studio's own (isOwn), and others' of the same library. A folder of
// records that is not there is none, in one read, and so is a record
// removed between the listing and its read; a record that cannot be read,
// or is not a record, is passed over, and said.
func findRecordFile(records, root, indexBase string) recordsFound {
	var out recordsFound
	if records == "" {
		return out
	}
	entries, err := os.ReadDir(records)
	if errors.Is(err, fs.ErrNotExist) {
		return out
	}
	if err != nil {
		out.err = err
		return out
	}
	here := recordHere(root, indexBase)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		file := filepath.Join(records, e.Name())
		b, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			// Removed since the folder was listed, as another Studio of
			// the account removes its own record: none.
			continue
		}
		if err != nil {
			if out.err == nil {
				out.err = err
			}
			continue
		}
		var r IndexRecord
		if err := json.Unmarshal(b, &r); err != nil {
			// Not a record: whose it is cannot be read.
			if out.err == nil {
				out.err = fmt.Errorf("%s: %w", file, err)
			}
			continue
		}
		if r.Root == "" || !r.ofLibrary(here) {
			continue
		}
		if !r.isOwn(here) {
			out.others = append(out.others, r)
			continue
		}
		if !out.ok {
			out.own, out.file, out.ok = r, file, true
		}
	}
	return out
}

// ReadIndexRecord is the record of root for indexBase, for the page and
// the start, bounded by RecordWait.
func ReadIndexRecord(records, root, indexBase string) (IndexRecord, bool, error) {
	found := findRecord(records, root, indexBase)
	return found.own, found.ok, found.err
}

// RecordsWritable is an error where a record cannot be written in records,
// which is left as it was.
func RecordsWritable(records string) error {
	if records == "" {
		return errors.New("there is no config folder")
	}
	if err := os.MkdirAll(records, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(records, ".probe-*")
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(f.Name())
}

// markAgain is how long TreeBehind waits to read a mark again.
var markAgain = 200 * time.Millisecond

// TreeBehind is why tree is older than the sync state sealed for it in
// dir, as when it was put back from an older copy while the Studio runs:
// no state may be written over it, since the next would be taken for the
// tree's. A tree without its mark (a copy that left it out) is not known
// either; one whose mark cannot be read for another reason is read again a
// moment later, then the same. "" where it is not behind, or where the
// seal cannot be read (a start decides).
func TreeBehind(dir, tree string) string {
	m, err := ReadIndexMark(tree)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		time.Sleep(markAgain)
		m, err = ReadIndexMark(tree)
	}
	if err != nil {
		return fmt.Sprintf("the index at %s does not carry its mark now (%v): it was replaced while the Studio ran, as by a copy that left the mark out", tree, err)
	}
	s, err := ReadIndexSeal(dir)
	if err != nil || s.Tree != tree {
		return ""
	}
	if s.Gen > m.Gen {
		return fmt.Sprintf("the index at %s is older than the record of what the syncs saw (number %d, the index's %d): it was put back from an older copy", tree, s.Gen, m.Gen)
	}
	// What else a start asks of the state (all of it there, each file the
	// seal's) is not asked here: the state a running Studio writes is the
	// one it holds, not the one on disk.
	return ""
}
