package libraries

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// RemotePrefix starts the index root of a library on another system:
// "remote:<owner hash>:<id>", an opaque reference.
const RemotePrefix = "remote:"

var userIDRe = regexp.MustCompile(`^u-[a-z0-9][a-z0-9-]{0,38}$`)

// UserDef is a library a user added from one of their systems
// (UserLibraryDef). Optional fields are pointers so absent and false stay
// apart, as they do in Node (vectors undefined is "never looked").
type UserDef struct {
	ID          string        `json:"id"`
	Label       string        `json:"label"`
	Transport   string        `json:"transport,omitempty"` // "pw" (default) or "ssh"
	Site        string        `json:"site"`
	Destination *string       `json:"destination,omitempty"`
	Port        *int          `json:"port,omitempty"`
	SSHOptions  []string      `json:"sshOptions,omitempty"`
	Existing    *bool         `json:"existing,omitempty"`
	OS          *string       `json:"os,omitempty"`
	GufiVersion *string       `json:"gufiVersion,omitempty"`
	Resource    string        `json:"resource"`
	SourceDir   string        `json:"sourceDir"`
	SourceRoot  *string       `json:"sourceRoot"`
	IndexRoot   *string       `json:"indexRoot"`
	GufiBin     *string       `json:"gufiBin"`
	Shell       *bool         `json:"shell,omitempty"`
	State       string        `json:"state"`
	Run         *WorkflowRun  `json:"run"`
	Error       *string       `json:"error"`
	BuiltAt     *string       `json:"builtAt"`
	Directories *int64        `json:"directories"`
	Files       *int64        `json:"files"`
	Scheduler   *Scheduler    `json:"scheduler"`
	FullText    *bool         `json:"fullText,omitempty"`
	Vectors     *bool         `json:"vectors,omitempty"`
	IndexFormat *FormatRecord `json:"indexFormat,omitempty"`
	Build       *RemoteBuild  `json:"build,omitempty"`
	BuiltDepth  *string       `json:"builtDepth,omitempty"`
	Gaps        []string      `json:"gaps,omitempty"`
	ReadThrough *ReadThrough  `json:"readThrough,omitempty"`
	// Space marks a person's own space on the Studio's cluster, read and
	// written as that person (docs/MULTI-USER.md, Personal spaces); nil for
	// every other library.
	Space *SpaceInfo `json:"space,omitempty"`
	// Shared marks a folder another person shared with this library's
	// owner, indexed and read as the owner; nil for every other library.
	Shared *SharedInfo `json:"shared,omitempty"`
	// Writer is the account a library its owner built on one of their
	// systems is written as, read from their session the first time they
	// write in it; nil until then and for every other library.
	Writer *WriterInfo `json:"writer,omitempty"`
	// Own is what the check found about a library of the owner's own (Mine)
	// whose folder their account owns, so they can share it; nil where
	// another account owns the folder, and for every other library.
	Own *SpaceInfo `json:"own,omitempty"`
	// Guard: the folder was checked when the library was added or since.
	Guard bool `json:"guard,omitempty"`
	// Loose is who else can change what is in its folder, in words for its
	// owner; nil where nobody can. The check sets
	// it when the library is added and each time it is refreshed. Writes go
	// through the write helper (transfers.WriteTool), which nobody can send
	// elsewhere.
	Loose *string `json:"loose,omitempty"`
	// ReadOnly is why the Library does not write in a library that its
	// owner otherwise could: another account could change its folder or put
	// another in its place, and the write helper cannot run on its system.
	ReadOnly *string `json:"writesOff,omitempty"`
	// Pin is the folder the library was added for, as INODE:UID, which the
	// write helper compares with the one it opens. The inode is 0 for a
	// folder someone shared, which they may make again.
	Pin string `json:"pin,omitempty"`
	// OldFolder is the folder a move copied the library's files from, which
	// still holds them until the owner deletes it.
	OldFolder string `json:"oldFolder,omitempty"`
	// Before is the reason a library was read only before the write helper
	// (v1.203.35); Load turns it into Loose.
	Before *string `json:"readOnly,omitempty"`
	// Ext is how a library the Studio built on another system keeps its
	// text and vectors in GUFI's common external database schema
	// (docs/EXTDB-PREVIEW.md), as its last build or conversion there left
	// them; nil for one never written so.
	Ext *RemoteExt `json:"ext,omitempty"`
	// ExtFound is what the connection test found of GUFI's common external
	// databases beside the db.db files of an index there (the shards
	// gufi_query --external-copy attaches): nil where it found none, or the
	// GUFI there cannot look (docs/EXTDB-PREVIEW.md, Indexes the Studio
	// only reads).
	ExtFound *ExtFound `json:"extFound,omitempty"`
}

