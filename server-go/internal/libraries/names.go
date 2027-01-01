package libraries

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Library names (docs/LIBRARIES.md, Names). A library's name is a label
// only: its id, its index root, its kb.StateKey and everything kept under
// them (labels, index settings, saved queries, links, chats that name it)
// stay as they are when it is renamed. What a name is kept in:
//
//   - The main library's name is the kbLabel setting, which its
//     administrators set (and the one person of a Studio without sign-in).
//   - A deployment library's (pinned or added in Settings) is in
//     INDEX_BASE/library-names.json, by id, set by the same people.
//   - Everything else a person names is in their own folder,
//     INDEX_BASE/users/<hash>/library-names.json, by the library's
//     StateKey: the name of a library of theirs, and their private name for
//     one that is someone else's (the main library, a deployment library, a
//     folder shared with them). Their folder is theirs alone (PrivateDir),
//     so one person's names never reach another, and two people's libraries
//     with one id never share a name.
//
// A folder shared whole is shown to the people it is shared with by its
// owner's name for it, so a rename by the owner reaches them, unless they
// keep a name of their own for it.

// MaxNameLen is the longest name, in characters, as Add keeps labels.
const MaxNameLen = 60

// Who sees a library's name: everyone who sees the library, the people a
// library of the person's is shared with as well, or the person alone.
const (
	NameSeenByEveryone = "everyone"
	NameSeenByShared   = "shared"
	NameSeenByYou      = "you"
)

type namesFile struct {
	stamp string
	m     map[string]string
}

type namesStore struct {
	mu    sync.Mutex
	files map[string]namesFile
	// shareSource is where a folder shared with a person comes from
	// (userlibs' shares.json): its owner, the owner's library, the folder in
	// it ("" for all of it) and the owner's account.
	shareSource func(shareID string) (owner, space, rel, account string, ok bool)
}

func (r *Registry) deploymentNamesFile() string {
	return filepath.Join(r.o.IndexBase, "library-names.json")
}

func (r *Registry) personNamesFile(owner string) string {
	return r.namesFileOfHash(ownerHash(owner))
}

func (r *Registry) namesFileOfHash(hash string) string {
	return filepath.Join(r.o.IndexBase, "users", hash, "library-names.json")
}

// readNames is the names in file, read again when it changes on disk.
func (r *Registry) readNames(file string) map[string]string {
	r.names.mu.Lock()
	defer r.names.mu.Unlock()
	st := fileStamp(file)
	if f, ok := r.names.files[file]; ok && f.stamp == st {
		return f.m
	}
	m := map[string]string{}
	b, err := unread.Read(r.o.IndexBase, file, false, unread.Object)
	if err != nil {
		// Read again at the next use: a mode put right leaves the stamp.
		st = ""
	}
	if b != nil {
		var raw map[string]any
		if json.Unmarshal(b, &raw) == nil {
			for k, v := range raw {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					m[k] = s
				}
			}
		}
	}
	if r.names.files == nil {
		r.names.files = map[string]namesFile{}
	}
	r.names.files[file] = namesFile{stamp: st, m: m}
	return m
}

// writeName sets key's name in file, or removes it for "": never over a
// file that cannot be read (internal/unread).
func (r *Registry) writeName(file, key, name string, private bool) error {
	r.names.mu.Lock()
	defer r.names.mu.Unlock()
	m := map[string]any{}
	b, err := unread.ForChange(r.o.IndexBase, file, unread.Object)
	if err != nil {
		return err
	}
	if b != nil {
		json.Unmarshal(b, &m)
	}
	if m == nil {
		m = map[string]any{}
	}
	if name == "" {
		delete(m, key)
	} else {
		m[key] = name
	}
	b, err = marshalJS(m, "  ")
	if err != nil {
		return err
	}
	if private {
		if err := PrivateDir(filepath.Join(r.o.IndexBase, "users")); err != nil {
			return err
		}
		if err := PrivateDir(filepath.Dir(file)); err != nil {
			return err
		}
		return writeAtomicMode(file, b, 0o600)
	}
	return writeAtomic(file, b)
}

