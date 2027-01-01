// Package state is stateFormat.ts: the format of the Studio's own state,
// and the snapshots the updater takes of it before any change of version
// (docs/UPDATES.md, "State"). Files on disk are Node's, byte for byte in
// layout, so Node and Go read each other's markers and snapshots.
//
// The state is what a newer version might migrate: settings,
// conversations, the credential vault, the library list and labels,
// per-user data, tasks, the fleet, extensions, branding, and the
// launcher's studio.env. INDEX_BASE/state-format.json says which format
// the state is in. A version reads the formats up to its own Format; one
// that finds a newer format puts back the newest snapshot in a format it
// reads, keeping what it replaces as a snapshot too.
//
// The updates track uses TakeSnapshot, ListSnapshots and RestoreSnapshot.
package state

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
)

// Format is the state format this version writes and reads. Raise it only
// with a migration, and only after a snapshot (docs/UPDATES.md).
//
// No version has raised it yet, so no version has put a snapshot back. The
// first that does will put back snapshots taken by versions from before
// Snapshot.NotCopied, which skipped a file they could not copy and did not
// say so: a file there now and not in such a snapshot cannot be told from
// one made since, and putting it back removes it (RestoreSnapshot keeps
// the snapshot it takes first out of pruning then, and logs it). Whoever
// raises Format has to decide that case.
const Format = 1

// MarkerName is the marker's file name in INDEX_BASE.
const MarkerName = "state-format.json"

// keep is how many snapshots are kept besides the newest of each format.
const keep = 3

// Directories of INDEX_BASE that are state, copied whole.
var stateDirs = map[string]bool{"users": true, "tasks": true, "fleet": true, "extensions": true, "branding": true, "ssh": true}

// Top-level files of INDEX_BASE that are caches, locks or logs.
var skipFiles = map[string]bool{".studio-instance": true, "embed-cache.db": true, "embed-cache.db-wal": true, "embed-cache.db-shm": true, "semantic-map.json": true, "runs.jsonl": true}

// Below users/<id>/ the semantic maps are caches and the indexes of the
// person's bucket libraries are made again by a listing (their list,
// buckets.json, is state), and below tasks/<id>/ the
// agents' workspaces (work/) are scratch, not state (docs/UPDATES.md).
// Index history (INDEX_BASE/history) is not a state directory at all.
var skipBelow = map[string]map[string]bool{"users": {"maps": true, "buckets": true}, "tasks": {"work": true}}

// topOf is the first element of a relative path.
func topOf(rel string) string {
	if i := strings.IndexByte(rel, filepath.Separator); i >= 0 {
		return rel[:i]
	}
	return rel
}

const configName = "@config/studio.env"

// Marker is state-format.json.
type Marker struct {
	Format    int    `json:"format"`
	WrittenBy string `json:"writtenBy,omitempty"`
	At        string `json:"at,omitempty"`
}

// Snapshot is a snapshot's snapshot.json.
type Snapshot struct {
	ID string `json:"id"`
	// The version running when it was taken, and the one it was taken for.
	From   string  `json:"from"`
	To     *string `json:"to"`
	Reason string  `json:"reason"`
	// Format is the state format of what it holds.
	Format int      `json:"format"`
	At     string   `json:"at"`
	Files  []string `json:"files"`
	// NotCopied is what the snapshot does not hold because it could not be
	// read when it was taken: files, and folders as "<folder>/" ("./" for
	// the whole state). A restore leaves each as it is then. This version
	// always writes it, empty or not; nil is a snapshot an earlier version
	// took, which did not say what it could not copy. Earlier versions
	// ignore it.
	NotCopied []string `json:"notCopied"`
	// Kept says why pruning keeps the snapshot; "" is pruned as usual.
	Kept string `json:"kept,omitempty"`
}

