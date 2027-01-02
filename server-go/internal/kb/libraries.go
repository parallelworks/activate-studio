package kb

import (
	"encoding/json"
	"errors"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// PrimaryID is the main library's id.
const PrimaryID = "kb"

// All names every library at once.
const All = "all"

// Library is what the file routes need of libraries.ts's Library: where its
// files and caches are, and whether they may be changed.
type Library struct {
	ID         string
	Label      string
	IndexRoot  string
	SourceRoot string // "" when its files are not on this host
	CacheRoot  string // a built library's extracted text; "" for the main cache
	Writable   bool
	Primary    bool
	Pinned     bool
	// Indexed is caps.index: a db.db at the index root.
	Indexed bool
	// ReadThrough is set when the library names another host for its
	// originals (originals.ts).
	ReadThrough bool
	// Site is the system a viewer's own library lives on; "" for one here.
	Site string
	// SSHSite is Site over plain ssh as its owner typed it, with its port
	// (libraries.Library.SSHSite): the name it is shown by.
	SSHSite string
	// Space: the viewer's own space, whose files are read and written as
	// them through SpaceFiles.
	Space bool
	// Mine: a library the viewer built on one of their systems, read and
	// written as them through SpaceFiles as a space is.
	Mine bool
	// SharedFrom is who shared a space's folder with the viewer; "" for
	// the viewer's own space and for every other library.
	SharedFrom string
	// AsPerson: the shared library as the person reads it, while it
	// follows its folders' permissions: on Site, through their session,
	// with nothing of it read on this host (internal/foldergate).
	AsPerson bool
	// Bucket: its index is here and its files are objects in a bucket,
	// listed from the index and read one at a time.
	Bucket bool
	// ReadOnlyWhy is why the library is read only for this request when
	// that is the viewer and not the library: the main library for a
	// signed-in person who does not administer the Studio.
	ReadOnlyWhy string
	// AddOnly: the person may add new files and folders here, though not
	// change what is there (the main library, mainlib); ReadOnlyWhy then
	// says why the rest is refused.
	AddOnly bool
	// Owned: a person's own bucket library (libraries.Library.Owner), in
	// nobody else's list.
	Owned bool
	// Local: a library built here of a folder on this computer, which the
	// person chose to write in, on a Studio nobody signs in to: written
	// through LocalFiles, never through the main library's Files.
	Local bool
	// Held: its folder is held by a sync (LocalHooks.Held), and ReadOnlyWhy
	// is the hold's sentence, which a refusal gives alone: the library is
	// not read only, its folder is empty or not there.
	Held bool
}

// Elsewhere: the library's files are not on this host, so they are
// listed, read and fetched through LibraryResolver.
func (l Library) Elsewhere() bool { return l.ReadThrough || l.Site != "" || l.Bucket || l.AsPerson }

// libraryDef is an entry of STUDIO_LIBRARIES or INDEX_BASE/libraries.json.
type libraryDef struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	IndexRoot  string  `json:"indexRoot"`
	SourceRoot *string `json:"sourceRoot"`
	Build      *struct {
		CacheRoot *string `json:"cacheRoot"`
	} `json:"build"`
	ReadThrough json.RawMessage `json:"readThrough"`
	Bucket      json.RawMessage `json:"bucket"`
}

var libraryIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Libraries reads the libraries this host has: the main one, those the
// deployment pins (STUDIO_LIBRARIES) and those added in Settings
// (INDEX_BASE/libraries.json, read again when it changes). A viewer's own
// libraries on their clusters (userLibraries.ts) are not here: their
// files are reached over ssh, which Node still does; Has says whether a
// viewer has any.
type Libraries struct {
	Roots Roots
	// Pinned is STUDIO_LIBRARIES.
	Pinned string
	// Label is the main library's label (effectiveSettings().kbLabel).
	Label func() string
	// AuthEnabled is whether people sign in, which decides whose a
	// viewer's own libraries are (ownerOf).
	AuthEnabled bool

	mu    sync.Mutex
	stamp string
	added []libraryDef
}

func (l *Libraries) file() string { return filepath.Join(l.Roots.IndexBase, "libraries.json") }

func (l *Libraries) loadAdded() []libraryDef {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.file()
	stamp := fileStamp(f)
	if stamp == l.stamp && l.added != nil {
		return l.added
	}
	b, err := os.ReadFile(f)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// Read again at the next use: a mode put right leaves the stamp.
		stamp = ""
	}
	l.stamp = stamp
	l.added = parseDefs(b)
	return l.added
}

func parseDefs(b []byte) []libraryDef {
	var raw []json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return []libraryDef{}
	}
	out := []libraryDef{}
	for _, r := range raw {
		var d libraryDef
		if json.Unmarshal(r, &d) != nil {
			continue
		}
		// isDef: a string id that fits and a non-empty index root.
		var probe map[string]any
		json.Unmarshal(r, &probe)
		if _, ok := probe["id"].(string); !ok || !libraryIDRe.MatchString(d.ID) {
			continue
		}
		if s, ok := probe["indexRoot"].(string); !ok || s == "" {
			continue
		}
		out = append(out, d)
	}
	return out
}

func (l *Libraries) primary() Library {
	label := ""
	if l.Label != nil {
		label = l.Label()
	}
	if label == "" {
		label = settings.MainLabelFor(l.AuthEnabled)
	}
	return withHeld(Library{ID: PrimaryID, Label: label, IndexRoot: l.Roots.GufiIndex, SourceRoot: l.Roots.KBRoot,
		Writable: true, Primary: true, Pinned: true, Indexed: true})
}

