// Package libraries is the library registry of the Studio (libraries.ts,
// libraryScope.ts, omissions.ts and the stored side of userLibraries.ts):
// the main folder's library, the deployment's pinned ones
// (STUDIO_LIBRARIES), those added in Settings (INDEX_BASE/libraries.json),
// and each viewer's own on other systems (INDEX_BASE/users/<hash>/
// libraries.json); what each tree supports (INDEX_BASE/library-caps.json);
// and which libraries a request's scope means.
//
// Every file is the one Node reads and writes, in the same format, and is
// read again when it changes on disk, so Node and Go stay in step while
// both run.
package libraries

import (
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"strings"

	"encoding/json"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Caps is what a tree supports (LibraryCaps).
type Caps struct {
	Index    bool `json:"index"`
	FullText bool `json:"fullText"`
	Vectors  bool `json:"vectors"`
	// ExtVectors: external databases beside its db.db files hold vectors
	// in GUFI's common schema (ext_vectors), which a search by meaning
	// reads; Vectors is the Studio's own (gvec) alone.
	ExtVectors bool `json:"extVectors,omitempty"`
	// ExtText: they hold text in GUFI's common schema (ext_bm25, or the
	// earlier ext_bm25_by_file); FullText counts it with the Studio's own
	// words.
	ExtText bool `json:"extText,omitempty"`
	// ExtLegacy: some hold text in the Studio's earlier schema
	// (ext_bm25_by_file), which a walk reads beside GUFI's.
	ExtLegacy bool `json:"extLegacy,omitempty"`
	// ExtTextOnly and ExtVectorsOnly: the whole tree was counted and no
	// folder has the Studio's own table (words, gvec) beside them, so a
	// search reads the external databases alone (Library.ExtText).
	ExtTextOnly    bool `json:"extTextOnly,omitempty"`
	ExtVectorsOnly bool `json:"extVectorsOnly,omitempty"`
}

// LocalBuild is an index the Studio builds of a folder on this computer.
type LocalBuild struct {
	IndexDir  string  `json:"indexDir"`
	CacheRoot string  `json:"cacheRoot"`
	Managed   bool    `json:"managed"`
	State     string  `json:"state"` // building, ready, updating, failed
	Error     *string `json:"error"`
	BuiltAt   *string `json:"builtAt"`
	Files     *int64  `json:"files"`
	Dirs      *int64  `json:"dirs"`
	// Pending is "depth" while a change of depth is applied. Node's
	// updateBuild adds the key last and leaves it null once cleared, so
	// HasPending says whether the stored entry has the key.
	Pending    *string `json:"pending"`
	HasPending bool    `json:"-"`
	// FolderEmpty: the last sync found nothing at all in the folder while
	// the index held files, and kept the index as it was (index.HoldOf),
	// until a sync finds files again or Rebuild empties it. FolderOther:
	// the folder was another than the one indexed (index.HoldOther), so
	// nothing is written in it meanwhile (Registry.HeldWhy).
	FolderEmpty bool `json:"folderEmpty,omitempty"`
	FolderOther bool `json:"folderOther,omitempty"`
	// HeldFolders are the folders in it the last sync kept as the last pass
	// indexed them (index.HeldFolders), until a sync finds files there
	// again or Rebuild uses the folder as it is; writes in one that is
	// another folder than the one indexed refuse (Registry.HeldWhyAt).
	HeldFolders []index.HeldFolder `json:"heldFolders,omitempty"`
	BuildNotes
}

// BuildNotes are what the last pass over a folder here left unread, and
// how it reads.
type BuildNotes struct {
	// Unread counts the documents no reader could read; UnreadFiles names
	// the first 50 of them, and the index log all.
	Unread      int64        `json:"unread,omitempty"`
	UnreadFiles []UnreadFile `json:"unreadFiles,omitempty"`
	// NotIndexed counts the documents that were read but whose text is
	// not in the index (a folder left out of it, say); the index log names
	// them.
	NotIndexed int64 `json:"notIndexed,omitempty"`
	// OnlineOnly counts the files a cloud storage provider keeps online
	// only, whose text was not read, since reading downloads them.
	OnlineOnly int64 `json:"onlineOnly,omitempty"`
	// Download: those files are read too, and downloaded.
	Download bool `json:"download,omitempty"`
	// Share is the type of the network share the folder is on ("smbfs",
	// "nfs4"), "" for a file system of this computer.
	Share string `json:"share,omitempty"`
	// PagesNotRead counts the scanned documents read in part, from
	// the records of the library's extraction cache; nil where there are
	// none, or no look over the cache has ended yet.
	PagesNotRead *pagesread.Count `json:"pagesNotRead,omitempty"`
}

type localBuildJSON struct {
	IndexDir  string  `json:"indexDir"`
	CacheRoot string  `json:"cacheRoot"`
	Managed   bool    `json:"managed"`
	State     string  `json:"state"`
	Error     *string `json:"error"`
	BuiltAt   *string `json:"builtAt"`
	Files     *int64  `json:"files"`
	Dirs      *int64  `json:"dirs"`
	// FolderEmpty is after them, and left out where false: entries from
	// before it are written as they were.
	FolderEmpty bool               `json:"folderEmpty,omitempty"`
	FolderOther bool               `json:"folderOther,omitempty"`
	HeldFolders []index.HeldFolder `json:"heldFolders,omitempty"`
	BuildNotes
}

// MarshalJSON writes the keys in the order Node's entries have them, with
// pending last and only where the entry has it.
func (b LocalBuild) MarshalJSON() ([]byte, error) {
	base, err := json.Marshal(localBuildJSON{b.IndexDir, b.CacheRoot, b.Managed, b.State, b.Error, b.BuiltAt, b.Files, b.Dirs, b.FolderEmpty, b.FolderOther, b.HeldFolders, b.BuildNotes})
	if err != nil || !(b.HasPending || b.Pending != nil) {
		return base, err
	}
	p, err := json.Marshal(b.Pending)
	if err != nil {
		return nil, err
	}
	return append(append(base[:len(base)-1], `,"pending":`...), append(p, '}')...), nil
}

// UnmarshalJSON notes whether the entry has a pending key.
func (b *LocalBuild) UnmarshalJSON(data []byte) error {
	var j localBuildJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	json.Unmarshal(data, &keys)
	*b = LocalBuild{IndexDir: j.IndexDir, CacheRoot: j.CacheRoot, Managed: j.Managed, State: j.State, Error: j.Error, BuiltAt: j.BuiltAt, Files: j.Files, Dirs: j.Dirs, FolderEmpty: j.FolderEmpty, FolderOther: j.FolderOther, HeldFolders: j.HeldFolders, BuildNotes: j.BuildNotes}
	if raw, ok := keys["pending"]; ok {
		b.HasPending = true
		var s *string
		if json.Unmarshal(raw, &s) == nil {
			b.Pending = s
		}
	}
	return nil
}

// ReadThrough is another host over ssh that has a library's files.
type ReadThrough struct {
	Destination string   `json:"destination"`
	Port        *int     `json:"port"`
	SSHOptions  []string `json:"sshOptions,omitempty"`
	Root        *string  `json:"root"`
}

// CopyOf is where a copy library's files come from: a folder in a
// Transfers location (an SFTP or ssh host, an rclone remote, a cluster),
// which Studio copies into the library's own folder, builds like a folder
// on this computer, and keeps in step (docs/LIBRARIES.md, Copies of a
// location).
type CopyOf struct {
	// Location is the Transfers location id; Path the folder in it, "" for
	// its top.
	Location string `json:"location"`
	Path     string `json:"path"`
	// Label is the location's label when the library was added, for
	// messages once the location is renamed or gone.
	Label string `json:"label,omitempty"`
	// Every is how often Studio looks for changes, in minutes; 0 only when
	// asked.
	Every int `json:"every"`
}

// CopyEvery is the choices of CopyOf.Every, in minutes.
var CopyEvery = []int{0, 5, 15, 60, 360, 1440}

// DefaultCopyEvery is a new copy library's CopyOf.Every.
const DefaultCopyEvery = 15

// CopyState is what the last look at a copy library's location found
// (INDEX_BASE/libraries/<id>/copy.json).
type CopyState struct {
	// CheckedAt is when Studio last finished looking for changes.
	CheckedAt *string `json:"checkedAt"`
	// ChangedAt, Transfer, Files and Deleted are the last look that found
	// changes: when it ended, its transfer, the files it brought and the
	// files it removed.
	ChangedAt *string `json:"changedAt"`
	Transfer  *string `json:"transfer"`
	Files     int     `json:"files"`
	Deleted   int     `json:"deleted"`
	// Error is why the last look failed; nil when it did not.
	Error *string `json:"error"`
	// SourceEmpty: the last look found the location's folder with no files
	// while the copy had Kept, and sent and deleted nothing.
	SourceEmpty bool `json:"sourceEmpty,omitempty"`
	Kept        int  `json:"kept,omitempty"`
	// Look is the Update now look this state is from, as its answer named
	// it; empty for a timed look and a build's. A page asks about emptying
	// the copy only where its own press's look found the folder empty.
	Look string `json:"look,omitempty"`
}

// BucketOf is where a bucket library's listing comes from: an ACTIVATE
// bucket or a folder in one, read with its owner's own pw sign-in, or a
// folder (a bucket, or a prefix in one) of an rclone remote in Transfers.
// Studio indexes the listing alone and reads an object only when it is
// opened (docs/LIBRARIES.md, Buckets). The library has no folder on this
// host.
type BucketOf struct {
	// Location is the ACTIVATE bucket's URI (pw://<namespace>/<bucket>), or
	// the Transfers location id (rclone:<remote>). Path is the prefix in
	// that bucket, or the bucket and prefix in that remote.
	Location string `json:"location"`
	Path     string `json:"path"`
	// Label is the location's label when the library was added.
	Label string `json:"label,omitempty"`
	// CSP, Region, Store and Account are where an ACTIVATE bucket is kept,
	// as the platform said when it was added: its cloud, the region there,
	// the bucket's own name there, and an Azure container's storage
	// account. No credential is ever kept with them.
	CSP     string `json:"csp,omitempty"`
	Region  string `json:"region,omitempty"`
	Store   string `json:"store,omitempty"`
	Account string `json:"account,omitempty"`
	// Endpoint is another address to ask the store at (a VPC endpoint), as
	// the person gave it; "" for the store's own.
	Endpoint string `json:"endpoint,omitempty"`
	// Every is how often Studio lists it again, in minutes; 0 only when
	// asked.
	Every int `json:"every"`
	// Text is whether Studio reads the text of the objects after each
	// listing (docs/LIBRARIES.md, Reading text from a bucket): off until
	// asked, since each object read is a request and its bytes leave the
	// store.
	Text bool `json:"text"`
	// Fsid names the bucket's records in a spread tree; set at the first
	// text pass (libapi.BucketFsid).
	Fsid string `json:"fsid,omitempty"`
}

// PW reports whether it is an ACTIVATE bucket.
func (b *BucketOf) PW() bool { return b != nil && strings.HasPrefix(b.Location, "pw://") }

// BucketTextMax is the largest object a bucket library's text pass reads;
// a larger one is left unread.
const BucketTextMax = 100 << 20

// BucketText is what the last text pass of a bucket library did.
type BucketText struct {
	// At is when it ended.
	At string `json:"at"`
	// Read counts the objects it read, by outcome (text, empty, skipped,
	// changed, missing, failed); Bytes their size, Requests the GET
	// requests that took (one an object).
	Read     map[string]int64 `json:"read"`
	Bytes    int64            `json:"bytes"`
	Requests int64            `json:"requests"`
	Seconds  float64          `json:"seconds"`
	// Files is how many objects of the library have text now.
	Files int64 `json:"files"`
	// Rate is the bytes a second of the last pass that read at least a
	// megabyte, kept by passes that read less; 0 before one.
	Rate float64 `json:"rate"`
	// Missing says what was not read for want of a helper program.
	Missing []string `json:"missing"`
	// Stopped is set when it was stopped before the end; the next pass
	// goes on from there.
	Stopped bool `json:"stopped,omitempty"`
	// Error is why it failed; nil when it did not.
	Error *string `json:"error"`
}

// BucketEvery is the choices of BucketOf.Every, in minutes. Each listing
// is a request for every 1,000 objects, so the shortest is an hour.
var BucketEvery = []int{0, 60, 360, 1440}

// DefaultBucketEvery is a new bucket library's BucketOf.Every.
const DefaultBucketEvery = 1440

// BucketState is what the last listing of a bucket library found
// (INDEX_BASE/libraries/<id>/bucket.json).
type BucketState struct {
	// ListedAt is when the last listing that was indexed ended.
	ListedAt *string `json:"listedAt"`
	// Objects, Bytes and Folders are what it held; Skipped the entries the
	// index cannot hold (a path past GUFI's limit, a name "." or "..").
	Objects int64 `json:"objects"`
	Bytes   int64 `json:"bytes"`
	Folders int64 `json:"folders"`
	Skipped int64 `json:"skipped"`
	// Requests is the list requests the listing took. Of an rclone remote
	// it is an estimate (an object store answers up to 1,000 keys a
	// request); of an ACTIVATE bucket read directly, the count, and of one
	// listed by the pw CLI, its runs, one a folder.
	Requests int64 `json:"requests"`
	// Provider is the s3 provider rclone's configuration names (AWS,
	// Minio, Ceph, ...), or an ACTIVATE bucket's cloud; "" when not known.
	Provider string `json:"provider"`
	// Route is how an ACTIVATE bucket was listed: "direct" (its store, with
	// the bucket's short-term token) or "pw" (the pw CLI), and RouteWhy why
	// it was not direct.
	Route    string `json:"route,omitempty"`
	RouteWhy string `json:"routeWhy,omitempty"`
	// TriedAt is when the last listing that failed ended; nil once one
	// succeeds.
	TriedAt *string `json:"triedAt,omitempty"`
	// Waits is set when a listing is due and waits for its owner, who has
	// no sign-in kept here, to open the Studio.
	Waits bool `json:"waits,omitempty"`
	// Seconds is how long the listing took.
	Seconds float64 `json:"seconds"`
	// Error is why the last listing failed; nil when it did not.
	Error *string `json:"error"`
	// TextPass is what the last text pass did; nil before the first.
	TextPass *BucketText `json:"textPass,omitempty"`
}

// Def is a library as stored (LibraryDef).
type Def struct {
	ID          string       `json:"id"`
	Label       string       `json:"label,omitempty"`
	IndexRoot   string       `json:"indexRoot"`
	SourceRoot  *string      `json:"sourceRoot"`
	Build       *LocalBuild  `json:"build,omitempty"`
	ReadThrough *ReadThrough `json:"readThrough,omitempty"`
	CopyOf      *CopyOf      `json:"copyOf,omitempty"`
	Bucket      *BucketOf    `json:"bucket,omitempty"`
	// Write: the person chose Read and write for a library built here of a
	// folder on this computer (WriteChoice). It counts only where that
	// choice is offered; anywhere else, and with sign-in on, it is read
	// only whatever this says. An older Studio ignores it.
	Write bool `json:"write,omitempty"`
	// Owner is the person whose bucket library it is, on a Studio where
	// people sign in (owned.go); "" for the Studio's own. It comes from the
	// folder the definition is in, never from the definition.
	Owner string `json:"-"`
}

// Library is a mounted library, as every module sees it.
type Library struct {
	// ReadOnlyWhy: see PublicLibrary.
	ReadOnlyWhy string `json:"-"`
	// AddOnly: see PublicLibrary.
	AddOnly   bool `json:"-"`
	ID        string
	Label     string
	IndexRoot string
	// SourceRoot is where the files are, when reachable from this host.
	SourceRoot string
	// Folder is where the files of a library of the viewer's own are, as
	// they named it, on its computer.
	Folder    string `json:"-"`
	CacheRoot string
	Build     *LocalBuild
	// Meaning and Depth are set for a library the Studio builds; "" for an
	// index it only reads.
	Meaning  string
	Depth    string
	Writable bool
	Primary  bool
	Pinned   bool
	Caps     Caps
	// VectorsUnknown: a library on another system whose vectors were never
	// looked for; Caps.Vectors false then means unknown.
	VectorsUnknown bool
	// ExtText: an index that keeps its text in GUFI's common external
	// databases alone, with no words table in any folder, and
	// ExtVectorsOnly its vectors likewise, with no gvec: a walk reads the
	// shards and sends nothing to the Studio's tables. Set for a library the
	// Studio converted on another system (UserDef.Ext), and for any other
	// index from what its probe found (Caps.ExtTextOnly, ExtVectorsOnly, or
	// UserDef.ExtFound for one on another system).
	ExtText, ExtVectorsOnly bool
	// ExtCounting: an index on another system whose whole-tree count ran
	// long at its connection test and goes on in the background
	// (ExtFound.Partial). What it holds is known from its top levels alone,
	// so it is read both ways, the external databases in every folder and
	// the Studio's tables where a folder has them, and never taken to lack
	// text or vectors.
	ExtCounting bool
	// Site is the system a user's own library lives on. Over plain ssh it
	// is user@host as ssh reaches it once that is known, with no port, and
	// no ssh:// in front.
	Site string
	// SSHSite is the site of a user's library over plain ssh as its owner
	// typed it (remote.SSHSite), with its port and options: what a person
	// is told, and what a command for a terminal is made from. "" for a
	// cluster.
	SSHSite     string
	Format      *FormatRecord
	ReadThrough *ReadThrough
	// CopyOf is set for a copy library: SourceRoot is its copy here.
	CopyOf *CopyOf
	// Bucket is set for a bucket library: its index is here, its objects
	// are read from the remote one at a time.
	Bucket *BucketOf
	// Owner is the person whose own bucket library it is (Def.Owner).
	Owner string
	// WriteChoice is set for a library built here of a folder on this
	// computer on a Studio nobody signs in to; Local is that it is written
	// here now (kb.LocalFiles).
	WriteChoice *WriteChoice
	Local       bool
	// Missing is the folder of a library built here of a folder on this
	// computer, where it is not there now (moved, renamed or deleted, or on
	// a drive that is not connected); "" where it is.
	Missing string
	// NotMade is the main folder where it is not there and was never
	// indexed (not mainGone): nothing was lost, it stays writable, and its
	// first write makes it. "" where it is there, or Missing says it.
	NotMade string
	// Empty is the folder of a library built here, or the main folder,
	// where the last sync found nothing at all in it and kept the index as
	// it was (index.HoldOf); "" otherwise. EmptyOther: it was another
	// folder than the one indexed, so nothing is written in it (HeldWhy).
	Empty      string
	EmptyOther bool
	// HeldFolders are the folders in it a sync keeps as the last pass
	// indexed them (LocalBuild.HeldFolders), by their full paths.
	HeldFolders []string
	// HeldWhy is why nothing is written in its folder now (heldWhy): the
	// folder found empty and another than the one indexed, or the main
	// folder not there. Writable is false then, whatever the person chose;
	// ReadOnlyWhy keeps the reasons that are of the person or the library.
	HeldWhy string
	// Space: written as the viewer (their own space, or a folder shared
	// with them for writing).
	Space bool
	// Mine: a library the viewer built on one of their systems, written
	// as them through the same path as a space (UserDef.Mine).
	Mine bool
	// Own: Mine, over a folder the viewer's account owns, so they can share
	// it (UserDef.Own).
	Own bool
	// SharedFrom is the account that shared the folder, for a library made
	// from someone else's share.
	SharedFrom string
	// Access is what the library is and how the viewer reaches it
	// (access.go); set for every library listed.
	Access Access
	// DefaultLabel is the name it has when nobody has named it (names.go);
	// OwnerLabel the one everyone else sees, set where the viewer's own
	// name hides it; NameSeenBy who sees a name the viewer gives it.
	DefaultLabel string
	OwnerLabel   string
	NameSeenBy   string
	// NameBase is the name the viewer sees once their name is cleared.
	NameBase    string
	sharedLabel string
}

// Remote reports whether the library is on another system.
func (l *Library) Remote() bool {
	return len(l.IndexRoot) >= len(RemotePrefix) && l.IndexRoot[:len(RemotePrefix)] == RemotePrefix
}

// BuildProgress is how far a build has got.
type BuildProgress struct {
	Phase   string  `json:"phase"`
	Done    int64   `json:"done"`
	Total   int64   `json:"total"`
	Current *string `json:"current"`
}

// PublicLibrary is the shape every viewer's config sees (publicLibrary).
type PublicLibrary struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Primary    bool    `json:"primary"`
	Writable   bool    `json:"writable"`
	Pinned     bool    `json:"pinned"`
	Source     bool    `json:"source"`
	Caps       Caps    `json:"caps"`
	Site       *string `json:"site"`
	Meaning    *string `json:"meaning"`
	Depth      *string `json:"depth"`
	FormatNote *string `json:"formatNote"`
	Space      bool    `json:"space,omitempty"`
	Mine       bool    `json:"mine,omitempty"`
	Own        bool    `json:"own,omitempty"`
	// FullExport: the viewer may run a full query export of this library
	// (every matching row, kept where the query runs or downloaded): a
	// Studio's administrators, a library's owner, or everyone where the
	// Studio's setting says so.
	FullExport bool `json:"fullExport,omitempty"`
	// FullDownload: a full export may also be sent to the viewer's computer,
	// only on a Studio nobody signs in to, so the computer is the operator's.
	FullDownload bool   `json:"fullDownload,omitempty"`
	SharedFrom   string `json:"sharedFrom,omitempty"`
	// FromBucket: its files are objects read from a bucket one at a time.
	FromBucket bool `json:"fromBucket,omitempty"`
	// Host is the cluster a library in a folder on this server is on, by
	// name, where the Studio knows the cluster it runs beside, so it is
	// named as a library on a remote system is.
	Host *string `json:"host,omitempty"`
	// Access: where it is, whose account reads it, whether the viewer may
	// write in it, and whether its index was built or connected.
	Access Access `json:"access"`
	// ReadOnlyWhy is why the viewer may not change a library others may:
	// the main library for a signed-in person on a shared Studio, or a
	// library of theirs that another account could send a write out of.
	ReadOnlyWhy string `json:"readOnlyWhy,omitempty"`
	// AddOnly: the viewer may add new files and folders, though the
	// library is read only for them otherwise (the main library on a
	// shared Studio for everyone who signs in, unless Settings keeps it
	// to its administrators). Nothing there is written over.
	AddOnly bool `json:"addOnly,omitempty"`
	// DefaultLabel is its name when nobody has named it; OwnerLabel the
	// name everyone else sees, where the viewer's own name hides it;
	// NameSeenBy who sees a name the viewer gives it: everyone, the
	// people it is shared with as well, or the viewer alone.
	DefaultLabel string `json:"defaultLabel,omitempty"`
	OwnerLabel   string `json:"ownerLabel,omitempty"`
	NameSeenBy   string `json:"nameSeenBy,omitempty"`
	// NameBase is the name it is shown by once the viewer's name for it is
	// cleared: its own, or the one everyone else sees.
	NameBase string `json:"nameBase,omitempty"`
	// AssistantWhy, on the shared library while the assistant does not read
	// it for the viewer (foldergate.AssistantWhy): the line the empty chat
	// shows where it would read it.
	AssistantWhy string `json:"assistantWhy,omitempty"`
	// ClosedWhy, on the shared library while it follows its folders'
	// permissions (foldergate.PagesWhy): what each page part closed to the
	// viewer says before anything is tried, by part.
	ClosedWhy map[string]string `json:"closedWhy,omitempty"`
	// WriteChoice: a library built here of a folder on this computer, on a
	// Studio nobody signs in to, which may be made Read and write (or is),
	// and why it cannot be where it cannot.
	WriteChoice *WriteChoice `json:"writeChoice,omitempty"`
	// Missing is the library's folder on this computer where it is not
	// there any more: its sync waits, and nothing in it is written, until it
	// is put back or the library is removed.
	Missing string `json:"missing,omitempty"`
	// NotMade is the main library's folder where it is not there and was
	// never indexed: it stays writable and its first write makes it. The
	// page reads the folder's details again once this goes.
	NotMade string `json:"notMade,omitempty"`
	// Empty is the library's folder where the last sync found nothing at
	// all in it, most likely a drive not connected: the index is kept as
	// it was until the folder has files again, or Rebuild empties it.
	Empty string `json:"empty,omitempty"`
	// EmptyOther: that folder is another than the one indexed, so its
	// drive is most likely not connected, and nothing is written in it.
	EmptyOther bool `json:"emptyOther,omitempty"`
	// HeldFolders are the folders in it a sync keeps as the last pass
	// indexed them, by their full paths: a line on its card.
	HeldFolders []string `json:"heldFolders,omitempty"`
	// HeldWhy is why nothing is written in its folder now, where a sync
	// holds it (Library.HeldWhy): what the pages say where they would
	// otherwise call it read only.
	HeldWhy string `json:"heldWhy,omitempty"`
	// Folder is the folder its files are in, where another library the
	// viewer sees has its name and the viewer may know the folder: the
	// chat's Scope menu tells the two apart by it.
	Folder string `json:"folder,omitempty"`
}

