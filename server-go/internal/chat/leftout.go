package chat

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// While the shared library follows its folders' permissions, a chat of
// someone it is closed to goes on without it: the folder gate closes the
// request (foldergate.Close) in place of refusing it, and the chat's scope
// is what is left once the shared library is taken out (leftOut). Each
// tool call on the shared library is refused by itself, as before
// (folderRefusal), and where the request reaches it all the same the
// library's registry refuses it (foldergate's second line). With the
// setting off no request is closed, and nothing here changes anything.
// With it on, an administrator's chat is closed as well: the assistant
// does not read the shared library for anyone yet, since a route whose
// piece is past foldergate.Built is refused whoever asks.

// noLibrary is the scope of a closed chat with no library left in it: no
// library is read, and the tools that read one are not offered. No
// library has this id, and none can be named by it.
const noLibrary = "\x00no library"

// sharedClosed is the reason r may not reach the shared library, nil where
// it may.
func sharedClosed(r *http.Request) *foldergate.Refusal {
	if r == nil {
		return nil
	}
	return foldergate.Closed(r.Context())
}

// leftOut is scope as a chat reads it where r is closed to the shared
// library: without it, every library being the viewer's others, and
// noLibrary where none is left; the main library, which a request naming
// none means, is none here, never the shared one. scope as it is where r
// is not closed.
func (m *Module) leftOut(r *http.Request, scope []string) []string {
	if sharedClosed(r) == nil {
		return scope
	}
	var ids []string
	if scopeAll(scope) {
		if m.Corpus != nil && m.Corpus.Reg != nil {
			for _, l := range m.Corpus.Reg.List(m.primaryLabel(), libraries.ViewerOf(userID(r))) {
				if !l.Primary && l.ID != libraries.PrimaryID {
					ids = append(ids, l.ID)
				}
			}
		}
	} else {
		for _, id := range scope {
			if !strings.EqualFold(id, libraries.PrimaryID) && id != noLibrary && !strings.EqualFold(id, libraries.All) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return []string{noLibrary}
	}
	return ids
}

// isNoLibrary is whether the chat reads no library (noLibrary).
func isNoLibrary(scope []string) bool {
	return len(scope) == 1 && scope[0] == noLibrary
}

type noLibraryKey struct{}

// withNoLibrary is r marked as a chat that reads no library, for the tools
// it is offered (libraryTool).
func withNoLibrary(r *http.Request, scope []string) *http.Request {
	if !isNoLibrary(scope) {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), noLibraryKey{}, true))
}

// readsNoLibrary is whether r is a chat that reads no library.
func readsNoLibrary(r *http.Request) bool {
	return r != nil && r.Context().Value(noLibraryKey{}) != nil
}

// libraryTool is whether tool name reads or changes a library: not offered
// to a chat that reads none.
func libraryTool(name string) bool {
	e, ok := foldergate.Tools[name]
	return ok && e.Reach != foldergate.None && (e.Target == foldergate.Scope || e.Target == foldergate.Shared)
}

// leftOutNote is what the model is told of the shared library left out of
// a closed chat, "" where r is not closed.
func leftOutNote(r *http.Request, scope []string) string {
	if sharedClosed(r) == nil {
		return ""
	}
	if isNoLibrary(scope) {
		return "\n\n" + noLibrarySaid
	}
	return "\n\n" + sharedLeftOutSaid
}

// sessionClosedNote is what a session made for r's chat is told, in its
// own instructions, of the shared library left out, "" where r is not
// closed. The session may be used again after the setting has gone off, so
// it says the library is left out for now, and that a Studio tool that
// answers from it means it may be used (the assistant's own prompt is made
// for each message: leftOutNote).
func sessionClosedNote(r *http.Request) string {
	if sharedClosed(r) == nil {
		return ""
	}
	if readsNoLibrary(r) {
		return "\n\n" + sessionNoLibrarySaid
	}
	return "\n\n" + sessionLeftOutSaid
}

// saidScope is the chat's scope as the person chose it, for what a session
// is told of it: where r is closed, without the shared library, which the
// session's own instructions say is left out (sessionClosedNote).
func saidScope(r *http.Request, scope []string) []string {
	if sharedClosed(r) == nil || len(scope) == 0 || scopeAll(scope) {
		return scope
	}
	var out []string
	for _, id := range scope {
		if !strings.EqualFold(id, libraries.PrimaryID) {
			out = append(out, id)
		}
	}
	return out
}