func fromDef(d libraryDef, pinned bool) Library {
	abs := jsResolve(d.IndexRoot, "")
	label := d.Label
	if label == "" {
		label = filepath.Base(abs)
	}
	if label == "" || label == "/" {
		label = d.ID
	}
	lib := Library{ID: d.ID, Label: label, IndexRoot: abs, Pinned: pinned, Indexed: exists(filepath.Join(abs, "db.db"))}
	if d.SourceRoot != nil && *d.SourceRoot != "" {
		lib.SourceRoot = jsResolve(*d.SourceRoot, "")
	}
	if d.Build != nil && d.Build.CacheRoot != nil {
		lib.CacheRoot = *d.Build.CacheRoot
	}
	if rt := strings.TrimSpace(string(d.ReadThrough)); rt != "" && rt != "null" {
		lib.ReadThrough = true
	}
	if b := strings.TrimSpace(string(d.Bucket)); b != "" && b != "null" {
		lib.Bucket = true
		if BucketWritable != nil {
			lib.Writable, lib.ReadOnlyWhy = BucketWritable(d.ID)
		}
	}
	if !pinned && !lib.Bucket && !lib.ReadThrough && lib.SourceRoot != "" && localWritable(d.ID) {
		lib.Writable, lib.Local = true, true
	}
	return withHeld(lib)
}

// localWritable says whether a library added here (by id) is one the
// person writes in (Library.Local): LocalHooks.Writable.
func localWritable(id string) bool {
	h := hooks()
	return h.Writable != nil && h.Writable(id)
}

// BucketWritable says whether the Library may write in a bucket library
// of this host, and why not (internal/libapi); nil, and none may be.
var BucketWritable func(id string) (bool, string)

// List is listLibraries without the viewer's own: the main library first,
// then the pinned, then those added in Settings, each id once.
func (l *Libraries) List() []Library {
	seen := map[string]bool{PrimaryID: true}
	out := []Library{l.primary()}
	pinned := parseDefs([]byte(l.Pinned))
	for _, group := range []struct {
		defs   []libraryDef
		pinned bool
	}{{pinned, true}, {l.loadAdded(), false}} {
		for _, d := range group.defs {
			if seen[d.ID] {
				continue
			}
			seen[d.ID] = true
			out = append(out, fromDef(d, group.pinned))
		}
	}
	return out
}

// Get is getLibrary for a library this host has: ok false when the id is
// not one of them (a viewer's own library, or none, which Node answers).
// "all" is refused as getLibrary refuses it.
func (l *Libraries) Get(id string) (Library, bool, error) {
	want := foldergate.FindID(id)
	if strings.ToLower(want) == All {
		return Library{}, false, Error(400, "This action works in one library at a time, and the items are in more than one (All libraries is selected).")
	}
	for _, lib := range l.List() {
		if lib.ID == want {
			return lib, true, nil
		}
	}
	return Library{}, false, nil
}

// ScopeAll is scopeLibraries('all') without the viewer's own libraries:
// those with an index, and the main one always.
func (l *Libraries) ScopeAll() []Library {
	out := []Library{}
	for _, lib := range l.List() {
		if lib.Indexed || lib.Primary {
			out = append(out, lib)
		}
	}
	return out
}

// RequireAddable is the guard of a request that only adds new files or
// folders (upload, upload from a URL, new folder, copy): RequireWritable,
// or a library that takes additions from this person (AddOnly), where
// nothing is written over.
func RequireAddable(lib Library) error {
	if lib.AddOnly && lib.Primary && lib.Site == "" && !lib.Space && !lib.Mine {
		return nil
	}
	return RequireWritable(lib)
}

// NoReplace is the refusal of an added file whose name is taken in the
// main library, for a person who may only add there.
const NoReplace = "%s is already in the main library, and only its administrators replace what is there. Give yours another name, or add it to another folder."

// RequireWritable is the guard every mutation runs.
func RequireWritable(lib Library) error {
	// This module's own file operations work in this host's folders only;
	// a library on another system is written through SpaceFiles or not at
	// all.
	if lib.ReadOnlyWhy != "" {
		return Error(403, "%s", lib.ReadOnlyWhy)
	}
	if !lib.Writable || lib.Site != "" || lib.Space || lib.Mine || lib.Bucket || lib.Local {
		return Error(403, "%s is read only", lib.Label)
	}
	return nil
}

func readFileOr(f string) []byte {
	b, err := os.ReadFile(f)
	if err != nil {
		return nil
	}
	return b
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// AsViewer: the Library reads and writes the library's files as the viewer
// through SpaceFiles (a space, a folder shared with them, or one of their
// own libraries on another system).
func (l Library) AsViewer() bool { return l.Space || l.Mine }

// WrittenThrough: the Library writes the library's files through a SpaceFS
// as the viewer: AsViewer, the viewer's own bucket library, written in
// its bucket with their own sign-in (BucketFiles), or a library built
// here that the person writes in (LocalFiles).
func (l Library) WrittenThrough() bool {
	return l.AsViewer() || l.Bucket && l.Writable || l.Local && l.Writable
}

// FilesOf is the SpaceFS a library's writes go through, nil when none.
func FilesOf(l Library) SpaceFS {
	switch {
	case l.Bucket:
		return BucketFiles
	case l.Local:
		if LocalFiles == nil {
			return nil
		}
		return LocalFiles
	}
	return SpaceFiles
}

// TextOf is the TextFS a library's text is edited through, nil when none.
func TextOf(l Library) TextFS {
	switch {
	case l.Bucket:
		return BucketText
	case l.Local:
		if LocalFiles == nil {
			return nil
		}
		return LocalFiles
	}
	return SpaceText
}