// ExtFound counts, over a whole index, the folders whose external
// databases hold text (ext_bm25) and vectors (ext_vectors) in GUFI's common
// schema, and those with the Studio's own words and gvec tables.
type ExtFound struct {
	Text bool `json:"text"`
	// Legacy: some hold text in the Studio's earlier schema
	// (ext_bm25_by_file) too.
	Legacy  bool  `json:"legacy,omitempty"`
	Vectors bool  `json:"vectors"`
	Words   int64 `json:"words"`
	Gvec    int64 `json:"gvec"`
	// Partial: a walk of the whole index ran past the connection test's
	// limit, so these are from its top levels alone, and the whole index is
	// being counted in the background. Until that count replaces them, the
	// index is read both ways (Library.ExtCounting) and is never taken to
	// have no text or vectors.
	Partial bool `json:"partial,omitempty"`
}

// TextOnly: its text is in the external databases alone; no folder has a
// words table. Never so from a sample.
func (f *ExtFound) TextOnly() bool { return f != nil && !f.Partial && f.Text && f.Words == 0 }

// VectorsOnly: its vectors likewise, with no gvec in any folder.
func (f *ExtFound) VectorsOnly() bool { return f != nil && !f.Partial && f.Vectors && f.Gvec == 0 }

// Counting: the whole index is still being counted (Partial).
func (f *ExtFound) Counting() bool { return f != nil && f.Partial }

// RemoteExt is a library built on another system in GUFI's common external
// database schema: its shards beside each db.db of its index there, and its
// spread tree, artifact and record (extdb.json) in Dir on that system.
type RemoteExt struct {
	// Format is that of its index there now: "ext" with its text (and,
	// unless VectorsKept, its vectors) in the shards alone and none of the
	// Studio's tables for them in any db.db, "studio" with them there.
	Format string `json:"format"`
	// Converted: it was written in GUFI's format once, so each build there
	// writes it so, also with the preview off.
	Converted bool `json:"converted,omitempty"`
	// VectorsKept: written without vectors (EXTDB_VECTORS=0), its vectors
	// stay in the Studio's tables (gvec) beside text in the shards.
	VectorsKept bool   `json:"vectorsKept,omitempty"`
	Dir         string `json:"dir,omitempty"`
	Fsid        string `json:"fsid,omitempty"`
	WrittenAt   string `json:"writtenAt,omitempty"`
	Files       int    `json:"files"`
	Shards      int    `json:"shards"`
	// Vectors counts the shards with ext_vectors, Chunks the vectors.
	Vectors int `json:"vectors"`
	Chunks  int `json:"chunks"`
	// Why is why its last build or conversion kept the Studio's format,
	// or what went wrong after the shards were written, in one line.
	Why string `json:"why,omitempty"`
}

// ExtText: its index has no words table; its text is in the shards.
func (e *RemoteExt) ExtText() bool { return e != nil && e.Format == "ext" }

// ExtVectorsOnly: its vectors are in the shards alone (no gvec).
func (e *RemoteExt) ExtVectorsOnly() bool { return e.ExtText() && !e.VectorsKept && e.Chunks > 0 }

// Earlier versions warned of a folder above a library's that another
// account could change, in Loose and ReadOnly, with advice to use a folder
// under home, which is deleted with a cloud cluster.
const (
	aboveOld    = ", so another account could move or replace a folder under it."
	aboveOldRO  = ", so another account could move or replace a folder under it, so it is read only here: another account could send what the Studio writes there elsewhere. "
	aboveOldFix = " To avoid that, use a folder under your home folder."
)

// AboveReadOnly is why a library is read only where a folder above it
// another account could change (said: "/shared can be written by every
// account") and the write helper cannot run there (noHelper says why).
func AboveReadOnly(said, noHelper string) string {
	return "The Library does not write in it here: " + said + ", so another account could put a folder in its place. " + noHelper
}