func ptr[T any](v T) *T { return &v }

func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Public is publicLibrary.
func Public(l Library) PublicLibrary {
	return PublicLibrary{ID: l.ID, NotMade: l.NotMade, Label: l.Label, Primary: l.Primary, Writable: l.Writable, Pinned: l.Pinned,
		Source: l.SourceRoot != "" || l.Site != "", Caps: l.Caps, Site: strOrNil(l.Site), Meaning: strOrNil(l.Meaning),
		Depth: strOrNil(l.Depth), FormatNote: FormatNote(l.Format), Space: l.Space, Mine: l.Mine, Own: l.Own, SharedFrom: l.SharedFrom, FromBucket: l.Bucket != nil,
		Host: localHost(l), Access: accessOf(l), ReadOnlyWhy: l.ReadOnlyWhy, AddOnly: l.AddOnly,
		DefaultLabel: l.DefaultLabel, OwnerLabel: l.OwnerLabel, NameSeenBy: l.NameSeenBy, NameBase: l.NameBase, WriteChoice: l.WriteChoice, Missing: l.Missing, Empty: l.Empty, EmptyOther: l.EmptyOther, HeldFolders: l.HeldFolders, HeldWhy: l.HeldWhy}
}

// ReadOnlyFor is l as a viewer who may not change it sees it, and why.
func ReadOnlyFor(l Library, why string) Library {
	l.Writable = false
	l.ReadOnlyWhy = why
	if l.Access.Where != "" {
		l.Access.Write = false
	}
	return l
}

