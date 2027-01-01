// Package foldergate keeps the shared library closed to what does not read
// it as the signed-in person yet, while it follows its folders'
// permissions ("Only people the folder permissions allow", off by
// default).
//
// Every route of the server and every tool of the assistant is in a table
// here (routes.go, tools.go) with what it does with the shared library and
// the piece of the work that makes it read as the person. With the setting
// off nothing here does anything. With it on, a route or tool that reads the
// shared library and is not built for it yet refuses with a plain reason,
// and so does one the tables do not know; people's own libraries, buckets
// and folder shares go on as before.
//
// What is built to read it as the person keeps one rule. The person's
// account on their system belongs to the person: nothing they have not been
// shown goes to it, and nothing it answers unlocks anything the Studio
// holds. It may only hand over what it read itself. So a person's labels
// are their own walk of the index (search PersonLabels), never the
// Studio's looked up by a path their account named, and the verdicts of
// search's FilesAs serve a download alone, whose files are then read as
// the person too (TestFilesAsIsForDownloadsAlone).
package foldergate

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"unicode"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// Reach is what a route or tool does with the shared library.
type Reach uint8

const (
	// None: reads nothing of it, and changes nothing in it.
	None Reach = iota
	// Reads its names, files, text, labels, index or maps.
	Reads
	// Changes its files, labels or index.
	Changes
	// Manages it: an administrator's setting or work on it, which the
	// route already keeps to administrators. Administrators act as the
	// owner of the folders the Studio's account owns.
	Manages
	// Refused while the setting is on, built or not (history).
	Refused
)

func (r Reach) String() string {
	return [...]string{"none", "reads", "changes", "manages", "refused"}[r]
}

// Target is how a request names the library it is about.
type Target uint8

const (
	// Shared: always the shared library.
	Shared Target = iota
	// LibParam: ?library=, else the JSON body's library; none is the
	// shared library, and "all" takes it in.
	LibParam
	// Scope: ?library= repeated or with commas, else the JSON body's
	// library; none or "all" takes the shared library in.
	Scope
	// IDPath: the path's {id}; "kb" is the shared library.
	IDPath
	// Location: a transfer location; "library:kb" in the query or the
	// JSON body is the shared library.
	Location
	// Upload, Link, Job and Selection: an id the server made for one
	// library earlier, looked up with the Lookup of that kind; one with no
	// Lookup counts as the shared library.
	Upload
	Link
	Job
	Selection
	// Attachment: the path's {id}, a chat attachment's id (base64url of
	// "@<library>/<path>" for one in a library, of a path under the shared
	// library's uploads/chat otherwise).
	Attachment
	// OwnPart: the person's own library and a part of the shared one in
	// one answer (the chat's attachments, the personas). The first line
	// lets it through; while the request may not reach the shared library,
	// the route leaves that part out or refuses it (the second line).
	OwnPart
	// Unknown counts as the shared library.
	Unknown
)

// Entry is a route's or a tool's line in the tables.
type Entry struct {
	Reach  Reach
	Target Target
	// Piece is the piece of the work that makes it read as the person
	// (b2-decisions: 2 tree, view, download and previews; 3 search; 4 the
	// assistant, pw code and MCP; 6 maps; 7 writes as the person; 8 Query
	// and /v1; 9 the rest). 0 for None, Manages and Refused.
	Piece int
	// What, for the reason a refusal gives.
	What string
	// Others, for a Scope route that reads: where the request names other
	// libraries too, a refusal for the shared library closes the request
	// in place of refusing it, and the handler leaves the shared library
	// out with that sentence and answers for the others (KeepsOthers).
	Others bool
	// Every, with Others: a request naming no library reads every one
	// (GET /api/tags) or the chat's own scope (the assistant's routes),
	// so it keeps the others too; the handler leaves the shared library
	// out, and with nothing left answers without a library.
	Every bool
	// Keys, for LibParam and Scope, are the only keys the handler reads
	// its libraries from, in the query and the body; none for library,
	// libraries and pwcodeLibrary.
	Keys []string
	// Told: the handler runs for a request the gate refuses, with the
	// refusal (RefusedBy), to keep what the person sent (a chat's message
	// kept as not sent); it answers the refusal and reads nothing.
	Told bool
}

// Built is the last piece built: an entry whose Piece is above it refuses
// while the setting is on. Each piece raises it when its routes and tools
// read as the person.
var Built = 3