// SetShareSource says where a folder shared with a person comes from, so
// it is shown by its owner's name for it.
func (r *Registry) SetShareSource(fn func(shareID string) (owner, space, rel, account string, ok bool)) {
	r.names.shareSource = fn
}

// CleanName is a name as it is kept: spaces at its ends and control
// characters gone, and at most MaxNameLen characters.
func CleanName(s string) (string, error) {
	s = strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f {
			return ' '
		}
		return c
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > MaxNameLen {
		return "", apierr.New(400, "A library's name is at most %d characters.", MaxNameLen)
	}
	return s, nil
}

// ownerLabelOfShared is the name the owner of a folder shared whole gives
// it, as the person it is shared with is shown it; "" where the owner has
// not named it, or only part of it is shared.
func (r *Registry) ownerLabelOfShared(d UserDef) string {
	if d.Shared == nil || r.names.shareSource == nil {
		return ""
	}
	owner, space, rel, account, ok := r.names.shareSource(d.Shared.ShareID)
	if !ok || rel != "" || owner == "" {
		return ""
	}
	n := r.readNames(r.personNamesFile(owner))[kb.StateKey(space, RemoteRootOf(owner, space))]
	if n == "" {
		return ""
	}
	if account == "" {
		return n
	}
	return n + " (" + account + ")"
}

// OwnName is the name owner gave a library of theirs on a system, "" for
// none.
func (r *Registry) OwnName(owner, id string) string {
	if owner == "" {
		return ""
	}
	return r.readNames(r.personNamesFile(owner))[kb.StateKey(id, RemoteRootOf(owner, id))]
}

// UserLabel is the name a person's library of theirs on a system is shown
// by to them: the name they gave it, else, for a folder shared with them,
// its owner's name for it, else the one it was added with.
func (r *Registry) UserLabel(owner string, d *UserDef) string {
	if owner != "" {
		if n := r.readNames(r.personNamesFile(owner))[kb.StateKey(d.ID, RemoteRootOf(owner, d.ID))]; n != "" {
			return n
		}
	}
	if n := r.ownerLabelOfShared(*d); n != "" {
		return n
	}
	return d.ShownLabel(r.o.AuthEnabled)
}

// applyNames gives each library listed for viewer the name it is shown by,
// keeping the name it has with no names given (DefaultLabel) and, where
// the viewer's own name hides it, the one everyone else sees (OwnerLabel).
// primaryDefault is the main library's name with no kbLabel saved.
func (r *Registry) applyNames(libs []Library, viewer Viewer, primaryDefault string) {
	deployment := r.readNames(r.deploymentNamesFile())
	owner := ""
	if viewer != nil {
		owner = r.o.Users.OwnerOf(*viewer)
	}
	var mine map[string]string
	if owner != "" {
		mine = r.readNames(r.personNamesFile(owner))
	}
	for i := range libs {
		l := &libs[i]
		// The name everyone who sees it sees, worked out once: a library
		// listed for the deployment (ProbeAll) is named again for the
		// person asking (NamesFor).
		if l.NameSeenBy == "" {
			shared := l.Label
			switch {
			case l.Primary:
				l.DefaultLabel = primaryDefault
			case l.Remote():
				// userLibrariesOf set its own and, for a folder shared whole,
				// its owner's name for it.
				if l.DefaultLabel == "" {
					l.DefaultLabel = l.Label
				}
			default:
				l.DefaultLabel = l.Label
				if n := deployment[l.ID]; n != "" && l.Owner == "" {
					shared = n
				}
			}
			l.sharedLabel = shared
		}
		shared := l.sharedLabel
		l.OwnerLabel = ""
		l.Label = shared
		if n := mine[l.StateKey()]; n != "" {
			if n != shared && !l.theirs() {
				l.OwnerLabel = shared
			}
			l.Label = n
		}
		l.NameSeenBy = r.nameSeenBy(*l, owner)
		// Cleared, a name of the person's own library, or one given where
		// one person uses the Studio, leaves its own; on someone else's,
		// the one everyone else sees (an administrator's is set by
		// libapi's forRequest).
		l.NameBase = shared
		if l.theirs() || !r.o.AuthEnabled {
			l.NameBase = l.DefaultLabel
		}
	}
}