// dropAbove is loose without the sentence on a folder above it, the last
// one it holds; nil where nothing else is said.
func dropAbove(loose *string) *string {
	if loose == nil || !strings.HasSuffix(*loose, aboveOld) {
		return loose
	}
	rest := strings.TrimSuffix(*loose, aboveOld)
	i := strings.LastIndex(rest, ". ")
	if i < 0 {
		return nil
	}
	kept := rest[:i+1]
	return &kept
}

// migrate reads a definition an earlier version kept.
func (d *UserDef) migrate() {
	if d.Before != nil {
		if found, _, _ := strings.Cut(*d.Before, ", so it is read only here"); d.Loose == nil && found != "" {
			found += "."
			d.Loose = &found
		}
		d.Before = nil
	}
	d.Loose = dropAbove(d.Loose)
	if d.ReadOnly != nil {
		if dir, rest, ok := strings.Cut(*d.ReadOnly, aboveOldRO); ok {
			said := AboveReadOnly(dir, strings.TrimSuffix(rest, aboveOldFix))
			d.ReadOnly = &said
		}
	}
}

// WriterInfo is the account and uid on the system a library is written as.
type WriterInfo struct {
	Account string `json:"account"`
	UID     int    `json:"uid"`
}

// Mine: a library its owner added on one of their systems and the Studio
// built there, from a folder it knows, which the Library writes in as the
// owner, as it does a space: not a space, nor a folder shared with them,
// nor an index connected as it is.
func (d *UserDef) Mine() bool {
	if d.Space != nil || d.Shared != nil || d.Build == nil || d.ReadThrough != nil {
		return false
	}
	root := d.Build.SourceRoot
	if d.SourceRoot != nil && *d.SourceRoot != "" {
		root = *d.SourceRoot
	}
	return strings.HasPrefix(root, "/")
}

// SharedInfo is a library made from someone else's share.
type SharedInfo struct {
	ShareID string `json:"shareId"`
	// From is the sharer's account on the cluster.
	From string `json:"from"`
	// Access is read or write; written as the library's owner.
	Access string `json:"access"`
	// Account and UID are the owner's on the cluster, as for a space.
	Account string `json:"account"`
	UID     int    `json:"uid"`
}

// WritableBy: the Library writes in it as owner, the viewer it is listed
// for. Over plain ssh, only on a Studio one person uses with sign-in off,
// whose ssh keys are theirs.
func (d *UserDef) WritableBy(owner string, authEnabled bool) bool {
	return d.WrittenAsOwner() && (!d.IsSSH() || (owner == "single" && !authEnabled))
}

// WrittenAsOwner: the Library writes in it as its owner (a space, a
// folder shared with them for writing, or a library of theirs, Mine).
func (d *UserDef) WrittenAsOwner() bool {
	return d.ReadOnly == nil && d.Writes()
}

// Writes: the Library writes in it as its owner, wherever a write there
// cannot be sent elsewhere.
func (d *UserDef) Writes() bool {
	return d.Space != nil || (d.Shared != nil && d.Shared.Access == "write") || d.Mine()
}

// Shareable is what the check found about a folder its owner can share: a
// space, or a library of theirs over a folder their account owns; nil for
// any other.
func (d *UserDef) Shareable() *SpaceInfo {
	if d.Space != nil {
		return d.Space
	}
	if d.Own != nil && d.Mine() {
		return d.Own
	}
	return nil
}

// Account is the cluster account and uid a space, a shared library or a
// folder of the owner's own was made for; ok false for any other library.
func (d *UserDef) Account() (account string, uid int, ok bool) {
	switch {
	case d.Space != nil:
		return d.Space.Account, d.Space.UID, true
	case d.Shared != nil:
		return d.Shared.Account, d.Shared.UID, true
	case d.Own != nil && d.Mine():
		return d.Own.Account, d.Own.UID, true
	case d.Writer != nil && d.Mine():
		return d.Writer.Account, d.Writer.UID, true
	}
	return "", 0, false
}