// SharedID is the shared library's id; All takes every library in.
const (
	SharedID = "kb"
	All      = "all"
)

// Lookup gives the library id of an id the server made (an upload, a
// link, a job, a selection to download): ok false where it does not know it.
type Lookup func(r *http.Request, id string) (library string, ok bool)

// NoSuch is a Lookup's answer for an id that names nothing: the route
// answers it as gone, and the second line still stands behind it.
const NoSuch = "\x00no such id"

// lookups are set by the packages that make those ids (SetLookup).
var (
	lookupsMu sync.RWMutex
	lookups   = map[Target]Lookup{}
)

// SetLookup sets the Lookup for target's ids, nil for none, and returns
// a func that puts back the one before.
func SetLookup(target Target, f Lookup) (restore func()) {
	lookupsMu.Lock()
	defer lookupsMu.Unlock()
	prev := lookups[target]
	lookups[target] = f
	return func() { SetLookup(target, prev) }
}

func lookupFor(target Target) Lookup {
	lookupsMu.RLock()
	defer lookupsMu.RUnlock()
	return lookups[target]
}

// Refusal is the answer to a request the gate stops.
type Refusal struct {
	Status int
	Reason string
}

func (f *Refusal) Error() string { return f.Reason }

// The reasons, in the words the page uses.
const (
	notYet      = "Not available while the shared library follows its folders' permissions (Preview): %s does not read it as you yet. An administrator can turn that off under Settings, Indexing, Libraries."
	readOnly    = "While the shared library follows its folders' permissions, administrators add and change its files and everyone else reads them."
	manages     = "While the shared library follows its folders' permissions, only its administrators manage it and its index."
	refused     = "%s is not available while the shared library follows its folders' permissions. An administrator can turn that off under Settings, Indexing, Libraries."
	unknownWhat = "this"
	notKnown    = "Only administrators can open the shared library until its access setting is checked. An administrator can check it under Settings, Indexing, Libraries."
	checking    = "The shared library is being checked as the Studio starts, and opens by itself when that is done. No administrator needs to do anything."
	nextSync    = "Only administrators can open the shared library until a sync can bring its index in step with its folders' permissions. The next sync tries again by itself; an administrator sees why the last one could not under Settings, Indexing, Libraries."
	syncByHand  = "Only administrators can open the shared library until a sync can bring its index in step with its folders' permissions. Syncs run here only when asked: an administrator can start one with Sync now, and sees why the last one could not under Settings, Indexing, Libraries."
)

// While it is not known whether the shared library follows its folders'
// permissions (app.FoldersNotKnown), everything that reads or changes it
// is its administrators' alone: they get what the setting on gives, and
// everyone else is refused with notKnown, whatever the route or tool's
// entry says, so nothing is read as the Studio for them and nothing as
// them from an index that may not be the one built for it.

// DecideNotKnown is Decide while the setting is not known, for someone who
// does not administer the Studio: a route that reads or changes the shared
// library is refused; nil for one that does not touch it.
func DecideNotKnown(e Entry, pattern string, r *http.Request) *Refusal {
	if e.Reach == None || !touches(e, pattern, r) {
		return nil
	}
	return NotKnownRefusal()
}

// DecideToolNotKnown is DecideTool while the setting is not known, for
// someone who does not administer the Studio.
func DecideToolNotKnown(e Entry, shared bool) *Refusal {
	if e.Reach == None {
		return nil
	}
	if !shared && e.Target != Shared && e.Target != Unknown {
		return nil
	}
	return NotKnownRefusal()
}

// NotKnownRefusal is the answer while the setting is not known, and what a
// request the first line let through is closed with (the second line).
func NotKnownRefusal() *Refusal {
	switch Wait() {
	case WaitChecking:
		return &Refusal{http.StatusForbidden, checking}
	case WaitNextSync:
		return &Refusal{http.StatusForbidden, nextSync}
	case WaitSyncByHand:
		return &Refusal{http.StatusForbidden, syncByHand}
	}
	return &Refusal{http.StatusForbidden, notKnown}
}

// Waits is what the setting not known waits for, as app.FolderWait says
// it (app imports this package, so the values are the same, not the type).
type Waits int

const (
	WaitAdministrator Waits = iota
	WaitChecking
	WaitNextSync
	WaitSyncByHand
)

// Wait is app.App.FolderWait: an ordinary start's check, which opens by
// itself, a sync, or an administrator; the server sets it.
var Wait = func() Waits { return WaitAdministrator }

