package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// Paths on the computer in a library tool's call. The library tools work
// in libraries, and a path in a library is written from its top
// ("notes/a.md", or "/notes/a.md"). A model asked for a file "in
// /home/person/out" or "on my desktop" passes a path on the computer, and
// taking its front slash off made a chain of new folders in the library.
// The one rule, for every library tool and the folder gate alike:
//
//   - a path inside a library's own folder on this computer is that
//     library's path (libraryPaths, before the gate looks at the call);
//   - a path that names a place on the computer outside every library (~, a
//     home folder, a drive letter, a share, /home, /Users or /var even where
//     the library has a folder of that name, another folder at the
//     computer's root that is not at the library's top) is refused before
//     anything is read or written (outsidePaths), saying so and what can be
//     done;
//   - every other path is the library's, as before.
//
// The Studio gives the model a library's paths without a slash in front
// (list_kb_dir, search_kb, the answers of the tools that write, links), so
// a model that hands one back names a library's folder "home" as
// home/....
//
// The Studio may run on another computer than the person's, so a place
// named the way another system names it (/Users/... on a Linux Studio) is
// outside too.

// pathKeys are the arguments of each library tool that hold a path in a
// library.
var pathKeys = map[string][]string{
	"write_kb_file":   {"path", "source"},
	"edit_kb_file":    {"path"},
	"read_kb_file":    {"path", "paths"},
	"read_original":   {"path", "paths"},
	"list_kb_dir":     {"path"},
	"show_in_viewer":  {"target", "path", "paths"},
	"copy_kb_files":   {"paths", "dest"},
	"move_kb_files":   {"paths", "dest"},
	"rename_kb_file":  {"path"},
	"delete_kb_files": {"paths"},
	"apply_labels":    {"paths"},
}

// noLibraryArg are the library tools that take no library argument: they
// work in the main library (a delete; a bucket's files by its name at the
// front of each path).
var noLibraryArg = map[string]bool{"delete_kb_files": true}

// computerTops are folders at a computer's root on the systems a person's
// computer may be: a library tool's path from the root that starts with one
// names a place on the computer, even where the library has a folder of
// that name at its top. Other folders at this computer's own root count
// where the library has none of that name (rootHas, outside).
var computerTops = map[string]bool{
	"home": true, "users": true, "root": true, "tmp": true, "var": true, "etc": true, "opt": true, "mnt": true,
	"volumes": true, "private": true, "usr": true, "srv": true, "cygdrive": true,
}

var (
	drivePath = regexp.MustCompile(`^[A-Za-z]:([\\/]|$)`)
	homeVar   = regexp.MustCompile(`(?i)^(\$HOME|\$\{HOME\}|%USERPROFILE%|%HOMEPATH%|%HOMEDRIVE%)([\\/]|$)`)
	homeOf    = regexp.MustCompile(`^~[A-Za-z0-9._-]+[\\/]`)
)

// pathKind is how a path in a call names a place.
type pathKind int

const (
	inLibrary  pathKind = iota // a path in a library, from its top
	fromRoot                   // "/a/b": the library's top, or the computer's root
	onComputer                 // ~, $HOME, a drive letter, a share: the computer
	homeNamed                  // "~name/a": the library's folder ~name, or a person's home folder
)