// SpaceInfo is what the check found about a space's folder when it was made.
type SpaceInfo struct {
	// Account is the login the person's session reaches, and UID its uid.
	Account string `json:"account"`
	UID     int    `json:"uid"`
	// ACL: the folder's file system takes POSIX ACLs (setfacl).
	ACL bool `json:"acl"`
	// FS is the file system type, as stat -f names it.
	FS string `json:"fs,omitempty"`
}

// WorkflowRun is the index workflow's run for a library.
type WorkflowRun struct {
	Slug      string `json:"slug"`
	Mode      string `json:"mode"`
	StartedAt string `json:"startedAt"`
	CheckedAt string `json:"checkedAt,omitempty"`
}

// Scheduler is a workflow build's scheduler options.
type Scheduler struct {
	Partition string `json:"partition,omitempty"`
	Account   string `json:"account,omitempty"`
	QOS       string `json:"qos,omitempty"`
	Time      string `json:"time,omitempty"`
}

// RemoteBuild is a build the Studio runs on a remote system.
type RemoteBuild struct {
	ID         string         `json:"id"`
	IndexDir   string         `json:"indexDir"`
	SourceRoot string         `json:"sourceRoot"`
	GufiBin    string         `json:"gufiBin"`
	Python     *string        `json:"python"`
	Model      *string        `json:"model"`
	StartedAt  string         `json:"startedAt"`
	Depth      string         `json:"depth,omitempty"`
	Progress   *BuildProgress `json:"progress,omitempty"`
	// Convert: this run writes the index there in GUFI's format in place
	// (Write now in Feature previews), not a build.
	Convert bool `json:"convert,omitempty"`
	// MovedFrom: this build puts the index in IndexDir in place of the one
	// in this folder, which is searched until then and deleted after.
	MovedFrom string `json:"movedFrom,omitempty"`
	// Move: it is the index there copied, not a build.
	Move bool `json:"move,omitempty"`
	// FolderFrom: the move takes the library's folder, this one, to
	// SourceRoot too.
	FolderFrom string `json:"folderFrom,omitempty"`
}

// IsSSH is transport ssh.
func (d *UserDef) IsSSH() bool { return d.Transport == "ssh" }

func ownerHash(owner string) string {
	s := sha256.Sum256([]byte(owner))
	return hex.EncodeToString(s[:])[:16]
}

// OwnerHash names an owner's folder under INDEX_BASE/users.
func OwnerHash(owner string) string { return ownerHash(owner) }

// Users keeps each owner's libraries (INDEX_BASE/users/<hash>/libraries.json).
// Node reads the file afresh at every use, so it has no cache to fall out
// of step with; writes here are atomic.
type Users struct {
	IndexBase   string
	AuthEnabled bool
	// Shared is the shared library as it is read as a person, while it
	// follows its folders' permissions; nil, or a func answering nil,
	// while it does not (set by the libraries track).
	Shared func() *SharedReading
	// sharedOwners are the people whose reading of the shared library
	// was asked for, by owner hash.
	sharedOwners sync.Map
	mu           sync.Mutex
	removed      []func(root string)
	built        []func(root string)
}

func (u *Users) fileFor(owner string) string {
	return filepath.Join(u.IndexBase, "users", ownerHash(owner), "libraries.json")
}

// OwnerOf is ownerOf: the viewer's id, or "single" with sign-in off; "" for none.
func (u *Users) OwnerOf(viewer string) string {
	if viewer != "" {
		return viewer
	}
	if u.AuthEnabled {
		return ""
	}
	return "single"
}

// Load is loadUserLibraries: none where the file cannot be read.
func (u *Users) Load(owner string) []UserDef {
	defs, _ := u.read(owner)
	return defs
}

// Every calls fn with each person's libraries and whose they are, for
// the checks the Studio makes for everyone; a list that cannot be read
// gives none.
func (u *Users) Every(fn func(owner string, d UserDef)) {
	dirs, _ := os.ReadDir(filepath.Join(u.IndexBase, "users"))
	for _, e := range dirs {
		if !e.IsDir() || !hash16.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(u.IndexBase, "users", e.Name(), "owner"))
		if err != nil || len(b) == 0 {
			continue
		}
		owner := string(b)
		for _, d := range u.Load(owner) {
			fn(owner, d)
		}
	}
}

