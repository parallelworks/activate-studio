package chat

import (
	"net/http"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The model calls a library by the name the person sees, not by its id,
// which never changes on a rename and so may be a name the library had
// long ago. Its texts name a library first and give the id only where it
// is needed: to tell two libraries apart, and for a link. Both stay
// accepted as a tool's library argument (scopeID, namedLibrary,
// wholeNames).

// libraryByName is the line the model is told once: call a library by its
// name.
const libraryByName = "Call a library by its name to the person, not its id; pass the id where a library is shown with one."

// calledOf is how the model reads each library of libs, by id: its name,
// with its id after it where the name alone does not tell it apart:
// another library has the same name, or has it as its id, or the name has
// a comma in it, which would read as two in a list.
func calledOf(libs []libraries.Library) map[string]string {
	names := map[string]int{}
	ids := map[string]string{}
	for _, l := range libs {
		names[strings.ToLower(strings.TrimSpace(l.Label))]++
		ids[strings.ToLower(l.ID)] = l.ID
	}
	out := make(map[string]string, len(libs))
	for _, l := range libs {
		name := strings.TrimSpace(l.Label)
		low := strings.ToLower(name)
		switch {
		case name == "":
			out[l.ID] = l.ID
		case names[low] > 1 || (ids[low] != "" && ids[low] != l.ID) || strings.Contains(name, ","):
			out[l.ID] = name + " (id " + l.ID + ")"
		default:
			out[l.ID] = name
		}
	}
	return out
}

// libraryMark is a hit's library as search results mark it: its name, and
// its id, which a link to the file takes.
func libraryMark(l libraries.Library) string {
	name := strings.TrimSpace(l.Label)
	if name == "" || name == l.ID {
		return "[library " + l.ID + "]"
	}
	return "[library " + name + " (id " + l.ID + ")]"
}

// personLibraries is the libraries ctx's person sees, nil where the Studio
// has none.
func (m *Module) personLibraries(ctx ToolCtx) []libraries.Library {
	if m.Corpus == nil || m.Corpus.Reg == nil {
		return nil
	}
	return m.Corpus.Reg.List(m.primaryLabel(), viewerOfCtx(ctx))
}

// called is each of ids (or names) as the model reads it (calledOf), one
// this person has no library by as it is.
func (m *Module) called(ctx ToolCtx, ids []string) []string {
	libs := m.personLibraries(ctx)
	of := calledOf(libs)
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if c, ok := of[id]; ok {
			out = append(out, c)
			continue
		}
		// A name, as a tool finds it (resolveLibrary); else an id in
		// another case.
		said := id
		if found, _ := resolveLibrary(libs, id); found != "" {
			said = of[found]
		} else {
			for _, l := range libs {
				if strings.EqualFold(l.ID, id) {
					said = of[l.ID]
					break
				}
			}
		}
		out = append(out, said)
	}
	return out
}

// calledList is ids as the model reads them, in a line: "; " between
// them where a name has a comma.
func calledList(said []string) string {
	sep := ", "
	for _, s := range said {
		if strings.Contains(s, ",") {
			sep = "; "
		}
	}
	return strings.Join(said, sep)
}

// resolveLibrary is the library name is among libs, as the registry finds
// one (Registry.Find): the one with that id, as it is; else the one whose
// shown name it is, in any case; else the one it is any name of. ids is
// more than one where the name is the last kind for several, and "" where
// no library has it.
func resolveLibrary(libs []libraries.Library, name string) (id string, several []libraries.Library) {
	name = strings.TrimSpace(name)
	for _, l := range libs {
		if l.ID == name {
			return l.ID, nil
		}
	}
	for _, pick := range []func(libraries.Library) []string{
		func(l libraries.Library) []string { return []string{l.Label} },
		libraries.Library.Names,
	} {
		var found []libraries.Library
		for _, l := range libs {
			for _, n := range pick(l) {
				if strings.EqualFold(strings.TrimSpace(n), name) {
					found = append(found, l)
					break
				}
			}
		}
		if len(found) == 1 {
			return found[0].ID, nil
		}
		several = found
	}
	if len(several) < 2 {
		several = nil
	}
	return "", several
}

// libraryArgs is args as the Studio's own tools take them, with what a
// library argument names made plain: a name with a comma in it that is
// one library's as a whole is given as that library's id, not split at
// its comma into two as a list of libraries is; and a name several
// libraries have is not guessed at: why says so, with each by name and id,
// and the call does not run. Everything else goes as it is, to be found
// as before (Registry.Find).
func (m *Module) libraryArgs(args map[string]any, ctx ToolCtx) (out map[string]any, why string) {
	v, ok := args["library"]
	if !ok || m.Corpus == nil || m.Corpus.Reg == nil {
		return args, ""
	}
	var libs []libraries.Library
	resolve := func(name string) (string, []libraries.Library) {
		if libs == nil {
			libs = m.personLibraries(ctx)
		}
		return resolveLibrary(libs, name)
	}
	several := func(name string, each []libraries.Library) string {
		var said []string
		for _, l := range each {
			said = append(said, strings.TrimSpace(l.Label)+" (id "+l.ID+")")
		}
		return "Not run: " + strings.TrimSpace(name) + " is the name of several libraries: " + strings.Join(said, "; ") + ". Pass the id of the one you mean as library."
	}
	// plain is one library argument as the tools take it.
	plain := func(s string) (string, string) {
		if strings.Contains(s, ",") {
			if id, each := resolve(s); id != "" {
				return id, ""
			} else if each != nil {
				return s, several(s, each)
			}
		}
		for _, part := range strings.Split(s, ",") {
			p := strings.TrimSpace(part)
			if p == "" || strings.EqualFold(p, libraries.All) {
				continue
			}
			if _, each := resolve(p); each != nil {
				return s, several(p, each)
			}
		}
		return s, ""
	}
	switch x := v.(type) {
	case string:
		got, why := plain(x)
		if why != "" {
			return args, why
		}
		if got != x {
			args = withArg(args, "library", got)
		}
	case []any:
		list := make([]any, 0, len(x))
		changed := false
		for _, e := range x {
			if s, ok := e.(string); ok {
				got, why := plain(s)
				if why != "" {
					return args, why
				}
				changed = changed || got != s
				list = append(list, got)
				continue
			}
			list = append(list, e)
		}
		if changed {
			args = withArg(args, "library", list)
		}
	}
	return args, ""
}

// calledFor is ids as the model reads them, for the person of r.
func (m *Module) calledFor(r *http.Request, ids []string) []string {
	if isNoLibrary(ids) {
		return nil
	}
	return m.called(ToolCtx{UserID: strOrNil(userID(r))}, ids)
}
