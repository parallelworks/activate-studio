package chat

import (
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// Whether a chat's Scope changed is decided from the Scope, by id (its
// libraries and labels), and not from the words a session is told of it:
// those change without it where a library is renamed, or a release says
// the same Scope in other words. ScopeTold, beside ScopeNote, is what the
// session was told last, by id. With the same ids and labels:
//   - a library renamed is said in one line, its name now (scopeRenamed);
//   - a link from before ScopeTold, where what the session was told is not
//     known by id, is told its libraries once as they are, where the words
//     are not the ones it was told;
//   - only the words differ: nothing.
//
// Neither says the Scope changed, nor the rule on what came earlier
// (scopeChangeRule): the session's tools search what they searched.

// scopeTell is what a session is told of its chat's Scope with a message.
type scopeTell int

const (
	tellNothing scopeTell = iota
	// tellAsIs: the Scope's words, as they are.
	tellAsIs
	// tellChanged: the Scope changed (scopeChanged).
	tellChanged
	// tellRenamed: a library in it has another name (scopeRenamed).
	tellRenamed
)

// scopeNoLimitSaid is a Scope with no limit, said as it is.
const scopeNoLimitSaid = "This chat's Scope does not limit the libraries or labels: the Studio's tools search every library the person may use."

// scopeHeld is a Scope by id, as a session is held to it, with words, what
// it is told of it (scopeWords): its libraries as the person chose them
// less a shared library closed to them (saidScope), sorted, with the name
// each is called by (calledOf), none where the Scope does not limit them
// (scopedFor), and its labels, sorted.
func (m *Module) scopeHeld(r *http.Request, library, labels []string, words string) *conversations.ScopeTold {
	t := &conversations.ScopeTold{Note: words}
	if len(labels) > 0 {
		t.Labels = slices.Clone(labels)
		slices.Sort(t.Labels)
	}
	said := saidScope(r, library)
	if scopeChosen(library) && len(said) == 0 {
		t.Library = []string{noLibrary}
		return t
	}
	names := m.scopedFor(r, said)
	if len(names) != len(said) {
		return t
	}
	order := make([]int, len(said))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return said[order[a]] < said[order[b]] })
	for _, i := range order {
		t.Library = append(t.Library, said[i])
		t.Names = append(t.Names, names[i])
	}
	return t
}

// toldOf is what a session was last told of its chat's Scope: the record
// kept with its ScopeNote (told), or where there is none that goes with
// it, the Scope the link holds (library, labels) as the session was held
// to it, its names not known (Before).
func (m *Module) toldOf(r *http.Request, library, labels []string, told *conversations.ScopeTold, note string) *conversations.ScopeTold {
	if told != nil && told.Note == note {
		return told
	}
	t := m.scopeHeld(r, library, labels, note)
	t.Names, t.Before = nil, true
	return t
}

// toldKept is the record told is to keep on a link as it is written: a
// Before record only where the link has none that goes with its
// ScopeNote, so that a change of Scope the session has not been told of
// yet is measured from the Scope it was told of.
func toldKept(kept *conversations.ScopeTold, note string, was *conversations.ScopeTold) *conversations.ScopeTold {
	if kept != nil && kept.Note == note {
		return kept
	}
	if was != nil && was.Before && was.Note == note {
		return was
	}
	return kept
}

// sameTold is whether a and b are the same record: nothing to write.
func sameTold(a, b *conversations.ScopeTold) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Note == b.Note && a.Before == b.Before && slices.Equal(a.Library, b.Library) &&
		slices.Equal(a.Names, b.Names) && slices.Equal(a.Labels, b.Labels)
}

// scopeToTell is what a session told was (nil: nothing yet, in this
// session) is told of the Scope now with a message, and its words: the
// Scope's, or the line of a rename.
func scopeToTell(was, now *conversations.ScopeTold) (scopeTell, string) {
	switch {
	case was == nil:
		if now.Note == "" {
			return tellNothing, ""
		}
		return tellAsIs, now.Note
	case !slices.Equal(was.Library, now.Library) || !slices.Equal(was.Labels, now.Labels):
		return tellChanged, now.Note
	case was.Before:
		if was.Note == now.Note {
			return tellNothing, ""
		}
		return tellAsIs, firstNonEmpty(now.Note, scopeNoLimitSaid)
	}
	var renamed [][2]string
	for i := range now.Library {
		if i < len(was.Names) && i < len(now.Names) && was.Names[i] != now.Names[i] {
			renamed = append(renamed, [2]string{was.Names[i], now.Names[i]})
		}
	}
	if len(renamed) == 0 {
		return tellNothing, ""
	}
	return tellRenamed, scopeRenamed(renamed)
}