// Fault is the refusal of a change while the owner's list cannot be read,
// nil where it reads (or is not JSON, which a change moves aside).
func (u *Users) Fault(owner string) error {
	if owner == "" {
		return nil
	}
	if _, err := u.read(owner); unread.Refuses(err) {
		return err
	}
	return nil
}

// read is the owner's libraries, or why their file was not read, which a
// change is never saved over (internal/unread). The file is left where it
// is: one that is not a list (a NotKind) is moved aside by Modify only once
// a write follows.
func (u *Users) read(owner string) ([]UserDef, error) {
	b, err := unread.Read(u.IndexBase, u.fileFor(owner), false, unread.Array)
	if err != nil || b == nil {
		return []UserDef{}, err
	}
	var raw []json.RawMessage
	json.Unmarshal(b, &raw)
	out := []UserDef{}
	for _, r := range raw {
		var d UserDef
		if json.Unmarshal(r, &d) == nil && userIDRe.MatchString(d.ID) {
			d.migrate()
			out = append(out, d)
		}
	}
	return out, nil
}

// PrivateDir makes dir, and keeps it, open to this account alone: what
// the Studio keeps for one person (their libraries, maps with text from
// their files, their platform sign-in) must not be readable through an
// INDEX_BASE that is open to a group.
func PrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// KeepOwner names dir, a person's folder in the Studio's data, as owner's
// (its file owner, which OwnerOfRoot and a person's bucket libraries are
// read by). It is written once, whole: a file that says so already is left
// alone, and one being written is never read empty, which would take the
// person's libraries for nobody's.
func KeepOwner(dir, owner string) error {
	file := filepath.Join(dir, "owner")
	if b, err := os.ReadFile(file); err == nil && string(b) == owner {
		return nil
	}
	tmp, err := os.CreateTemp(dir, "owner.*.tmp") // 0600
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(owner)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// Save is saveUserLibraries.
func (u *Users) Save(owner string, defs []UserDef) error {
	f := u.fileFor(owner)
	if err := PrivateDir(filepath.Join(u.IndexBase, "users")); err != nil {
		return err
	}
	if err := PrivateDir(filepath.Dir(f)); err != nil {
		return err
	}
	_ = KeepOwner(filepath.Dir(f), owner)
	if defs == nil {
		defs = []UserDef{}
	}
	b, err := marshalJS(defs, "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(f, b); err != nil {
		return err
	}
	return os.Chmod(f, 0o600)
}

// Update is updateDef: patch applied to one library under the lock; nil
// where there is none, or where the file cannot be read, and then nothing
// is saved.
func (u *Users) Update(owner, id string, patch func(*UserDef)) *UserDef {
	u.mu.Lock()
	defer u.mu.Unlock()
	// A list not read names no library to patch, so nothing is written
	// and the file is left as it is.
	defs, err := u.read(owner)
	if err != nil {
		return nil
	}
	for i := range defs {
		if defs[i].ID == id {
			patch(&defs[i])
			u.Save(owner, defs)
			d := defs[i]
			return &d
		}
	}
	return nil
}

// Modify loads, changes and saves an owner's list under the lock. A list
// that cannot be read refuses; one that is not JSON counts as none, and
// is moved aside only where fn answers a change to save.
func (u *Users) Modify(owner string, fn func([]UserDef) ([]UserDef, error)) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	defs, fault := u.read(owner)
	if unread.Refuses(fault) {
		return fault
	}
	next, err := fn(defs)
	if err != nil {
		return err
	}
	// A list that is not JSON is moved aside only now, with a write to
	// follow.
	if err := unread.MakeWay(u.IndexBase, u.fileFor(owner), unread.Array, fault); err != nil {
		return err
	}
	return u.Save(owner, next)
}

// RemoteRootOf is remoteRootOf.
func RemoteRootOf(owner, id string) string { return RemotePrefix + ownerHash(owner) + ":" + id }

var hash16 = regexp.MustCompile(`^[0-9a-f]{16}$`)

func splitRoot(root string) (hash, id string, ok bool) {
	if !strings.HasPrefix(root, RemotePrefix) {
		return "", "", false
	}
	parts := strings.Split(root[len(RemotePrefix):], ":")
	if len(parts) < 2 {
		return parts[0], "", true
	}
	return parts[0], parts[1], true
}