const (
	// noLibraryTool is what a library tool answers in a chat that reads
	// none, should it run there.
	noLibraryTool     = "this chat reads no library: the shared library is left out while it follows its folders' permissions, and no other library is chosen"
	noLibrarySaid     = "No library is open in this conversation: the shared library follows its folders' permissions (Preview) and is left out, and no other library of the person's is chosen. There are no library tools here. Answer from what you know, and where a question needs a library's files, say that this chat reads none."
	sharedLeftOutSaid = "The shared library follows its folders' permissions (Preview) and is left out of this conversation: nothing in it is searched or read here, and its files are not named. Never guess at what it holds."

	// What a session is told, for as long as it lasts (sessionClosedNote).
	sessionNoLibrarySaid = "No library was open in this chat when this session began: the shared library follows its folders' permissions (Preview) and is left out for now, and no other library of the person's was chosen, so this session has no library tools. Answer from what you know, and where a question needs a library's files, say that this session reads none. Do not guess at what the shared library holds."
	sessionLeftOutSaid   = "The shared library follows its folders' permissions (Preview) and is left out of this chat for now: a Studio tool that may not read it says so, and its files are not named. Do not guess at what it holds. Where a Studio tool answers from it, the setting has changed, and what it gives may be used."
)

// closedTurn is why a message is refused where r is closed to the shared
// library, "" where it goes on without it: its chat began before
// (fromBefore), or the piko session it makes would start in the shared
// library's folders.
func (m *Module) closedTurn(r *http.Request, body *streamBody, convID string) string {
	f := sharedClosed(r)
	if f == nil {
		return ""
	}
	c := m.Conv.Get(convID)
	if lib := deref(body.PWCodeLibrary); strings.TrimSpace(lib) != "" && foldergate.MayNameShared(lib) && (c == nil || c.PWCode == nil || c.PWCode.Session == "") {
		return f.Reason
	}
	return m.fromBefore(r, c)
}

// fromBefore is why a closed chat does not go on, "" where it may: it began
// before the shared library followed its folders' permissions, so what it
// holds may come from the library as it was then (closedSince). A chat
// whose beginning cannot be read counts as before.
func (m *Module) fromBefore(r *http.Request, c *conversations.Conversation) string {
	if sharedClosed(r) == nil || c == nil {
		return ""
	}
	began, known := chatBegan(c)
	if known && !began.Before(m.closedSince()) {
		return ""
	}
	if m.A.FolderInUse() == "" {
		return chatNotKnownSince
	}
	return chatFromBefore
}

const (
	chatFromBefore    = "This chat began before the shared library followed its folders' permissions (Preview), so it does not go on while that library is closed to you. Start a new chat; this one stays as it is."
	chatNotKnownSince = "This chat began before the Studio last started, and whether the shared library followed its folders' permissions (Preview) then is not known, so it does not go on while that library is closed to you. Start a new chat; this one stays as it is."
)

// sessionFromBefore is why a piko session made at made (as its daemon says
// it) does not go on in a chat where r is closed to the shared library, ""
// where it may: as fromBefore, for a session the Studio has no chat of.
func (m *Module) sessionFromBefore(r *http.Request, made string) string {
	if sharedClosed(r) == nil {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, made)
	if err == nil && !t.Before(m.closedSince()) {
		return ""
	}
	if m.A.FolderInUse() == "" {
		return sessionNotKnownSince
	}
	return sessionFromBeforeSaid
}

const (
	sessionFromBeforeSaid = "This session began before the shared library followed its folders' permissions (Preview), so it does not go on in a chat while that library is closed to you. You can still read it on the Code page."
	sessionNotKnownSince  = "This session began before the Studio last started, and whether the shared library followed its folders' permissions (Preview) then is not known, so it does not go on in a chat while that library is closed to you. You can still read it on the Code page."
)

// closedSince is when a closed chat must have begun to go on: the start
// that first put the folder permissions in use (app.FolderInUse), alone
// where it is known, since a start with its clock set back does not move
// it; else this Studio's start. A request is closed only where the setting
// is on or not known, as it has been since this start, so a chat begun
// since never read the library as it was; one begun between the choice and
// the start that put it in use did, and counts as before.
func (m *Module) closedSince() time.Time {
	if t, err := time.Parse(time.RFC3339Nano, m.A.FolderInUse()); err == nil {
		return t
	}
	return m.startedAt
}

// chatBegan is the earliest time c says of itself: its making and its
// messages'. known is false where one cannot be read.
func chatBegan(c *conversations.Conversation) (time.Time, bool) {
	var first time.Time
	seen := func(s string) bool {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return false
		}
		if first.IsZero() || t.Before(first) {
			first = t
		}
		return true
	}
	if !seen(c.CreatedAt) {
		return time.Time{}, false
	}
	for _, mm := range c.Messages {
		if mm.Timestamp != "" && !seen(mm.Timestamp) {
			return time.Time{}, false
		}
	}
	if c.PWCode != nil && c.PWCode.CreatedAt != "" && !seen(c.PWCode.CreatedAt) {
		return time.Time{}, false
	}
	return first, true
}