// scopeRenamed is the line that says libraries of a chat's Scope by their
// names now: each pair is a name it was called by, and its name now.
func scopeRenamed(renamed [][2]string) string {
	if len(renamed) == 1 {
		return "The library " + renamed[0][0] + " in this chat's Scope is now named " + renamed[0][1] + "."
	}
	var each []string
	for _, p := range renamed {
		each = append(each, p[0]+" is now named "+p[1])
	}
	return "Libraries in this chat's Scope have new names: " + strings.Join(each, "; ") + "."
}

// scopeLine is what a piko session told was is told of its chat's Scope
// now (scopeToTell), in the Studio's words (studioWords): "" for nothing.
func scopeLine(was, now *conversations.ScopeTold) string {
	switch kind, words := scopeToTell(was, now); kind {
	case tellChanged:
		return scopeChanged(words, scopeLifted(was, now))
	case tellAsIs, tellRenamed:
		return words
	}
	return ""
}

// scopeLifted says what a limit taken away from a Scope that keeps
// another frees, or nothing. The labels limit the tools that look in the
// libraries (labelsHold) in each, so lifting them frees them in each.
func scopeLifted(was, now *conversations.ScopeTold) string {
	switch {
	case was == nil || (len(now.Library) == 0 && len(now.Labels) == 0):
		return ""
	case len(was.Labels) > 0 && len(now.Labels) == 0:
		return labelsLifted
	case len(was.Library) > 0 && len(now.Library) == 0:
		return librariesLifted
	}
	return ""
}

// labelsLifted and librariesLifted are what scopeLifted says.
const (
	labelsLifted    = "The Studio's tools are no longer limited to labeled files: search_kb, read_kb_file, read_original, list_kb_dir and query_corpus give files with or without a label in every library they work in."
	librariesLifted = "the Studio's tools are no longer limited to some of the libraries: they search every library the person may use."
)

// scopeOpening began the first message of a chat made before the Scope
// went after what the person typed: the Scope's words, a paragraph or two.
const scopeOpening = "Scope from the Studio's chat bar: "

// scopeOpeningFirst are how the Scope's words after scopeOpening began:
// the Scope's, or where it had none, the person's default libraries.
var scopeOpeningFirst = append([]string{"the person's default libraries."}, scopeOpeningMore...)

// scopeOpeningMore are the paragraphs after the first that were the
// Scope's words in such an opening.
var scopeOpeningMore = []string{"The user has scoped this conversation to", "The person has scoped this conversation to", "No library is open in this conversation", "The shared library follows"}

// typedOf is what the person typed of a message the Studio sent a piko
// session, read without the Studio's words (Module.cutToldOf): without
// the opening a first message of a chat made before had (withoutOpening).
func typedOf(sent string) string {
	return withoutOpening(sent)
}

// withoutOpening is typed without the opening a first message of a chat
// made before had: the opening, the Scope's words in a paragraph or two,
// then what the person typed. A message the person began with the same
// words, which is not such an opening, is as they typed it.
func withoutOpening(typed string) string {
	rest, ok := strings.CutPrefix(typed, scopeOpening)
	if !ok || !slices.ContainsFunc(scopeOpeningFirst, func(p string) bool { return strings.HasPrefix(rest, p) }) {
		return typed
	}
	paras := strings.Split(typed, "\n\n")
	n := 1
	for n < len(paras) && slices.ContainsFunc(scopeOpeningMore, func(p string) bool { return strings.HasPrefix(paras[n], p) }) {
		n++
	}
	if n >= len(paras) || strings.TrimSpace(strings.Join(paras[n:], "\n\n")) == "" {
		return typed
	}
	return strings.Join(paras[n:], "\n\n")
}