// Dir is one state: the index base it lives in. Its methods are the
// functions of stateFormat.ts with INDEX_BASE as base.
type Dir struct {
	Base string
	// Getenv reads STUDIO_DATA_DIR and STUDIO_CONFIG_FILE; nil is os.Getenv.
	Getenv func(string) string
	// Now is time.Now; tests replace it.
	Now func() time.Time
	// Log says what a snapshot could not copy; nil says nothing.
	Log func(string)
}

func (d Dir) log(m string) {
	if d.Log != nil {
		d.Log(m)
	}
}

func (d Dir) env(k string) string {
	if d.Getenv != nil {
		return d.Getenv(k)
	}
	return os.Getenv(k)
}

func (d Dir) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// ISO is Date.prototype.toISOString.
func ISO(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func (d Dir) dataDir() string {
	if v := d.env("STUDIO_DATA_DIR"); v != "" {
		return v
	}
	if v := d.env("STUDIO_CONFIG_FILE"); v != "" {
		return filepath.Dir(v)
	}
	return ""
}

// SnapshotsDir is where snapshots are kept: the data folder's
// updates/state-snapshots, else INDEX_BASE's.
func (d Dir) SnapshotsDir() string {
	if dd := d.dataDir(); dd != "" {
		return filepath.Join(dd, "updates", "state-snapshots")
	}
	return filepath.Join(d.Base, "updates", "state-snapshots")
}

// configFile is the launcher's settings file, which is state too.
func (d Dir) configFile() string {
	if v := d.env("STUDIO_CONFIG_FILE"); v != "" {
		return v
	}
	if v := d.env("STUDIO_DATA_DIR"); v != "" {
		return filepath.Join(v, "studio.env")
	}
	return ""
}

// StateFormat is the format the state is in: the marker's, or 1 for state
// from before markers.
func (d Dir) StateFormat() int {
	b, err := os.ReadFile(filepath.Join(d.Base, MarkerName))
	if err != nil {
		return 1
	}
	var m struct {
		Format json.RawMessage `json:"format"`
	}
	if json.Unmarshal(b, &m) != nil || len(m.Format) == 0 || m.Format[0] == '"' {
		return 1
	}
	n, err := json.Number(m.Format).Int64()
	if err != nil || n < 1 || n > 1<<53-1 {
		return 1
	}
	return int(n)
}

// WriteMarker writes the marker for format, written by version.
func (d Dir) WriteMarker(format int, version string) error {
	if err := os.MkdirAll(d.Base, 0o755); err != nil {
		return err
	}
	file := filepath.Join(d.Base, MarkerName)
	b, _ := json.MarshalIndent(Marker{Format: format, WrittenBy: version, At: ISO(d.now())}, "", " ")
	return writeRename(file, append(b, '\n'), 0o644)
}

func writeRename(file string, b []byte, mode os.FileMode) error {
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func isFile(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

// Files is every file of the state, relative to INDEX_BASE, the
// launcher's file as @config/studio.env, sorted.
func (d Dir) Files() []string {
	out, _ := d.listing()
	return out
}

// listing is Files, and the folders of the state that could not be read,
// as "<folder>/" ("./" for INDEX_BASE itself): what is in them is not
// known.
func (d Dir) listing() (out, unread []string) {
	readDir := func(rel string) []os.DirEntry {
		entries, err := os.ReadDir(filepath.Join(d.Base, rel))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			if rel == "" {
				unread = append(unread, "./")
			} else {
				unread = append(unread, rel+string(filepath.Separator))
			}
		}
		return entries
	}
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		entries := readDir(rel)
		for _, e := range entries {
			r := filepath.Join(rel, e.Name())
			switch {
			case e.Type().IsRegular():
				out = append(out, r)
			case e.IsDir() && !(depth == 1 && skipBelow[topOf(rel)][e.Name()]):
				walk(r, depth+1)
			}
		}
	}
	for _, e := range readDir("") {
		switch {
		case e.Type().IsRegular() && !skipFiles[e.Name()] && !strings.HasSuffix(e.Name(), ".tmp"):
			out = append(out, e.Name())
		case e.IsDir() && stateDirs[e.Name()]:
			walk(e.Name(), 0)
		case e.IsDir() && e.Name() == "libraries":
			// A built library's own files (labels and settings), not its index.
			for _, lib := range readDir("libraries") {
				if !lib.IsDir() {
					continue
				}
				for _, f := range readDir(filepath.Join("libraries", lib.Name())) {
					if f.Type().IsRegular() && strings.HasSuffix(f.Name(), ".json") {
						out = append(out, filepath.Join("libraries", lib.Name(), f.Name()))
					}
				}
			}
		}
	}
	if cfg := d.configFile(); cfg != "" && isFile(cfg) {
		out = append(out, configName)
	}
	sort.Strings(out)
	sort.Strings(unread)
	return out, unread
}

func (d Dir) sourceOf(rel string) string {
	if rel == configName {
		return d.configFile()
	}
	return filepath.Join(d.Base, rel)
}

// sourceErr is a copy that failed on its reading side: the file to copy
// could not be opened or read. Any other failure is the writing side's.
type sourceErr struct{ err error }

func (e sourceErr) Error() string { return e.err.Error() }
func (e sourceErr) Unwrap() error { return e.err }

// openSource opens what a copy reads; tests replace it to fail half way.
var openSource = func(name string) (interface {
	io.ReadCloser
	Stat() (fs.FileInfo, error)
}, error) {
	return os.Open(name)
}

// createFile opens a copy's target; tests replace it to fail as a full or
// failing disk does.
var createFile = func(name string, perm os.FileMode) (io.WriteCloser, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
}

func copyFile(from, to string) error {
	in, err := openSource(from)
	if err != nil {
		return sourceErr{err}
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return sourceErr{err}
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	out, err := createFile(to, st.Mode().Perm())
	if err != nil {
		return err
	}
	// A copy that fails leaves no part of itself.
	failed := func(err error) error {
		out.Close()
		os.Remove(to)
		return err
	}
	buf := make([]byte, 64<<10)
	for {
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return failed(werr)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return failed(sourceErr{rerr})
		}
	}
	if err := out.Close(); err != nil {
		os.Remove(to)
		return err
	}
	return nil
}

// why is an error's reason without the path it names.
func why(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

const base36 = "0123456789abcdefghijklmnopqrstuvwxyz"

func rand36(n int) string {
	b := make([]byte, n)
	for i := range b {
		v, _ := rand.Int(rand.Reader, big.NewInt(36))
		b[i] = base36[v.Int64()]
	}
	return string(b)
}

// SnapshotOpts is takeSnapshot's options.
type SnapshotOpts struct {
	From   string
	To     *string
	Reason string
	// Keep is a snapshot pruning must keep besides the usual ones.
	Keep string
	// Kept, where set, keeps the new snapshot out of pruning, and says why.
	Kept string
}

// TakeSnapshot copies the state into a new snapshot and prunes old ones.
// A file that cannot be written into the snapshot (a full, read-only or
// failing disk) fails it, and nothing of it is left. A file or folder of
// the state that cannot be read does not: the snapshot lists it as not
// copied (NotCopied), the log says so, and a restore leaves it as it is.
func (d Dir) TakeSnapshot(o SnapshotOpts) (Snapshot, error) {
	root := d.SnapshotsDir()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return Snapshot{}, fmt.Errorf("the folder for snapshots, %s, could not be made: %s", root, why(err))
	}
	at := ISO(d.now())
	id := fmt.Sprintf("%s-%d-%s", strings.NewReplacer(":", "-", ".", "-").Replace(at), os.Getpid(), rand36(4))
	dir := filepath.Join(root, id)
	work := dir + ".part"
	fail := func(err error) (Snapshot, error) {
		os.RemoveAll(work)
		return Snapshot{}, err
	}
	if err := os.MkdirAll(filepath.Join(work, "files"), 0o700); err != nil {
		return fail(fmt.Errorf("a snapshot could not be made in %s: %s", root, why(err)))
	}
	listed, notCopied := d.listing()
	if notCopied == nil {
		notCopied = []string{}
	}
	files := []string{}
	var unread []string
	for _, rel := range listed {
		err := copyFile(d.sourceOf(rel), filepath.Join(work, "files", rel))
		var se sourceErr
		switch {
		case err == nil:
			files = append(files, rel)
		case errors.As(err, &se) && errors.Is(err, fs.ErrNotExist):
			// Gone since it was listed: not state any more.
		case errors.As(err, &se):
			notCopied = append(notCopied, rel)
			unread = append(unread, fmt.Sprintf("%s (%s)", rel, why(err)))
		default:
			return fail(fmt.Errorf("%s could not be copied into a snapshot in %s: %s", rel, root, why(err)))
		}
	}
	sort.Strings(notCopied)
	for _, f := range notCopied {
		if strings.HasSuffix(f, string(filepath.Separator)) {
			unread = append(unread, f+" (it could not be listed)")
		}
	}
	snap := Snapshot{ID: id, From: o.From, To: o.To, Reason: o.Reason, Format: d.StateFormat(), At: at, Files: files, NotCopied: notCopied, Kept: o.Kept}
	b, _ := json.MarshalIndent(snap, "", " ")
	if err := os.WriteFile(filepath.Join(work, "snapshot.json"), append(b, '\n'), 0o600); err != nil {
		return fail(fmt.Errorf("a snapshot could not be written in %s: %s", root, why(err)))
	}
	if err := os.Rename(work, dir); err != nil {
		return fail(fmt.Errorf("a snapshot could not be put in place in %s: %s", root, why(err)))
	}
	if len(unread) > 0 {
		d.log(fmt.Sprintf("state: the snapshot %s does not hold what could not be read, which putting it back leaves as it is: %s", id, strings.Join(unread, ", ")))
	}
	d.prune(o.Keep)
	return snap, nil
}

// held is whether rel is one of what a snapshot lists as not copied, or in
// a folder it lists so.
func held(notCopied []string, rel string) bool {
	for _, f := range notCopied {
		if f == rel || f == "./" || (strings.HasSuffix(f, string(filepath.Separator)) && strings.HasPrefix(rel, f)) {
			return true
		}
	}
	return false
}

// ListSnapshots is every snapshot, newest first.
func (d Dir) ListSnapshots() []Snapshot {
	root := d.SnapshotsDir()
	names, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Snapshot
	for _, n := range names {
		if strings.HasSuffix(n.Name(), ".part") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, n.Name(), "snapshot.json"))
		if err != nil {
			continue
		}
		var raw struct {
			ID     string          `json:"id"`
			Files  json.RawMessage `json:"files"`
			Format json.RawMessage `json:"format"`
		}
		var s Snapshot
		if json.Unmarshal(b, &raw) != nil || raw.ID != n.Name() || !isArray(raw.Files) || !safeInt(raw.Format) || json.Unmarshal(b, &s) != nil {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

func isArray(b json.RawMessage) bool {
	b = bytes.TrimSpace(b)
	return len(b) > 0 && b[0] == '['
}

func safeInt(raw json.RawMessage) bool {
	if len(raw) == 0 || raw[0] == '"' {
		return false
	}
	v, err := json.Number(raw).Int64()
	return err == nil && v >= -(1<<53-1) && v <= 1<<53-1
}

// CompatibleSnapshot is the newest snapshot a version reading formats up
// to format can use, or nil.
func (d Dir) CompatibleSnapshot(format int) *Snapshot {
	for _, s := range d.ListSnapshots() {
		if s.Format <= format {
			s := s
			return &s
		}
	}
	return nil
}

// prune keeps the newest few, and the newest of each format, so the
// snapshot taken before a first move to a newer format survives later
// updates.
func (d Dir) prune(also string) {
	all := d.ListSnapshots()
	kept := map[string]bool{}
	for i, s := range all {
		if i < keep {
			kept[s.ID] = true
		}
	}
	if also != "" {
		kept[also] = true
	}
	formats := map[int]bool{}
	for _, s := range all {
		if !formats[s.Format] {
			formats[s.Format] = true
			kept[s.ID] = true
		}
	}
	for _, s := range all {
		if !kept[s.ID] && s.Kept == "" {
			os.RemoveAll(filepath.Join(d.SnapshotsDir(), s.ID))
		}
	}
}

// keptAsNow are files a restore leaves as they are now, there or not: the
// setting of the shared library's index, which names a tree the snapshot
// does not hold. Put back, it would say on for a tree turned off since, or
// off for one in use.
var keptAsNow = map[string]bool{"index-access.json": true, "index-access-groups.json": true}

// RestoreSnapshot puts a snapshot's state back: what is there now is kept
// as a snapshot first, then the state's files are replaced by the
// snapshot's, and the marker says the snapshot's format. The update policy
// (settings.json's updates) and the index's setting (keptAsNow) stay as
// they are now.
func (d Dir) RestoreSnapshot(id, running string) (Snapshot, error) {
	var snap *Snapshot
	for _, s := range d.ListSnapshots() {
		if s.ID == id {
			s := s
			snap = &s
			break
		}
	}
	if snap == nil {
		return Snapshot{}, fmt.Errorf("no state snapshot %s", id)
	}
	in := map[string]bool{}
	for _, f := range snap.Files {
		in[f] = true
	}
	// A snapshot an earlier version took does not say what it could not
	// copy, so a file there now that it does not hold may be one it missed
	// as well as one made since; it is removed, as always. The snapshot
	// taken first holds it, and is kept out of pruning then (Format).
	kept := ""
	if snap.NotCopied == nil && slices.ContainsFunc(d.Files(), func(rel string) bool { return !in[rel] && !keptAsNow[rel] }) {
		kept = "it holds files that putting back the snapshot of " + snap.At + ", taken by an earlier version, removed"
	}
	r := running
	safety, err := d.TakeSnapshot(SnapshotOpts{From: running, To: &r, Reason: "replaced by the snapshot of " + snap.At, Keep: snap.ID, Kept: kept})
	if err != nil {
		return Snapshot{}, err
	}
	copied := map[string]bool{}
	for _, f := range safety.Files {
		copied[f] = true
	}
	// What is there now and the safety snapshot does not hold is left as
	// it is: removed or replaced, it would be lost.
	unsaved := func(rel string) bool {
		if held(safety.NotCopied, rel) {
			return true
		}
		_, err := os.Lstat(d.sourceOf(rel))
		return !copied[rel] && !errors.Is(err, fs.ErrNotExist)
	}
	src := filepath.Join(d.SnapshotsDir(), id, "files")
	settingsFile := filepath.Join(d.Base, "settings.json")
	var updates json.RawMessage
	if b, err := os.ReadFile(settingsFile); err == nil {
		if obj, err := jsonobj.Parse(b); err == nil {
			updates = obj.Get("updates")
		}
	}
	// Every file is copied beside its place first, so that a copy that
	// fails leaves the state as it was; only then are they renamed in, and
	// what the snapshot does not hold removed.
	type put struct{ tmp, dest string }
	var puts []put
	var made, left, removed []string
	undo := func() {
		for _, p := range puts {
			os.Remove(p.tmp)
		}
		for i := len(made) - 1; i >= 0; i-- {
			os.Remove(made[i])
		}
	}
	for _, rel := range snap.Files {
		dest := d.sourceOf(rel)
		if dest == "" || keptAsNow[rel] {
			continue
		}
		if unsaved(rel) {
			left = append(left, rel)
			continue
		}
		made = append(made, missingDirs(filepath.Dir(dest))...)
		tmp := fmt.Sprintf("%s.%d.restore", dest, os.Getpid())
		puts = append(puts, put{tmp, dest})
		if err := copyFile(filepath.Join(src, rel), tmp); err != nil {
			undo()
			return Snapshot{}, fmt.Errorf("%s could not be copied back from the snapshot, so nothing was changed: %s", rel, why(err))
		}
	}
	for i, p := range puts {
		if err := os.Rename(p.tmp, p.dest); err != nil {
			for _, q := range puts[i:] {
				os.Remove(q.tmp)
			}
			return Snapshot{}, fmt.Errorf("%s could not be put back (%s); what was there before is in the snapshot %s", p.dest, why(err), safety.ID)
		}
	}
	for _, rel := range d.Files() {
		// One the snapshot lists as not copied was there when it was taken,
		// as it is now or changed since: it is not removed.
		if in[rel] || keptAsNow[rel] {
			continue
		}
		if held(snap.NotCopied, rel) || unsaved(rel) {
			left = append(left, rel)
			continue
		}
		if os.Remove(d.sourceOf(rel)) == nil {
			removed = append(removed, rel)
		}
	}
	if snap.NotCopied == nil && len(removed) > 0 {
		d.log(fmt.Sprintf("state: the snapshot %s was taken by an earlier version, which did not say what it could not copy, so these files, not in it, were removed as made since: %s. The snapshot %s, taken first, holds them and is kept out of pruning.", snap.ID, strings.Join(removed, ", "), safety.ID))
	}
	if len(left) > 0 {
		d.log(fmt.Sprintf("state: putting back the snapshot %s left as they are what the snapshot taken first could not hold, or the snapshot lists as not copied: %s", snap.ID, strings.Join(left, ", ")))
	}
	if updates != nil {
		if b, err := os.ReadFile(settingsFile); err == nil {
			if obj, err := jsonobj.Parse(b); err == nil {
				obj.Set("updates", updates)
				if out, err := obj.Indent("  "); err == nil {
					os.WriteFile(settingsFile, append(out, '\n'), 0o644)
				}
			}
		}
	}
	if err := d.WriteMarker(snap.Format, running); err != nil {
		return Snapshot{}, err
	}
	return *snap, nil
}

// missingDirs is dir and the folders above it that are not there yet,
// the highest first.
func missingDirs(dir string) []string {
	var out []string
	for dir != "" && dir != filepath.Dir(dir) {
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		out = append([]string{dir}, out...)
		dir = filepath.Dir(dir)
	}
	return out
}

// Reconciled is what Reconcile did.
type Reconciled string

const (
	OK         Reconciled = "ok"
	Marked     Reconciled = "marked"
	Restored   Reconciled = "restored"
	Unreadable Reconciled = "unreadable"
)

// Reconcile is reconcileState, at start: a missing marker is written; a
// state in a newer format than this version reads is replaced by the
// newest snapshot it can read.
func (d Dir) Reconcile(version string, log func(string)) (Reconciled, error) {
	if log == nil {
		log = func(string) {}
	}
	if _, err := os.Stat(filepath.Join(d.Base, MarkerName)); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(d.Base); err != nil {
			return OK, nil
		}
		if err := d.WriteMarker(Format, version); err != nil {
			return "", err
		}
		return Marked, nil
	}
	have := d.StateFormat()
	if have <= Format {
		return OK, nil
	}
	snap := d.CompatibleSnapshot(Format)
	if snap == nil {
		log(fmt.Sprintf("state: the state is in format %d, newer than this version reads (%d), and no snapshot in a readable format is kept", have, Format))
		return Unreadable, nil
	}
	if _, err := d.RestoreSnapshot(snap.ID, version); err != nil {
		return "", err
	}
	to := "another version"
	if snap.To != nil {
		to = *snap.To
	}
	log(fmt.Sprintf("state: format %d is newer than this version reads; the snapshot taken %s (before %s changed to %s) was put back", have, snap.At, snap.From, to))
	return Restored, nil
}

// FirstStart: the folder holds neither the marker nor settings.json, so no
// Studio has started on it (every Go version since v1.189 writes the marker
// at its start) and no setting was ever saved there. It is read before
// Reconcile, which writes the marker. Anything but a missing file counts
// as a folder used before.
func (d Dir) FirstStart() bool {
	for _, f := range []string{MarkerName, "settings.json"} {
		if _, err := os.Lstat(filepath.Join(d.Base, f)); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}
