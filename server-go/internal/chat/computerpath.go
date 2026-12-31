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
// the computer outside every library, nil where none does. It runs after
// libraryPaths, on the request the folder gate marked, so a path inside a
// library's folder is already that library's, and a look at the shared
// library's top goes no further than the person may.
func (m *Module) outsidePaths(r *http.Request, name string, args map[string]any, ctx ToolCtx) *Outcome {
	var place, own string
	for _, k := range pathArgsOf(name, args) {
		eachPath(args, k, func(p string) string {
			if place == "" {
				if out, o := m.outside(r, name, args, ctx, p); out {
					place, own = jsTrim(p), o
				}
			}
			return p
		})
	}
	if place == "" {
		return nil
	}
	return m.outsideAnswer(r, name, place, own)
}

// changesFiles are the library tools that write, move or remove a file.
var changesFiles = map[string]bool{
	"write_kb_file": true, "edit_kb_file": true, "copy_kb_files": true, "move_kb_files": true,
	"rename_kb_file": true, "delete_kb_files": true, "apply_labels": true,
}

// outside says whether p names a place on the computer outside every
// library, and, where a library of the same name, or a folder of that name
// at the top of the library the call works in, is (or may be) there, how
// to name it: p without the slash in front (ownName).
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
func (m *Module) outside(r *http.Request, name string, args map[string]any, ctx ToolCtx, p string) (bool, string) {
	kind, abs := computerPath(p)
	switch kind {
	case inLibrary:
		return false, ""
	case onComputer:
		return true, ""
	case homeNamed:
		t := jsTrim(p)
		tops, unknown := m.atLibraryTop(r, args, ctx)
		return !unknown && !anyHas(tops, t[:strings.IndexAny(t, `/\`)], true), ""
	}
	parts := strings.Split(strings.TrimLeft(abs, "/"), "/")
	first := parts[0]
	if first == "" {
		return false, ""
	}
	computer := computerTops[strings.ToLower(first)]
	if !computer && !rootHas(first) {
		return false, ""
	}
	if !computer {
		if _, _, ok := m.splitNamed(r, abs); ok {
			return false, ""
		}
	}
	tops, unknown := m.atLibraryTop(r, args, ctx)
	has := unknown || anyHas(tops, first, true)
	library := ""
	if computer {
		if q, ok := m.libraryNameAt(r, first); ok && !q.lib.Primary {
			library = q.label()
		}
	}
	own := ownName(strings.Join(parts, "/"), library, has)
	switch {
	case computer:
		return true, own
	case unknown:
		return changesFiles[name], own
	case !has:
		return true, ""
	}
	return depthOnComputer(parts) > depthIn(tops, parts), own
}

// ownName is how to name bare's first part, a library's name or a folder at
// the library's top, rather than the place on the computer: the path
// without the slash in front. "" where there is neither.
func ownName(bare, library string, folder bool) string {
	first, _, _ := strings.Cut(bare, "/")
	var means string
	switch {
	case library != "" && folder:
		means = "the library " + library + " or the folder " + first + " at the library's top"
	case library != "":
		means = "the library " + library
	case folder:
		means = "the folder " + first + " at the library's top"
	default:
		return ""
	}
	return " Where the user means " + means + ", name the path without the slash in front: " + bare + "."
}

// topHas says whether a library has something at rel, a path from its top:
// a folder, where folder is set.
type topHas func(rel string, folder bool) bool

func anyHas(tops []topHas, rel string, folder bool) bool {
	for _, has := range tops {
		if has(rel, folder) {
			return true
		}
	}
	return false
}

// depthIn is how many of parts, from the front, the library that has the
// most of them has.
func depthIn(tops []topHas, parts []string) int {
	most := 0
	for _, has := range tops {
		n := 0
		for n < len(parts) && has(strings.Join(parts[:n+1], "/"), n+1 < len(parts)) {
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
func (m *Module) atLibraryTop(r *http.Request, args map[string]any, ctx ToolCtx) (tops []topHas, unknown bool) {
	if named := jsTrim(argString(args, "library")); named != "" {
		if p, ok := m.placeNamed(r, named); ok {
			if has, known := placeTopHas(p); known {
				return []topHas{has}, false
			}
		}
		if m.Corpus != nil {
			if l, err := m.namedLibrary(named, ctx); err == nil {
				if l.Primary {
					has, _ := placeTopHas(m.mainPlace(r))
					return []topHas{has}, false
				}
				if l.Site == "" && l.SourceRoot != "" && l.Bucket == nil {
					return []topHas{rootTopHas(l.SourceRoot)}, false
				}
			}
		}
		return nil, true
	}
	has, _ := placeTopHas(m.mainPlace(r))
	tops = append(tops, has)
	if own, ok := ownSpaceLib(r); ok {
		if has, known := placeTopHas(place{m: m, r: r, lib: own, space: true}); known {
			tops = append(tops, has)
		}
	}
	if m.Corpus != nil && m.Corpus.Reg != nil {
		for _, l := range m.viewerLibraries(ctx) {
			if !l.Primary && l.Site == "" && l.SourceRoot != "" && l.Bucket == nil {
				tops = append(tops, rootTopHas(l.SourceRoot))
			}
		}
	}
	return tops, false
}

// placeTopHas is what p has at a path from its top; known is false where
// that cannot be seen from here.
func placeTopHas(p place) (has topHas, known bool) {
	switch {
	case p.lib.Primary:
		return func(rel string, folder bool) bool {
			if folder {
				return p.folderAt(rel)
			}
			return p.exists(rel)
		}, true
	case p.space && kb.FilesOf(p.lib) != nil:
		return func(rel string, folder bool) bool {
			if folder {
				return p.isFolder(rel)
			}
			return p.exists(rel)
		}, true
	case p.lib.SourceRoot != "" && !p.lib.Elsewhere():
		return rootTopHas(p.lib.SourceRoot), true
	}
	return func(string, bool) bool { return false }, false
}

// rootTopHas is what the folder root has at a path in it.
func rootTopHas(root string) topHas {
	return func(rel string, folder bool) bool {
		abs, err := kb.Resolve(rel, root)
		if err != nil {
			return false
		}
		st, err := os.Stat(abs)
		return err == nil && (!folder || st.IsDir())
	}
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

// outsideAnswer is a tool's answer to a path that names place, a place on
// a computer outside every library: what the tool does, that nothing was
// done, and what can be. own, where set, says how to name a library or a
// library's folder of the same name (ownName). piko is offered only where the place is on the
// computer the Studio runs on and piko works there; a caller on the
// Studio's MCP route (piko's Studio tools) is told to use its own file
// tools.
func (m *Module) outsideAnswer(r *http.Request, name, place, own string) *Outcome {
	_, abs := computerPath(place)
	here := onThisComputer(abs)
	viaMCP := r != nil && r.URL != nil && r.URL.Path == "/api/mcp"
	other := func(verb string) string {
		switch {
		case viaMCP:
			return ", or, where you run on that computer, " + verb + " with your own file tools, after asking the user"
		case here && pikoHere(m):
			return ", or tell them piko can " + verb + " after asking them"
		}
		return ""
	}
	where := place + " is a place on a computer other than the one the Studio runs on, outside every library"
	if here {
		where = place + " is a place on the computer the Studio runs on, outside every library"
	}
	var says string
	switch name {
	case "write_kb_file", "edit_kb_file":
		base := strings.TrimSpace(place[strings.LastIndexAny(place, `/\`)+1:])
		if base == "" || base == "~" {
			base = "the file's name"
		}
		says = "Not written: " + where + ", and " + name + " writes in libraries only. Nothing was made." + own + " Tell the user so, then save the file in a library instead (such as " + base +
			" at its top) and give them its link, from which they can download it" + other("write it there") + ". Either way, tell them where the file is."
	case "copy_kb_files", "move_kb_files", "rename_kb_file", "delete_kb_files", "apply_labels":
		says = "Nothing was done: " + where + ", and " + name + " works in libraries only." + own + " To put a library's files there, the user can download them from the Library" + other("copy them there") + "."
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

func jsTrimTo(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