// RemoteMapHome is remoteMapHome: where the Studio keeps what it makes of
// a library on another system, in its owner's folder.
func (u *Users) RemoteMapHome(root string) (string, error) {
	hash, id, ok := splitRoot(root)
	if !ok || !hash16.MatchString(hash) || !userIDRe.MatchString(id) {
		return "", apierr.New(400, "not a library on another system")
	}
	return filepath.Join(u.IndexBase, "users", hash, "maps", id), nil
}

// OnRemoved and OnBuilt are told, by root, when a user library is removed
// and when a build there finished with a new index (semanticMap.ts).
func (u *Users) OnRemoved(fn func(root string)) { u.removed = append(u.removed, fn) }
func (u *Users) OnBuilt(fn func(root string))   { u.built = append(u.built, fn) }

// TellRemoved and TellBuilt run those hooks.
func (u *Users) TellRemoved(root string) {
	for _, f := range u.removed {
		f(root)
	}
}
func (u *Users) TellBuilt(root string) {
	for _, f := range u.built {
		f(root)
	}
}

// Target is what a remote root resolves to (remoteTarget).
type Target struct {
	Owner      string
	Def        UserDef
	Site       string
	Key        string
	GufiBin    string
	IndexRoot  string
	SourceRoot string
	BuiltAt    string
	DyldLib    string
	// AsPerson: the shared library read as Owner, on its system with
	// their key. A reading that did not run to its end is a failure, and
	// an empty one is checked against the top (internal/search).
	AsPerson bool
}

// SSHSingleUser is why libraries over ssh are offered only with sign-in off.
const SSHSingleUser = "Libraries over ssh use the ssh keys of the account the Studio runs as, so they are offered only on a Studio with sign-in off."

// GufiTool is gufiTool: a GUFI tool in its bin directory, or by name.
func GufiTool(bin, tool string) string {
	if tool == "" {
		tool = "gufi_query"
	}
	if bin != "" {
		return bin + "/" + tool
	}
	return tool
}

// OwnerOfRoot reads the owner a remote root's hash belongs to.
func (u *Users) OwnerOfRoot(root string) (string, error) {
	hash, _, ok := splitRoot(root)
	if !ok {
		return "", nil
	}
	b, err := os.ReadFile(filepath.Join(u.IndexBase, "users", hash, "owner"))
	if err != nil || !hash16.MatchString(hash) {
		return "", apierr.New(404, "no such library")
	}
	return string(b), nil
}

// FindRoot is the stored definition a remote root names.
func (u *Users) FindRoot(root string) (string, *UserDef, error) {
	owner, err := u.OwnerOfRoot(root)
	if err != nil {
		return "", nil, err
	}
	_, id, _ := splitRoot(root)
	for _, d := range u.Load(owner) {
		if d.ID == id {
			return owner, &d, nil
		}
	}
	return owner, nil, nil
}

// SharedReading is the shared library as a person reads it on the system
// it is on: its index tree and folder there, and the GUFI there.
type SharedReading struct {
	Label, Site, IndexRoot, SourceRoot, GufiBin, BuiltAt string
	// NoGufi is the sentence a reading is refused with where there is no
	// GufiBin people may run: never GUFI from the person's own PATH.
	NoGufi string
}

// SharedRootOf is the index root of owner's reading of the shared library,
// remote:<owner hash>:kb: what the Studio keeps of it is named by its
// owner, as a person's library is.
func (u *Users) SharedRootOf(owner string) string {
	u.sharedOwners.Store(ownerHash(owner), owner)
	return RemoteRootOf(owner, PrimaryID)
}

