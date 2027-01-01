package chat

import (
	"net/http"
	"slices"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The libraries a chat searches: the request's library field, chosen in
// the chat's Scope menu. A request may send one id, "all", ids separated by
// commas, or a list of ids. The tools see the choice as ToolCtx.Library:
// nil when the request names none (the main library), ["all"] for every
// library, else the ids, each once, in the order sent.

// libraryValues is the request's library field as strings: a string as
// it is, a list's strings, nothing for anything else.
func libraryValues(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []string:
		return x
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// chatLibraries is the set a request's library field selects for this
// viewer. Ids the viewer has no library by are dropped; when none is left,
// or every library is named, the chat searches all of them.
func (m *Module) chatLibraries(v any, viewer libraries.Viewer) []string {
	all, ids := libraries.ScopeIDs(libraryValues(v))
	if all {
		return []string{libraries.All}
	}
	if len(ids) == 0 {
		return nil
	}
	if m.Corpus == nil || m.Corpus.Reg == nil {
		return ids
	}
	libs := m.Corpus.Reg.List(m.primaryLabel(), viewer)
	known := map[string]bool{}
	for _, l := range libs {
		known[l.ID] = true
	}
	var kept []string
	for _, id := range ids {
		if known[id] {
			kept = append(kept, id)
		}
	}
	if len(kept) == 0 || (len(libs) > 1 && len(kept) == len(libs)) {
		return []string{libraries.All}
	}
	return kept
}

// scopeAll is whether the chat searches every library.
func scopeAll(scope []string) bool {
	return len(scope) == 1 && strings.ToLower(scope[0]) == libraries.All
}

// scopeOne is the one library the chat searches, "" for the main one, all
// of them, or several.
func scopeOne(scope []string) string {
	if len(scope) == 1 && !scopeAll(scope) && !isNoLibrary(scope) {
		return scope[0]
	}
	return ""
}

// errOneLibrary is the answer to a read or a listing that names no one
// library where the chat searches several.
const errOneLibrary = `name one library (its name from list_libraries) to read or list; "all" is for search and query`

// defaultLibrary is the library a read, a listing or a label change works
// in when the model names none: the chat's one library, else the main one
// when the chat's libraries include it (as all of them do). Among several
// without the main one, the model is asked to name one.
func defaultLibrary(ctx ToolCtx) (string, error) {
	switch {
	case isNoLibrary(ctx.Library):
		return "", &toolError{noLibraryTool}
	case len(ctx.Library) == 0, scopeAll(ctx.Library):
		return libraries.PrimaryID, nil
	case len(ctx.Library) == 1:
		return ctx.Library[0], nil
	}
	for _, id := range ctx.Library {
		if id == libraries.PrimaryID {
			return id, nil
		}
	}
	return "", &severalLibraries{ids: ctx.Library}
}

// severalLibraries is the answer to a read or a listing that names no
// library where the chat searches several without the main one. The tool
// call's answer names them as the model reads them (said, executeInGo).
type severalLibraries struct {
	ids  []string
	said string
}

func (e *severalLibraries) Error() string {
	return `name one library (its name from list_libraries) to read or list; this chat searches ` + firstNonEmpty(e.said, strings.Join(e.ids, ", ")) + `, and several libraries are for search and query`
}

// libraryScopeNote tells the model which libraries the chat searches when
// the user chose some of them (said: as the model reads them, calledOf),
// one library as several: nothing for none or all (scopedFor leaves out a
// Scope that does not limit them).
func libraryScopeNote(said []string) string {
	switch {
	case len(said) == 0 || scopeAll(said):
		return ""
	case len(said) == 1:
		return "\n\nThe user has scoped this conversation to one library: " + said[0] + ". search_kb and query_corpus search it, and only it: \"all\" means it, and a library outside it is not searched. read_kb_file, read_original and list_kb_dir work in it."
	}
	return "\n\nThe user has scoped this conversation to these libraries: " + calledList(said) + ". search_kb and query_corpus search them, and only them: \"all\" means all of these, and a library outside them is not searched. read_kb_file, read_original and list_kb_dir work in one library at a time: pass the library a search result names."
}

// The libraries the person chose for a chat are a limit on every tool in
// it, wherever the call comes from (the Studio's loop, a pw code chat's
// session through /api/mcp, a later turn): a tool asked for a library
// outside them searches and reads nothing there and says so in one line,
// and "all" means all of the chosen ones. A chat that searches every
// library, or one whose request named none, has no limit.

// scopeChosen is whether the person chose some of the libraries.
func scopeChosen(scope []string) bool {
	return len(scope) > 0 && !scopeAll(scope)
}

// scopeSearchTools take several libraries; scopeOneTools read, list or
// label in one.
var (
	scopeSearchTools = map[string]bool{"search_kb": true, "query_corpus": true}
	scopeOneTools    = map[string]bool{"read_kb_file": true, "read_original": true, "list_kb_dir": true, "show_in_viewer": true, "apply_labels": true}
)

// outsideScope is the one line a tool answers for the libraries it was
// asked for that the chat does not search, each by its name.
func (m *Module) outsideScope(names []string, ctx ToolCtx) string {
	scope := ctx.Library
	if isNoLibrary(scope) {
		return "Not searched: " + noLibraryTool + "."
	}
	verb := " is"
	if len(names) > 1 {
		verb = " are"
	}
	return "Not searched: " + calledList(m.called(ctx, names)) + verb + " outside this chat's scope. The person chose " + calledList(m.called(ctx, scope)) + " in the chat's Scope menu; only they can change it."
}

// scopeID is the id of the library a tool names, as the person sees it or
// by id, "" when it names none this viewer has.
//
// It is the library the tool itself reads (Registry.Find): a name that is
// one library's name and another's id in another case is the first, so the
// scope is checked for the library that would be read.
func (m *Module) scopeID(name string, ctx ToolCtx) string {
	named := ""
	if m.Corpus != nil && m.Corpus.Reg != nil {
		if l, err := m.namedLibrary(name, ctx); err == nil {
			named = l.ID
		}
	}
	for _, id := range ctx.Library {
		if strings.EqualFold(id, name) && (named == "" || strings.EqualFold(named, id)) {
			return id
		}
	}
	return named
}

// inScope is whether the chat searches the library with this id.
func inScope(id string, scope []string) bool {
	if !scopeChosen(scope) {
		return true
	}
	for _, s := range scope {
		if strings.EqualFold(s, id) {
			return true
		}
	}
	return false
}

// withinScope runs a tool within the chat's libraries (above).
func (m *Module) withinScope(fn func(*Module, *http.Request, map[string]any, ToolCtx) (*Outcome, error), r *http.Request, name string, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	if !scopeChosen(ctx.Library) || (!scopeSearchTools[name] && !scopeOneTools[name]) {
		return fn(m, r, args, ctx)
	}
	if scopeOneTools[name] {
		// The library may be named at the front of a path.
		named := jsTrim(jsString(m.libraryFromPath(r, args)["library"]))
		if named == "" || strings.EqualFold(named, libraries.All) {
			return fn(m, r, args, ctx)
		}
		if id := m.scopeID(named, ctx); id != "" && !inScope(id, ctx.Library) {
			return &Outcome{Result: m.outsideScope([]string{named}, ctx), Summary: "outside this chat's scope", Failed: true}, nil
		}
		return fn(m, r, args, ctx)
	}
	all, asked := libraries.ScopeIDs(libraryArg(args["library"]))
	if all || len(asked) == 0 {
		// "all", or none named: the chat's libraries.
		args = withArg(args, "library", nil)
		return fn(m, r, args, ctx)
	}
	var kept, out []string
	for _, a := range asked {
		id := m.scopeID(a, ctx)
		switch {
		case id != "" && inScope(id, ctx.Library):
			if !slices.Contains(kept, id) {
				kept = append(kept, id)
			}
		case id != "":
			out = append(out, a)
		default:
			// A name no library has: the search says so itself.
			kept = append(kept, a)
		}
	}
	if len(kept) == 0 {
		summary := "0 hits: outside this chat's scope"
		if name == "query_corpus" {
			summary = "0 rows: outside this chat's scope"
		}
		return &Outcome{Result: m.outsideScope(out, ctx), Summary: summary}, nil
	}
	o, err := fn(m, r, withArg(args, "library", strings.Join(kept, ",")), ctx)
	if err == nil && o != nil && len(out) > 0 {
		o.Result += "\n" + m.outsideScope(out, ctx)
	}
	return o, err
}

// withArg is args with k set to v, or left out for nil; args is not changed.
func withArg(args map[string]any, k string, v any) map[string]any {
	out := make(map[string]any, len(args)+1)
	for key, val := range args {
		out[key] = val
	}
	if v == nil {
		delete(out, k)
	} else {
		out[k] = v
	}
	return out
}

// libraryArg is a call's library argument as strings: a list's strings, or
// the value as text.
func libraryArg(v any) []string {
	if l, ok := v.([]any); ok {
		return libraryValues(l)
	}
	return []string{jsString(v)}
}