// ShownName is the name the library whose files are kept under key (its
// StateKey) is shown by now, after any rename: the main library's
// primaryLabel (its default where ""); one of the Studio's, as everyone
// sees it; a person's own, as that person sees it. "" where no library has
// key. It reads no index, for the Notices page.
func (r *Registry) ShownName(key, primaryLabel string) string {
	if key == PrimaryID {
		if primaryLabel == "" {
			primaryLabel = r.mainDefault()
		}
		return primaryLabel
	}
	if id, hash, ok := strings.Cut(key, "@"); ok {
		owner, d, err := r.o.Users.FindRoot(RemotePrefix + hash + ":" + id)
		if err != nil || d == nil {
			return ""
		}
		return r.UserLabel(owner, d)
	}
	if n := r.readNames(r.deploymentNamesFile())[key]; n != "" {
		return n
	}
	r.mu.Lock()
	added := r.loadAddedLocked()
	r.mu.Unlock()
	for _, d := range append(r.pinnedDefs(), added...) {
		if d.ID == key {
			return r.fromDefLabel(d)
		}
	}
	if d := r.BuiltDef(key); d != nil && d.Owner != "" {
		if n := r.readNames(r.personNamesFile(d.Owner))[d.ID]; n != "" {
			return n
		}
		return r.fromDefLabel(*d)
	}
	if !r.o.AuthEnabled {
		owner := r.o.Users.OwnerOf("")
		for _, d := range r.o.Users.Load(owner) {
			if d.ID == key {
				return r.UserLabel(owner, &d)
			}
		}
	}
	return ""
}

// fromDefLabel is the label fromDef gives d.
func (r *Registry) fromDefLabel(d Def) string {
	if d.Label != "" {
		return d.Label
	}
	if b := filepath.Base(abs(d.IndexRoot)); b != "" && b != "/" {
		return b
	}
	return d.ID
}

// NamesFor names libs, listed for the deployment (ProbeAll), as viewer sees
// them.
func (r *Registry) NamesFor(libs []Library, viewer Viewer) {
	r.applyNames(libs, viewer, r.mainDefault())
}

// StateKey is the library's kb.StateKey.
func (l Library) StateKey() string { return kb.StateKey(l.ID, l.IndexRoot) }

// Host is the host a library is on as a person reads it: over plain ssh as
// it was added, with its port, where Site is the address ssh reaches.
func (l Library) Host() string {
	if l.SSHSite != "" {
		return remote.SiteName(l.SSHSite)
	}
	return l.Site
}

// theirs: the library is the viewer's own (a library on one of their
// systems that is not someone else's folder, or a bucket of theirs).
func (l Library) theirs() bool {
	return (l.Remote() && l.SharedFrom == "") || l.Owner != ""
}

// nameSeenBy is who sees the name the viewer gives l: the people a
// library of theirs is shared with whole as well, else the viewer alone
// (libapi's forRequest makes it everyone for an administrator naming the
// Studio's own library).
func (r *Registry) nameSeenBy(l Library, owner string) string {
	if r.o.AuthEnabled && l.theirs() && r.sharedOut(owner, l.ID) {
		return NameSeenByShared
	}
	return NameSeenByYou
}

// sharedOut: the owner shared all of library id with someone.
func (r *Registry) sharedOut(owner, id string) bool {
	if r.sharedOutFn == nil || owner == "" {
		return false
	}
	return r.sharedOutFn(owner, id)
}