// accessOf is l.Access, worked out for a library listed without it.
func accessOf(l Library) Access {
	if l.Access.Where != "" {
		return l.Access
	}
	return localAccess(l)
}

// localHost is the home cluster's name for a library in a folder here: no
// remote site and no bucket.
func localHost(l Library) *string {
	if l.Site != "" || l.Bucket != nil {
		return nil
	}
	return strOrNil(remote.ShortName(HomeCluster()))
}

// PublicReadThroughView is what Settings shows of a read-through host.
type PublicReadThroughView struct {
	Destination string  `json:"destination"`
	Port        *int    `json:"port"`
	SSHOptions  *string `json:"sshOptions"`
	Root        *string `json:"root"`
}

// PublicReadThrough is publicReadThrough.
func PublicReadThrough(rt *ReadThrough) *PublicReadThroughView {
	if rt == nil {
		return nil
	}
	v := &PublicReadThroughView{Destination: rt.Destination, Port: rt.Port, Root: rt.Root}
	if len(rt.SSHOptions) > 0 {
		v.SSHOptions = ptr(joinSpace(rt.SSHOptions))
	}
	return v
}

func joinSpace(a []string) string {
	s := ""
	for i, x := range a {
		if i > 0 {
			s += " "
		}
		s += x
	}
	return s
}