// Unlisted is the entry of a route or tool the tables do not know: it
// refuses while the setting is on.
var Unlisted = Entry{Reach: Reads, Target: Unknown, Piece: 1 << 30}

// Decide is what the gate does with r on route e: nil lets it through. on
// is whether the shared library follows its folders' permissions now;
// admin whether the person administers the Studio. With on false it is
// always nil and r is not touched.
func Decide(on bool, e Entry, pattern string, r *http.Request, admin bool) *Refusal {
	if !on || e.Reach == None {
		return nil
	}
	if !touches(e, pattern, r) {
		return nil
	}
	return refusal(e, admin)
}

// refusal is the answer for e on the shared library, nil where it may go on.
func refusal(e Entry, admin bool) *Refusal {
	what := e.What
	if what == "" {
		what = unknownWhat
	}
	switch e.Reach {
	case Refused:
		return &Refusal{http.StatusForbidden, sprintf(refused, what)}
	case Changes:
		if !admin {
			return &Refusal{http.StatusForbidden, readOnly}
		}
	case Manages:
		// What manages the shared library or its index (its runs, jobs,
		// settings, log) names its folders and files: its administrators
		// only, whatever the route checks itself.
		if !admin {
			return &Refusal{http.StatusForbidden, manages}
		}
	}
	if e.Piece > Built {
		return &Refusal{http.StatusForbidden, sprintf(notYet, what)}
	}
	return nil
}

func sprintf(f, what string) string {
	if many(what) {
		// "personas do not", "the Studio's MCP tools are not".
		f = strings.Replace(strings.Replace(f, "%s does not", "%s do not", 1), "%s is not", "%s are not", 1)
	}
	if strings.HasPrefix(f, "%s") {
		what = upperFirst(what)
	}
	return strings.Replace(f, "%s", what, 1)
}

// many is whether a refusal's what is said as many: the words of a route
// end in an s for many ("personas", "the Studio's tools"), not in ss
// ("the job's progress"); a tool's name is one ("get_labels"), and so is
// "this".
func many(what string) bool {
	return strings.HasSuffix(what, "s") && !strings.HasSuffix(what, "ss") && !strings.Contains(what, "_") && what != unknownWhat
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// KeepsOthers is whether a refusal of r for the shared library closes r
// in place of refusing it: e keeps the others (Entry.Others) and r names a
// library besides the shared one, or every library, or none on a route
// that then reads every one (Entry.Every).
func KeepsOthers(e Entry, r *http.Request) bool {
	if !e.Others || e.Target != Scope || e.Reach != Reads {
		return false
	}
	ids, ok := named(r, e.Keys)
	if !ok {
		return e.Every
	}
	for _, id := range ids {
		if id != SharedID {
			return true
		}
	}
	return false
}

// touches reports whether r is about the shared library.
func touches(e Entry, pattern string, r *http.Request) bool {
	switch e.Target {
	case Shared, Unknown:
		return true
	case LibParam, Scope:
		// Every library the request names counts, in the query and in the
		// body: a handler may read either.
		ids, ok := named(r, e.Keys)
		if !ok {
			return true
		}
		for _, id := range ids {
			if id == SharedID || strings.EqualFold(id, All) {
				return true
			}
		}
		return false
	case IDPath:
		return MayNameShared(pathValue(pattern, r, "id"))
	case Location:
		var locs []string
		for _, vs := range r.URL.Query() {
			for _, v := range vs {
				locs = append(locs, libraryLocations(v)...)
			}
		}
		if m := jsonBody(r); m != nil {
			locs = append(locs, libraryLocations(m)...)
		}
		for _, l := range locs {
			if LocationIsShared(r, l) {
				return true
			}
		}
		return false
	case Attachment:
		return MayNameShared(AttachmentLibrary(pathValue(pattern, r, "id")))
	case OwnPart:
		return false
	default:
		look := lookupFor(e.Target)
		if look == nil {
			return true
		}
		lib, ok := look(r, pathValue(pattern, r, "id"))
		return !ok || MayNameShared(lib)
	}
}

// SharedLocation reports whether v is a transfer location in the shared
// library.
func SharedLocation(v string) bool {
	rest, ok := cutFold(strings.TrimSpace(v), "library:")
	if !ok {
		return false
	}
	id, _, _ := strings.Cut(rest, "/")
	return MayNameShared(id)
}

// cutFold is strings.CutPrefix without case.
func cutFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// LocationIsShared reports whether transfer location v, a library's
// ("library:<id>"), may be the shared library: it is, or the Location
// Lookup does not know it as another library.
func LocationIsShared(r *http.Request, v string) bool {
	if SharedLocation(v) {
		return true
	}
	look := lookupFor(Location)
	if look == nil {
		return true
	}
	lib, ok := look(r, v)
	return !ok || MayNameShared(lib)
}

// libraryLocations are the library locations ("library:...") anywhere in
// v, a string or JSON of any depth.
func libraryLocations(v any) []string {
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(x)), "library:") {
				out = append(out, strings.TrimSpace(x))
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		case map[string]any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	walk(v)
	return out
}