// sharedTarget is the Target of a person's reading of the shared library;
// ok false for every other root.
func (u *Users) sharedTarget(root string, keys Keys) (*Target, bool, error) {
	hash, id, _ := splitRoot(root)
	if id != PrimaryID {
		return nil, false, nil
	}
	o, known := u.sharedOwners.Load(hash)
	if !known {
		return nil, false, nil
	}
	var sr *SharedReading
	if u.Shared != nil {
		sr = u.Shared()
	}
	if sr == nil {
		return nil, true, apierr.New(409, "The shared library no longer follows its folders' permissions: open it again.")
	}
	if sr.GufiBin == "" {
		return nil, true, apierr.New(503, "%s", sr.NoGufi)
	}
	owner := o.(string)
	t := &Target{Owner: owner, Def: UserDef{ID: PrimaryID, Label: sr.Label, Site: sr.Site}, Site: sr.Site,
		GufiBin: sr.GufiBin, IndexRoot: sr.IndexRoot, SourceRoot: sr.SourceRoot, BuiltAt: sr.BuiltAt, AsPerson: true}
	if t.Key = keys.KeyOf(owner); t.Key == "" {
		return nil, true, apierr.New(409, "%s is read as you, with your own ACTIVATE sign-in: sign in with ACTIVATE under Settings, Accounts, or add your ACTIVATE API key there, then open it again.", sr.Label)
	}
	return t, true, nil
}

// SiteFn makes a site from an ssh library's destination, port and options
// (remote.SSHSite); set by the server, so this package does not import
// internal/remote.
type SiteFn func(destination string, port int, options []string) (string, error)

// Target is remoteTarget: nil, nil for a local path.
func (u *Users) Target(root string, keys Keys, sshSite SiteFn) (*Target, error) {
	if !strings.HasPrefix(root, RemotePrefix) {
		return nil, nil
	}
	if t, ok, err := u.sharedTarget(root, keys); ok {
		return t, err
	}
	owner, d, err := u.FindRoot(root)
	if err != nil {
		return nil, err
	}
	if d == nil || d.IndexRoot == nil || *d.IndexRoot == "" || d.GufiBin == nil {
		return nil, apierr.New(409, "this library is not built yet")
	}
	t := &Target{Owner: owner, Def: *d, GufiBin: *d.GufiBin, IndexRoot: *d.IndexRoot, Site: d.Site}
	// The folder the files are in: as recorded at the last build, else
	// the one the build was asked for (as a space's writes take it).
	if d.Build != nil {
		t.SourceRoot = d.Build.SourceRoot
	}
	if d.SourceRoot != nil && *d.SourceRoot != "" {
		t.SourceRoot = *d.SourceRoot
	}
	if d.BuiltAt != nil {
		t.BuiltAt = *d.BuiltAt
	}
	if d.OS != nil && *d.OS == "Darwin" && t.GufiBin != "" {
		t.DyldLib = path.Dir(t.GufiBin) + "/lib"
	}
	if d.IsSSH() {
		if owner != "single" || u.AuthEnabled {
			return nil, apierr.New(403, "%s", SSHSingleUser)
		}
		port := 0
		if d.Port != nil {
			port = *d.Port
		}
		dest := ""
		if d.Destination != nil {
			dest = *d.Destination
		}
		if t.Site, err = sshSite(dest, port, d.SSHOptions); err != nil {
			return nil, err
		}
	} else {
		t.Key = keys.KeyOf(owner)
		if t.Key == "" {
			return nil, apierr.New(409, "This library is read with your own platform key: add your ACTIVATE API key under Settings, Accounts.")
		}
	}
	return t, nil
}

// SpaceLabel is the name a person's own folder on a system was given when
// they did not name it, on a Studio where people sign in.
const SpaceLabel = "My library"

// ShownLabel is the name a library is shown by. On a Studio nobody signs in
// to, the main library is the person's library, so a folder of their own on
// a system is not called My library as well: one made before this rule,
// under that name, is shown by its folder's name instead. Nothing stored
// changes.
func (d *UserDef) ShownLabel(signIn bool) string {
	if signIn || d.Shared != nil || d.Label != SpaceLabel {
		return d.Label
	}
	// Without sign-in, My library is the main library: a library of one's
	// own given that name, a space or any other, is shown by its folder.
	dir := d.SourceDir
	if dir == "" && d.SourceRoot != nil {
		dir = *d.SourceRoot
	}
	if dir == "" && d.IndexRoot != nil {
		dir = *d.IndexRoot
	}
	return FolderLabel(dir)
}

// FolderLabel is a library's name from its folder: the folder's own name.
func FolderLabel(dir string) string {
	name := path.Base(strings.TrimRight(dir, "/"))
	if name == "" || name == "." || name == "/" || name == "~" {
		return "Home folder"
	}
	return name
}