// UnreadFile is a file a pass could not read: its path below the library's
// folder, and why in a few plain words (extract.Unread).
type UnreadFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// PublicBuild is what Settings shows of a build.
type PublicBuild struct {
	IndexDir string         `json:"indexDir"`
	Managed  bool           `json:"managed"`
	State    string         `json:"state"`
	Error    *string        `json:"error"`
	BuiltAt  *string        `json:"builtAt"`
	Files    *int64         `json:"files"`
	Dirs     *int64         `json:"dirs"`
	Progress *BuildProgress `json:"progress"`
	BuildNotes
	// Cloud: the folder is in a cloud storage provider's folder, whose
	// files can be online only (dataless.CloudFolder).
	Cloud bool `json:"cloud,omitempty"`
}

// SettingsLibrary is a library as Settings shows it (settingsLibrary).
type SettingsLibrary struct {
	PublicLibrary
	IndexRoot   string                 `json:"indexRoot"`
	SourceRoot  *string                `json:"sourceRoot"`
	ReadThrough *PublicReadThroughView `json:"readThrough"`
	Build       *PublicBuild           `json:"build,omitempty"`
	CopyOf      *PublicCopyOf          `json:"copyOf,omitempty"`
	Bucket      *PublicBucket          `json:"bucket,omitempty"`
	// RemoveWhy is why the viewer may not remove it: one of the
	// deployment's libraries on a Studio with sign-in, for a person who
	// does not administer it.
	RemoveWhy string `json:"removeWhy,omitempty"`
	// Unreadable is what search says of the folders in it its last pass
	// could not read (Registry.DeniedText), "" for none.
	Unreadable string `json:"unreadable,omitempty"`
	// Overlap is, for a library built here of a folder on this computer,
	// the other libraries here its folder is in or holds, as Add a library
	// said them (libapi's overlaps).
	Overlap []Overlap `json:"overlap,omitempty"`
}

// Overlap is a library here whose folder holds a folder, is inside it, or
// is it.
type Overlap struct {
	Library string `json:"library"`
	Label   string `json:"label"`
	// Path is the folder in that library, "" for its own folder; In is
	// whether the folder is inside it (else it holds it).
	Path string `json:"path"`
	In   bool   `json:"in"`
	Text string `json:"text"`
}

// PublicCopyOf is what Settings shows of a copy library: where its files
// come from, how often Studio looks, what the last look found, whether a
// look is running now, and its transfer once it has one.
type PublicCopyOf struct {
	CopyOf
	CopyState
	Looking bool    `json:"looking"`
	Running *string `json:"running"`
	// Which is what the location is and its computer, where another place
	// has its name too (transfers.Named).
	Which string `json:"which,omitempty"`
}

// PublicBucket is what Settings shows of a bucket library: where its
// listing comes from, how often Studio lists it, what the last listing
// found, and whether one is running now.
type PublicBucket struct {
	BucketOf
	BucketState
	Listing bool `json:"listing"`
	// Reading is set while the objects' text is being read.
	Reading bool `json:"reading"`
}