// computerPath reads raw as a path on the computer: its kind, and where it
// is on this computer ("" where it cannot be there: another system's
// drive, or a home folder this computer does not have).
func computerPath(raw string) (pathKind, string) {
	s := jsTrim(raw)
	if rest, ok := strings.CutPrefix(s, "file://"); ok {
		s = strings.TrimPrefix(rest, "localhost")
	}
	switch {
	case s == "":
		return inLibrary, ""
	case s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) || homeVar.MatchString(s):
		i := strings.IndexAny(s, `/\`)
		if i < 0 {
			// ~ or $HOME alone: the home folder.
			if home, err := os.UserHomeDir(); err == nil && s[0] != '%' {
				return onComputer, filepath.Clean(home)
			}
			return onComputer, ""
		}
		home, err := os.UserHomeDir()
		if err != nil || (s[0] == '%' && runtime.GOOS != "windows") {
			return onComputer, ""
		}
		return onComputer, filepath.Join(home, filepath.FromSlash(strings.ReplaceAll(s[i+1:], `\`, "/")))
	case homeOf.MatchString(s):
		// "~archive/a.md": a folder of the library where its top has one
		// of that name (outside), else another person's home folder. A name
		// with no slash after it ("~draft.md") is a file's name.
		return homeNamed, ""
	case drivePath.MatchString(s) || strings.HasPrefix(s, `\`):
		if runtime.GOOS == "windows" {
			return onComputer, filepath.Clean(s)
		}
		return onComputer, ""
	case strings.HasPrefix(s, "/"):
		return fromRoot, path.Clean(s)
	}
	return inLibrary, ""
}

// localRoot is a library whose folder is on this computer.
type localRoot struct {
	id, label, root string
}

// localRoots are the libraries the person in r has whose folders are on
// this computer, the main library's first: their folders as configured, and
// where those are links, where the links go. Nothing is read in a library.
func (m *Module) localRoots(r *http.Request, ctx ToolCtx) []localRoot {
	var out []localRoot
	seen := map[string]bool{}
	add := func(id, label, root string) {
		if root == "" || !filepath.IsAbs(root) {
			return
		}
		for _, d := range []string{filepath.Clean(root), resolvedLink(root)} {
			if d != "" && !seen[id+"\x00"+d] {
				seen[id+"\x00"+d] = true
				out = append(out, localRoot{id, label, d})
			}
		}
	}
	add(kb.PrimaryID, m.primaryLabel(), m.A.Cfg.KBRoot)
	if kb.LibraryResolver != nil && r != nil {
		libs, _ := kb.LibraryResolver.All(r)
		for _, l := range libs {
			if !l.Primary && !l.Elsewhere() {
				add(l.ID, l.Label, l.SourceRoot)
			}
		}
	}
	if m.Corpus != nil && m.Corpus.Reg != nil {
		for _, l := range m.Corpus.Reg.List(m.primaryLabel(), viewerOfCtx(ctx)) {
			if !l.Primary && l.Site == "" && l.Bucket == nil && l.ReadThrough == nil {
				add(l.ID, l.Label, l.SourceRoot)
			}
		}
	}
	// The deepest folder first: a library inside another's folder is its
	// own.
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].root) > len(out[j].root) })
	return out
}

func resolvedLink(p string) string {
	d, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return d
}

// inFolder is abs's path in the folder root, with forward slashes; ok is
// false where abs is not in it.
func inFolder(root, abs string) (string, bool) {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	if rel == "." {
		return "", true
	}
	return filepath.ToSlash(rel), true
}

// rootOf is the library whose folder on this computer holds abs, and
// abs's path in it.
func rootOf(roots []localRoot, abs string) (localRoot, string, bool) {
	if abs == "" {
		return localRoot{}, "", false
	}
	for _, l := range roots {
		if rel, ok := inFolder(l.root, abs); ok {
			return l, rel, true
		}
	}
	return localRoot{}, "", false
}

// eachPath calls f for each path in args[key] (a string, a list, or a
// list in one string, as pathArgs reads it), and puts back what f gives.
func eachPath(args map[string]any, key string, f func(string) string) {
	switch v := args[key].(type) {
	case string:
		if key == "paths" {
			sep := ","
			if strings.Contains(v, "\n") {
				sep = "\n"
			}
			parts := strings.Split(v, sep)
			for i, p := range parts {
				parts[i] = f(p)
			}
			args[key] = strings.Join(parts, sep)
			return
		}
		args[key] = f(v)
	case []any:
		next := make([]any, len(v))
		for i, e := range v {
			if s, ok := e.(string); ok {
				next[i] = f(s)
			} else {
				next[i] = e
			}
		}
		args[key] = next
	}
}

// pathArgsOf is name's arguments that hold paths, none for a workflow's
// diagram.
func pathArgsOf(name string, args map[string]any) []string {
	if name == "show_in_viewer" && args["kind"] == "workflow_dag" {
		return nil
	}
	return pathKeys[name]
}

// libraryPaths is args with each path inside a library's folder on this
// computer made that library's path, and the call's library set to it: the
// folder gate and the tool then see one and the same path. A call whose
// paths are in two libraries' folders, or in another library than the one
// it names, is answered with why.
func (m *Module) libraryPaths(r *http.Request, name string, args map[string]any, ctx ToolCtx) (map[string]any, *Outcome) {
	keys := pathArgsOf(name, args)
	if len(keys) == 0 {
		return args, nil
	}
	var roots []localRoot
	found := false
	for _, k := range keys {
		eachPath(args, k, func(p string) string {
			if kind, abs := computerPath(p); kind != inLibrary && abs != "" {
				found = true
			}
			return p
		})
	}
	if !found {
		return args, nil
	}
	// Found before the gate decides on the call, on a request closed to
	// the shared library, as placeOfCall finds its place: nothing is read
	// there. The main library's folder is the configured one.
	if r != nil {
		r = r.WithContext(foldergate.Close(r.Context(), foldergate.NotKnownRefusal()))
	}
	roots = m.localRoots(r, ctx)
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	var in *localRoot
	var clash string
	for _, k := range keys {
		eachPath(out, k, func(p string) string {
			kind, abs := computerPath(p)
			if kind == inLibrary {
				return p
			}
			l, rel, ok := rootOf(roots, abs)
			if !ok {
				return p
			}
			if in != nil && in.id != l.id {
				clash = p
				return p
			}
			in = &l
			if rel == "" {
				return "/"
			}
			return rel
		})
	}
	if in == nil {
		return args, nil
	}
	if clash != "" {
		return args, &Outcome{Result: "One call works in one library: " + clash + " is in the folder of another library than " + in.label + ". Nothing was done. To move or copy between libraries, use transfer_files.", Summary: "two libraries", Failed: true}
	}
	if noLibraryArg[name] {
		// A tool that works in the main library alone: a path in its folder
		// is its path; one in another library's folder is not done there.
		if in.id != kb.PrimaryID {
			return args, &Outcome{Result: name + " works in " + m.primaryLabel() + " only, and the path given is in the folder of " + in.label + ". Nothing was done.", Summary: "another library", Failed: true}
		}
		return out, nil
	}
	if named := jsTrim(argString(args, "library")); named != "" && !m.sameLibrary(r, ctx, named, in.id) {
		return args, &Outcome{Result: "The path given is in the folder of " + in.label + ", and the call names " + named + ". Nothing was done. Name " + in.label + " as the library, with the path in it.", Summary: "two libraries", Failed: true}
	}
	out["library"] = in.id
	return out, nil
}

// libraryPathsJSON is libraryPaths for a call's arguments as the model
// sent them: the same text where no path changed.
func (m *Module) libraryPathsJSON(r *http.Request, name, argsJSON string, ctx ToolCtx) (string, *Outcome) {
	in := callArgs(argsJSON)
	out, wrong := m.libraryPaths(r, name, in, ctx)
	if wrong != nil || reflect.ValueOf(out).Pointer() == reflect.ValueOf(in).Pointer() {
		return argsJSON, wrong
	}
	b, err := json.Marshal(out)
	if err != nil {
		return argsJSON, nil
	}
	return string(b), nil
}

// sameLibrary says whether named (an id or a name) is the library id.
func (m *Module) sameLibrary(r *http.Request, ctx ToolCtx, named, id string) bool {
	if strings.EqualFold(named, id) {
		return true
	}
	if p, ok := m.placeNamed(r, named); ok {
		return p.id() == id
	}
	if m.Corpus != nil {
		if l, err := m.namedLibrary(named, ctx); err == nil {
			return l.ID == id
		}
	}
	return false
}

// outsidePaths is the answer to a call one of whose paths names a place on
// the computer outside every library, or would make a new folder at a
// library's top from a path with a slash in front; nil where none does. It
// runs after libraryPaths, on the request the folder gate marked, so a
// path inside a library's folder is already that library's, and a look at
// the shared library's top goes no further than the person may.
func (m *Module) outsidePaths(r *http.Request, name string, args map[string]any, ctx ToolCtx) *Outcome {
	var place string
	var found pathFound
	for _, k := range pathArgsOf(name, args) {
		eachPath(args, k, func(p string) string {
			if place == "" {
				if f := m.outside(r, name, k, args, ctx, p); f.out || f.newTop != "" {
					place, found = jsTrim(p), f
				}
			}
			return p
		})
	}
	switch {
	case place == "":
		return nil
	case found.newTop != "":
		return m.newTopAnswer(r, name, args, place, found)
	}
	return m.outsideAnswer(r, name, place, found.own)
}

// tieNote is the note a read's answer ends with where its path from the
// root is the library's and the computer's alike (outside, tie): the
// computer the Studio runs on has one there too. It is the Studio's note,
// in brackets as the read tools' other notes are ([source: ...],
// [truncated; ...]), and goes in a paragraph of its own (withNote), so it
// is not taken for the file's text or a listing's last line. "" for none.
func (m *Module) tieNote(r *http.Request, name string, args map[string]any, ctx ToolCtx) string {
	if changesFiles[name] {
		return ""
	}
	note := ""
	for _, k := range pathArgsOf(name, args) {
		eachPath(args, k, func(p string) string {
			if note == "" && m.outside(r, name, k, args, ctx, p).tie {
				note = "[the Studio's note: the computer the Studio runs on has " + jsTrim(p) + " too, outside every library; what is above is the library's.]"
			}
			return p
		})
	}
	return note
}

// withNote is result with note after it in a paragraph of its own: one
// blank line between, the result's own text as it is.
func withNote(result, note string) string {
	switch {
	case note == "":
		return result
	case strings.HasSuffix(result, "\n"):
		return result + "\n" + note
	}
	return result + "\n\n" + note
}

// changesFiles are the library tools that write, move or remove a file.
var changesFiles = map[string]bool{
	"write_kb_file": true, "edit_kb_file": true, "copy_kb_files": true, "move_kb_files": true,
	"rename_kb_file": true, "delete_kb_files": true, "apply_labels": true,
}

// makesAt says whether the argument key of tool name is where something
// new is made (a file written, a copy's or a move's destination), and
// whether it is a folder (one part is then a new folder) or a file (one
// part is a file at the top).
func makesAt(name, key string) (makes, folder bool) {
	switch {
	case name == "write_kb_file" && key == "path":
		return true, false
	case (name == "copy_kb_files" || name == "move_kb_files") && key == "dest":
		return true, true
	}
	return false, false
}

// pathFound is what outside finds of a path.
type pathFound struct {
	// out: a place on the computer outside every library. own: how to name
	// a library or a library's folder of the same name instead (ownName).
	out bool
	own string
	// newTop: the call would make a new folder of this name at a library's
	// top from a path with a slash in front, a folder neither the library
	// nor this computer has; bare is the path without the slash, and
	// unknown says the library's top cannot be seen from here.
	newTop, bare string
	unknown      bool
	// tie: the path is the library's and the computer's alike, to its end.
	tie bool
}

// outside is what p, the argument key of a call of tool name, names: a
// place on the computer outside every library, and, where a library of
// the same name or a folder of that name at the top of a library the call
// works in is (or may be) there, how to name it: p without the slash in
// front (ownName).
//
//   - A folder at a computer's root on the systems a person's computer may
//     be (computerTops: /home, /Users, /var, ...) is the computer's even
//     where the library has a folder of that name, as some have from the
//     old fault, or a library has that name (one made of a home folder):
//     such a path is the computer's far more often than not, and the
//     library or its folder is named without the slash.
//   - Another folder at this computer's root (/data, /shared, ...) is the
//     library's where its top has one of that name, unless more of the path
//     is there on the computer than in the library. Where the library's top
//     cannot be seen from here (another computer), a read goes there as
//     before, and a call that changes files is refused.
//   - A library with another name at the front of the path ("/My
//     library/a.md") is that library's.
//   - Any other first folder: a call that makes something (makesAt) makes
//     no new folder at a library's top from it, where no library the call
//     works in has it (or its top cannot be seen); a file at the top
//     ("/w.csv") is the library's. A read is the library's.
func (m *Module) outside(r *http.Request, name, key string, args map[string]any, ctx ToolCtx, p string) pathFound {
	kind, abs := computerPath(p)
	switch kind {
	case inLibrary:
		return pathFound{}
	case onComputer:
		return pathFound{out: true}
	case homeNamed:
		t := jsTrim(p)
		tops, unknown := m.atLibraryTop(r, args, ctx)
		return pathFound{out: !unknown && topWith(tops, t[:strings.IndexAny(t, `/\`)]) == nil}
	}
	parts := strings.Split(strings.TrimLeft(abs, "/"), "/")
	first := parts[0]
	if first == "" {
		return pathFound{}
	}
	bare := strings.Join(parts, "/")
	computer := computerTops[strings.ToLower(first)]
	if !computer && !rootHas(first) {
		makes, folder := makesAt(name, key)
		if !makes || !folder && len(parts) < 2 {
			return pathFound{}
		}
		if _, _, ok := m.splitNamed(r, abs); ok {
			return pathFound{}
		}
		tops, unknown := m.atLibraryTop(r, args, ctx)
		if !unknown && topWith(tops, first) != nil {
			return pathFound{}
		}
		return pathFound{newTop: first, bare: bare, unknown: unknown}
	}
	if !computer {
		if _, _, ok := m.splitNamed(r, abs); ok {
			return pathFound{}
		}
	}
	tops, unknown := m.atLibraryTop(r, args, ctx)
	folder := topWith(tops, first)
	var library *place
	if computer {
		if q, ok := m.libraryNameAt(r, first); ok && !q.lib.Primary {
			library = &q
		}
	}
	var in *libTop
	switch {
	case folder != nil:
		in = folder
	case unknown:
		named := jsTrim(argString(args, "library"))
		in = &libTop{id: named, label: m.libraryShown(r, named)}
	}
	own := m.ownName(r, args, bare, library, in)
	switch {
	case computer:
		return pathFound{out: true, own: own}
	case unknown:
		return pathFound{out: changesFiles[name], own: own}
	case folder == nil:
		return pathFound{out: true}
	}
	onComputer, inLib := depthOnComputer(parts), depthIn(tops, parts)
	if onComputer > inLib {
		return pathFound{out: true, own: own}
	}
	return pathFound{tie: onComputer == inLib && onComputer == len(parts)}
}

// ownName is how to name bare's first part, a library of that name or a
// folder of that name at the top of the library in, rather than the place
// on the computer, each with what reaches it: the path without the slash
// in front reaches the library of that name, and the folder where no such
// library takes it first or the call names the folder's library; else the
// call names the folder's library as well. "" where there is neither.
func (m *Module) ownName(r *http.Request, args map[string]any, bare string, library *place, in *libTop) string {
	first, _, _ := strings.Cut(bare, "/")
	s := ""
	if library != nil {
		s += " Where the user means the library " + library.label() + ", name the path without the slash in front: " + bare + "."
	}
	if in != nil {
		named := jsTrim(argString(args, "library"))
		if library == nil || named != "" && m.sameLibrary(r, ToolCtx{}, named, in.id) {
			s += " Where the user means the folder " + first + " at the top of " + in.label + ", name the path without the slash in front: " + bare + "."
		} else {
			s += " Where the user means the folder " + first + " at the top of " + in.label + `, name that library in the call as well, library "` + in.id + `", with the same path: ` + bare + "."
		}
	}
	return s
}

// libTop is a library the call works in, and what it has at a path from
// its top: a folder, where folder is set.
type libTop struct {
	id, label string
	has       func(rel string, folder bool) bool
}

// topWith is the first of tops with a folder rel at its top, nil for none.
func topWith(tops []libTop, rel string) *libTop {
	for i := range tops {
		if tops[i].has(rel, true) {
			return &tops[i]
		}
	}
	return nil
}

// depthIn is how many of parts, from the front, the library that has the
// most of them has.
func depthIn(tops []libTop, parts []string) int {
	most := 0
	for _, t := range tops {
		n := 0
		for n < len(parts) && t.has(strings.Join(parts[:n+1], "/"), n+1 < len(parts)) {
			n++
		}
		most = max(most, n)
	}
	return most
}

// depthOnComputer is how many of parts, from the front, are there from
// this computer's root.
func depthOnComputer(parts []string) int {
	n := 0
	for n < len(parts) {
		st, err := os.Stat("/" + strings.Join(parts[:n+1], "/"))
		if err != nil || (n+1 < len(parts) && !st.IsDir()) {
			break
		}
		n++
	}
	return n
}

// rootHas says whether this computer has a folder named first at its root.
func rootHas(first string) bool {
	if runtime.GOOS == "windows" || strings.ContainsAny(first, `\`) {
		return false
	}
	st, err := os.Stat("/" + first)
	return err == nil && st.IsDir()
}

// atLibraryTop is what the libraries the call works in have at their tops:
// the one it names, else the main library, the person's own and the chat's
// libraries on this computer. unknown is set where the call names a library
// whose top cannot be looked at here (on another computer).
func (m *Module) atLibraryTop(r *http.Request, args map[string]any, ctx ToolCtx) (tops []libTop, unknown bool) {
	if named := jsTrim(argString(args, "library")); named != "" {
		if p, ok := m.placeNamed(r, named); ok {
			if top, known := placeTopHas(p); known {
				return []libTop{top}, false
			}
		}
		if m.Corpus != nil {
			if l, err := m.namedLibrary(named, ctx); err == nil {
				if l.Primary {
					top, _ := placeTopHas(m.mainPlace(r))
					return []libTop{top}, false
				}
				if l.Site == "" && l.SourceRoot != "" && l.Bucket == nil {
					return []libTop{rootTopHas(l.ID, l.Label, l.SourceRoot)}, false
				}
			}
		}
		return nil, true
	}
	top, _ := placeTopHas(m.mainPlace(r))
	tops = append(tops, top)
	if own, ok := ownSpaceLib(r); ok {
		if top, known := placeTopHas(place{m: m, r: r, lib: own, space: true}); known {
			tops = append(tops, top)
		}
	}
	if m.Corpus != nil && m.Corpus.Reg != nil {
		for _, l := range m.viewerLibraries(ctx) {
			if !l.Primary && l.Site == "" && l.SourceRoot != "" && l.Bucket == nil {
				tops = append(tops, rootTopHas(l.ID, l.Label, l.SourceRoot))
			}
		}
	}
	return tops, false
}

// placeTopHas is what p has at a path from its top; known is false where
// that cannot be seen from here.
func placeTopHas(p place) (top libTop, known bool) {
	top = libTop{id: p.id(), label: p.label()}
	switch {
	case p.lib.Primary:
		top.has = func(rel string, folder bool) bool {
			if folder {
				return p.folderAt(rel)
			}
			return p.exists(rel)
		}
		return top, true
	case p.space && kb.FilesOf(p.lib) != nil:
		top.has = func(rel string, folder bool) bool {
			if folder {
				return p.isFolder(rel)
			}
			return p.exists(rel)
		}
		return top, true
	case p.lib.SourceRoot != "" && !p.lib.Elsewhere():
		return rootTopHas(p.id(), p.label(), p.lib.SourceRoot), true
	}
	top.has = func(string, bool) bool { return false }
	return top, false
}

// rootTopHas is what the folder root of library id has at a path in it.
func rootTopHas(id, label, root string) libTop {
	return libTop{id: id, label: label, has: func(rel string, folder bool) bool {
		abs, err := kb.Resolve(rel, root)
		if err != nil {
			return false
		}
		st, err := os.Stat(abs)
		return err == nil && (!folder || st.IsDir())
	}}
}

// pikoHere says whether piko may be offered to work on this computer: the
// Studio offers its own host as a site (agentsites).
var pikoHere = func(m *Module) bool { return m.localAgents() }

// onThisComputer says whether the first folder of abs, a place on the
// computer, is on the computer the Studio runs on.
func onThisComputer(abs string) bool {
	if abs == "" {
		return false
	}
	first := abs
	for {
		up := filepath.Dir(first)
		if up == first || filepath.Dir(up) == up {
			break
		}
		first = up
	}
	_, err := os.Stat(first)
	return err == nil
}

// elsewhere is the way out offered for a place on a computer: piko, only
// where the place is on the computer the Studio runs on and piko works
// there; a caller on the Studio's MCP route (piko's Studio tools) is told
// to use its own file tools. verb is what would be done there.
func (m *Module) elsewhere(r *http.Request, place, verb string) string {
	_, abs := computerPath(place)
	switch {
	case r != nil && r.URL != nil && r.URL.Path == "/api/mcp":
		return ", or, where you run on that computer, " + verb + " with your own file tools, after asking the user"
	case onThisComputer(abs) && pikoHere(m):
		return ", or tell them piko can " + verb + " after asking them"
	}
	return ""
}

// saveInstead is what a write's answer says to do instead of writing on a
// computer: a file in a library, with its link.
func (m *Module) saveInstead(r *http.Request, place string) string {
	base := strings.TrimSpace(place[strings.LastIndexAny(place, `/\`)+1:])
	if base == "" || base == "~" {
		base = "the file's name"
	}
	return "save the file in a library instead (such as " + base + " at its top) and give them its link, from which they can download it" + m.elsewhere(r, place, "write it there") + ". Either way, tell them where the file is."
}

// outsideAnswer is a tool's answer to a path that names place, a place on
// a computer outside every library: what the tool does, that nothing was
// done, and what can be. own, where set, says how to name a library or a
// library's folder of the same name (ownName).
func (m *Module) outsideAnswer(r *http.Request, name, place, own string) *Outcome {
	_, abs := computerPath(place)
	here := onThisComputer(abs)
	viaMCP := r != nil && r.URL != nil && r.URL.Path == "/api/mcp"
	where := place + " is a place on a computer other than the one the Studio runs on, outside every library"
	if here {
		where = place + " is a place on the computer the Studio runs on, outside every library"
	}
	var says string
	switch name {
	case "write_kb_file", "edit_kb_file":
		says = "Not written: " + where + ", and " + name + " writes in libraries only. Nothing was made." + own + " Tell the user so, then " + m.saveInstead(r, place)
	case "copy_kb_files", "move_kb_files", "rename_kb_file", "delete_kb_files", "apply_labels":
		says = "Nothing was done: " + where + ", and " + name + " works in libraries only." + own + " To put a library's files there, the user can download them from the Library" + m.elsewhere(r, place, "copy them there") + "."
	default:
		says = where + ": " + name + " reads libraries only, so it was not read."
		switch {
		case viaMCP:
			says += " Where you run on that computer, read it with your own file tools, after asking the user."
		case here && pikoHere(m):
			says += " piko can read it there after asking the user."
		}
		if own != "" {
			says += own
		} else {
			says += " A path in a library is written from its top, such as notes/a.md."
		}
	}
	return &Outcome{Result: says, Summary: "outside the libraries: " + jsTrimTo(place, 80), Failed: true}
}

// newTopAnswer is the answer of a call that would make a new folder at a
// library's top from place, a path with a slash in front whose first
// folder neither the library nor this computer has (pathFound.newTop):
// nothing is done; without the slash it is made in the library; a folder
// on a computer is outside every library, with the ways out outsideAnswer
// gives.
func (m *Module) newTopAnswer(r *http.Request, name string, args map[string]any, place string, f pathFound) *Outcome {
	neither := "neither the library nor the computer the Studio runs on has a folder " + f.newTop + " at its top"
	if f.unknown {
		neither = "the computer the Studio runs on has no folder " + f.newTop + " at its root, and the top of " + m.libraryShown(r, jsTrim(argString(args, "library"))) + " cannot be seen from here"
	}
	rule := ", and " + name + " makes no new folder at a library's top from a path with a slash in front."
	var says string
	switch name {
	case "write_kb_file":
		says = "Not written: " + neither + rule + " Nothing was made. To make it in the library, name the path without the slash in front: " + f.bare +
			". If a folder on a computer was meant, it is outside every library: tell the user so, then " + m.saveInstead(r, place)
	default:
		says = "Nothing was done: " + neither + rule + " To make it in the library, name the destination without the slash in front: " + f.bare +
			". If a folder on a computer was meant, it is outside every library: the user can download the files from the Library" + m.elsewhere(r, place, "copy them there") + "."
	}
	return &Outcome{Result: says, Summary: "no new folder at the top: " + jsTrimTo(f.newTop, 80), Failed: true}
}

// libraryShown is the name of the library a call names, as people see it.
func (m *Module) libraryShown(r *http.Request, named string) string {
	if p, ok := m.placeNamed(r, named); ok {
		return p.label()
	}
	if m.Corpus != nil {
		if l, err := m.namedLibrary(named, ToolCtx{}); err == nil && l.Label != "" {
			return l.Label
		}
	}
	return named
}

func jsTrimTo(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