// LibraryLocations is libraryLocations for a tool's arguments.
func LibraryLocations(args map[string]any) []string { return libraryLocations(args) }

// AttachmentLibrary is the library a chat attachment's id is in: its
// "@<library>/" prefix, else the shared library's.
func AttachmentLibrary(id string) string {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(id, "="))
	if err != nil {
		return SharedID
	}
	rel := string(b)
	if lib, rest, ok := strings.Cut(rel, "/"); ok && strings.HasPrefix(lib, "@") && len(lib) > 1 && rest != "" {
		return lib[1:]
	}
	return SharedID
}

// named are the library ids r names, from ?library= and from the JSON
// body's library (a string, commas between ids, or a list), whichever
// spelling of the key the body uses, as Go's JSON decoding matches keys
// without case; ok false where it names none.
func named(r *http.Request, keys []string) ([]string, bool) {
	var out []string
	found := false
	libraryKey := libraryKey
	if len(keys) > 0 {
		libraryKey = func(k string) bool {
			for _, want := range keys {
				if strings.EqualFold(k, want) {
					return true
				}
			}
			return false
		}
	}
	for k, vs := range r.URL.Query() {
		if libraryKey(k) {
			found = true
			for _, v := range vs {
				out = append(out, splitIDs(v)...)
			}
		}
	}
	for k, v := range jsonBody(r) {
		if len(keys) == 0 && strings.EqualFold(k, "pwcodeLibrary") {
			// The library a chat's pw code starts in: none where empty.
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				found = true
				out = append(out, wideID(s))
			}
			continue
		}
		if !libraryKey(k) {
			continue
		}
		if v == nil {
			// null is no scope, as Go's decoding reads it: the same as a
			// request without the key (the chat's page sends it for
			// someone with one library).
			continue
		}
		found = true
		switch v := v.(type) {
		case string:
			out = append(out, splitIDs(v)...)
			if strings.EqualFold(k, "libraries") {
				// A list the handler cannot read as one is no scope there:
				// every library, the shared one among them.
				out = append(out, SharedID)
			}
		case []any:
			// An empty list is no scope: the handlers take it for every
			// library, the shared one among them.
			if len(v) == 0 {
				out = append(out, SharedID)
			}
			for _, x := range v {
				s, ok := x.(string)
				if !ok {
					s = SharedID
				}
				out = append(out, splitIDs(s)...)
			}
		default:
			// Not a library a handler reads: count the shared one in.
			out = append(out, SharedID)
		}
	}
	return out, found
}

// libraryKey is whether k names a request's library or libraries, in any
// case, as Go's JSON decoding matches keys.
func libraryKey(k string) bool {
	return strings.EqualFold(k, "library") || strings.EqualFold(k, "libraries")
}

func splitIDs(v string) []string {
	parts := strings.Split(v, ",")
	for i := range parts {
		parts[i] = wideID(parts[i])
	}
	return parts
}

// wideID is the library a value may name, as the gate reads it to refuse:
// without the spaces and invisible marks around it, the shared library for
// none, and the shared library's id in any case. It is wider than FindID,
// so every value a part of the Studio finds the shared library by is one
// the gate counts as naming it. Never use it to find a library: a value it
// reads as the shared library that FindID does not is no library at all.
func wideID(v string) string {
	s := strings.TrimFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) })
	if s == "" || strings.EqualFold(s, SharedID) {
		return SharedID
	}
	return s
}

// MayNameShared reports whether v may name the shared library, read
// widely (wideID): for refusing only, never to find it.
func MayNameShared(v string) bool { return wideID(v) == SharedID }

// FindID is the id a library is found by, read as the Studio reads it with
// the setting off: the spaces around it trimmed (strings.TrimSpace), and
// none for the shared library. Case and every other mark are kept, so
// "KB" or kb with an invisible mark names no library.
func FindID(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return SharedID
	}
	return s
}