// SetSharedOut says whether a person shared all of a library of theirs.
func (r *Registry) SetSharedOut(fn func(owner, id string) bool) { r.sharedOutFn = fn }

// NameTarget is where a name the viewer gives a library is kept, and who
// will see it: the main library's (kbLabel, set by the caller), the
// deployment's, or the viewer's own.
type NameTarget struct {
	Library Library
	// Main: the name is the kbLabel setting.
	Main bool
	// Deployment: the name is the Studio's, in library-names.json.
	Deployment bool
	SeenBy     string
	// Baseline is the name it is shown by when this name is cleared.
	Baseline string
}

// NameTargetOf is where viewer's name for library id goes. admin is
// whether the viewer changes the Studio's own libraries (mainlib.Request):
// their name for the main library or a deployment library is everyone's.
// Anyone else's is their own, as is every name for a library of theirs or
// one shared with them.
func (r *Registry) NameTargetOf(ctx context.Context, id, primaryLabel string, viewer Viewer, admin bool) (NameTarget, error) {
	owner := ""
	if viewer != nil {
		owner = r.o.Users.OwnerOf(*viewer)
	}
	l, err := r.Get(ctx, id, primaryLabel, viewer)
	if err != nil {
		// Not listed while the person's own list cannot be read: refused
		// as the other changes are, not "no library".
		if fault := r.o.Users.Fault(owner); fault != nil {
			return NameTarget{}, fault
		}
		return NameTarget{}, err
	}
	ownedByStudio := !l.Remote() && l.Owner == ""
	t := NameTarget{Library: l, SeenBy: l.NameSeenBy, Baseline: l.NameBase}
	if ownedByStudio && admin {
		t.Baseline = l.DefaultLabel
	}
	switch {
	case ownedByStudio && admin:
		t.Main, t.Deployment = l.Primary, !l.Primary
		t.SeenBy = NameSeenByEveryone
		if !r.o.AuthEnabled {
			t.SeenBy = NameSeenByYou
		}
	case owner == "":
		return NameTarget{}, apierr.New(401, "Sign in to name a library.")
	}
	return t, nil
}

// SetName keeps name ("" for none) as viewer's name for the library t
// names, where NameTargetOf said; the main library's is the caller's.
func (r *Registry) SetName(t NameTarget, viewer Viewer, name string) error {
	switch {
	case t.Main:
		return nil
	case t.Deployment:
		return r.writeName(r.deploymentNamesFile(), t.Library.ID, name, false)
	}
	owner := r.o.Users.OwnerOf(*viewer)
	return r.writeName(r.personNamesFile(owner), t.Library.StateKey(), name, true)
}

// forgetName drops the name kept in file for a library that is gone, so
// one added later under its id does not take it.
func (r *Registry) forgetName(file, key string, private bool) {
	if _, ok := r.readNames(file)[key]; ok {
		r.writeName(file, key, "", private)
	}
}

// forgetUserName drops a person's name for a library of theirs on a
// system that they removed (its index root remote:<hash>:<id>).
func (r *Registry) forgetUserName(root string) {
	rest, ok := strings.CutPrefix(root, RemotePrefix)
	if !ok {
		return
	}
	hash, id, ok := strings.Cut(rest, ":")
	if !ok || hash == "" || strings.ContainsAny(hash, "/.") {
		return
	}
	r.forgetName(r.namesFileOfHash(hash), kb.StateKey(id, root), true)
}

// Names is the names a library is known by, the one it is shown by first:
// a name the person gave it, the one everyone else sees and the one it
// has with none given, each once.
func (l Library) Names() []string {
	out := []string{}
	for _, n := range []string{l.Label, l.OwnerLabel, l.DefaultLabel} {
		if n == "" {
			continue
		}
		seen := false
		for _, o := range out {
			seen = seen || strings.EqualFold(o, n)
		}
		if !seen {
			out = append(out, n)
		}
	}
	return out
}