// bodyLimit is the most of a JSON body the gate reads; one larger counts
// as naming no library.
const bodyLimit = 1 << 20

// jsonBody is r's JSON object body, read and put back so the handler reads
// it whole; nil for none, another type, or one larger than bodyLimit.
func jsonBody(r *http.Request) map[string]any {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/json" && !strings.HasSuffix(ct, "+json") {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, bodyLimit+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(b), r.Body), r.Body}
	if err != nil || len(b) > bodyLimit {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// pathValue is the value of wildcard name in path, matched against
// pattern ("METHOD /a/{name}/b"); "" where pattern has none.
func pathValue(pattern string, r *http.Request, name string) string {
	if _, p, ok := strings.Cut(pattern, " "); ok {
		pattern = p
	}
	// Split as the mux splits: on the path as sent, each part unescaped
	// after, so an escaped slash stays in its part.
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	xs := strings.Split(strings.Trim(r.URL.EscapedPath(), "/"), "/")
	for i, seg := range ps {
		if seg == "{"+name+"}" && i < len(xs) {
			if v, err := url.PathUnescape(xs[i]); err == nil {
				return v
			}
			return xs[i]
		}
	}
	return ""
}

type refusedKey struct{}

// Refusing is ctx for a request the gate refuses, to a route that is told
// of it (Entry.Told).
func Refusing(ctx context.Context, f *Refusal) context.Context {
	return context.WithValue(ctx, refusedKey{}, f)
}

// RefusedBy is the refusal of a request a route is told of (Refusing), nil
// for one the gate let through.
func RefusedBy(ctx context.Context) *Refusal {
	f, _ := ctx.Value(refusedKey{}).(*Refusal)
	return f
}

// WriteRefusal answers a refused request as the Studio's errors are
// answered: {"error": reason}, with folderPermissions true so the page can
// say where it comes from.
func WriteRefusal(w http.ResponseWriter, f *Refusal) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(f.Status)
	json.NewEncoder(w).Encode(map[string]any{"error": f.Reason, "folderPermissions": true})
}

/* ---- the second line: where a request's library becomes the shared one ---- */

type closedKey struct{}

// Close is ctx for a request or tool call that may not reach the shared
// library, for reason f; nil f opens it again (a tool built for it, inside
// a request that is not).
func Close(ctx context.Context, f *Refusal) context.Context {
	return context.WithValue(ctx, closedKey{}, f)
}

// Closed is the reason ctx may not reach the shared library, nil where it
// may. A context no request or tool call marked (the Studio's own work in
// the background) may.
func Closed(ctx context.Context) *Refusal {
	if ctx == nil {
		return nil
	}
	f, _ := ctx.Value(closedKey{}).(*Refusal)
	return f
}

// Check is the error for reaching the shared library in ctx, nil where it
// may: called where a request's library becomes the shared one.
func Check(ctx context.Context) error { return Require(ctx, false) }

type openKey struct{}

type asPersonKey struct{}

// AsPerson marks ctx as a read the route table built to read the shared
// library as the person it is from (Reach Reads, its piece built): where
// its library becomes the shared one, that library is the person's reading
// of it. Changes and administrators' work are never so marked: they run
// with the Studio's account, as the table says.
func AsPerson(ctx context.Context) context.Context {
	return context.WithValue(ctx, asPersonKey{}, true)
}

// ReadsAsPerson reports whether ctx was marked AsPerson.
func ReadsAsPerson(ctx context.Context) bool {
	return ctx != nil && ctx.Value(asPersonKey{}) != nil
}

// BuiltRead reports whether e is a read built to read the shared library
// as the person.
func BuiltRead(e Entry) bool { return e.Reach == Reads && e.Piece <= Built }

// Open marks ctx as a request or tool call the route table let through to
// the shared library as the person it is from.
func Open(ctx context.Context) context.Context { return context.WithValue(ctx, openKey{}, true) }

// Marked reports whether the gate has marked ctx, open or closed.
func Marked(ctx context.Context) bool {
	return ctx != nil && (ctx.Value(openKey{}) != nil || ctx.Value(closedKey{}) != nil)
}

// unattended is the refusal of work no request is behind.
const unattended = "Work started before the shared library followed its folders' permissions, or that no one asked for just now, does not reach it while it does. Start it again."

// Require is nil where ctx may reach the shared library: never where it
// was marked closed (Close), and, while the setting is on, only where it
// was marked open (Open). Work no request is behind (a transfer resumed
// after a restart, a standing agent) carries neither mark, and is refused
// while the setting is on.
func Require(ctx context.Context, on bool) error {
	if f := Closed(ctx); f != nil {
		return apierr.New(f.Status, "%s", f.Reason)
	}
	if on && (ctx == nil || ctx.Value(openKey{}) == nil) {
		return apierr.New(http.StatusForbidden, "%s", unattended)
	}
	return nil
}

// ClosedFor is the reason a request on route or tool e, let through by
// the first line, may not reach the shared library all the same: nil for
// an administrator's work and for what is built to read it as the person.
// One the table says reads nothing of it must not reach it either.
func ClosedFor(e Entry, admin bool) *Refusal {
	if e.Reach == None {
		return &Refusal{http.StatusForbidden, sprintf(notYet, unknownWhat)}
	}
	return refusal(e, admin)
}

// The line the empty chat shows where it would read the shared library and
// the assistant does not read it yet, and where else to look.
const (
	assistantNot = "The assistant does not read the shared library while it follows its folders' permissions (Preview)."
	searchFinds  = "Search finds in it what you may open."
	// Where the shared library is the person's only library, the chat
	// goes on with no library: general answers, and a piko chat in the
	// person's own folder.
	assistantNone = "The assistant answers without a library while the shared library, your only one, follows its folders' permissions (Preview)."
	addOwn        = "To have it read your files, add a library of your own under Settings, Indexing, Libraries."
	noneForNow    = "The assistant answers without a library for now."
)

// AssistantWhy is that line, said before anything is typed: for a message
// about the shared library, the reason the gate would refuse it, and,
// where the shared library is the only library the person has (only), that
// the chat goes on without one. "" where a message would read it. on is
// whether the shared library follows its folders' permissions
// (app.FolderGateOn), notKnown whether that is not known, admin whether
// the person administers the Studio.
func AssistantWhy(on, notKnown, admin, only bool) string {
	if !on {
		return ""
	}
	if notKnown && !admin {
		if only {
			return noneForNow + " " + NotKnownRefusal().Reason
		}
		return NotKnownRefusal().Reason
	}
	if refusal(Routes[chatStream], admin) == nil {
		return ""
	}
	lead, search := assistantNot, ""
	if only {
		lead = assistantNone
	}
	if refusal(Routes["GET /api/search"], admin) == nil {
		search = " " + searchFinds
	}
	if only {
		return lead + search + " " + addOwn
	}
	return lead + search
}

// PagesWhy is what the pages say before anything is tried, on the shared
// library while it follows its folders' permissions: for each part of a
// page closed to the person, the sentence its request would be refused
// with. "query" is Query, "map" the meaning map, "stats" the Stats page,
// which shows both, and "attachments" a chat's attachments, given only
// where attachHere says the person's would go into the shared library.
// notKnown and admin are as for AssistantWhy.
func PagesWhy(notKnown, admin, attachHere bool) map[string]string {
	out := map[string]string{}
	if notKnown && !admin {
		why := NotKnownRefusal().Reason
		for _, k := range []string{"query", "map", "stats"} {
			out[k] = why
		}
		if attachHere {
			out["attachments"] = why
		}
		return out
	}
	q, m := refusal(Routes[queryRoute], admin), refusal(Routes[mapRoute], admin)
	if q != nil {
		out["query"], out["stats"] = q.Reason, q.Reason
	}
	if m != nil {
		out["map"], out["stats"] = m.Reason, m.Reason
	}
	if q != nil && m != nil && q.Reason == sprintf(notYet, Routes[queryRoute].What) && m.Reason == sprintf(notYet, Routes[mapRoute].What) {
		out["stats"] = strings.Replace(sprintf(notYet, Routes[queryRoute].What+" and "+Routes[mapRoute].What), " does not ", " do not ", 1)
	}
	if a := refusal(Routes[attachRoute], admin); attachHere && a != nil {
		out["attachments"] = a.Reason
	}
	return out
}

// The routes PagesWhy speaks for.
const (
	queryRoute  = "POST /api/query"
	mapRoute    = "GET /api/kb/semantic-map"
	attachRoute = "POST /api/chat/attachments"
)

// chatStream is the route a chat message goes to.
const chatStream = "POST /api/chat/stream"
