// Package nested says which of several libraries' folders hold one
// another on one computer, and which of them a file both hold is under.
package nested

import (
	"path/filepath"
	"sort"
	"strings"
)

// A folder can be a library of its own and also be inside another
// library's folder (notes/inner beside notes). Each library has its own
// index, so a search across both finds such a file once in each. A hit is
// one file on one computer: where two searched libraries both found it,
// it is given once, under the library whose folder is closest to it (the
// inner one). A file only the outer library found keeps its hit there,
// whatever the reason the inner one has none (its skip list, names only,
// an index behind by a sync, a search that failed or ran out of time).
// Only the libraries searched take part, which are the ones the viewer
// sees.

// Folder is a searched library's folder: the computer it is on and the
// folder there, slash-separated, links followed where it is on this one.
type Folder struct {
	ID, Host, Root, IndexRoot string
	Order                     int
}

// Nesting is the searched libraries whose folders hold one another; nil
// where none do, which is nearly always.
type Nesting struct {
	by map[string]Folder
	// Max is how many of the libraries hold one file at most: each of
	// them can find it, so a walk that asks for Max times as many rows
	// still has as many files once they are given once.
	Max int
}

// folderHolds is whether dir is outer or inside it.
func folderHolds(outer, dir string) bool {
	if outer == dir {
		return true
	}
	if strings.HasSuffix(outer, "/") {
		return strings.HasPrefix(dir, outer)
	}
	return strings.HasPrefix(dir, outer+"/")
}

func joinRel(root, rel string) string {
	if rel == "" {
		return root
	}
	if strings.HasSuffix(root, "/") {
		return root + rel
	}
	return root + "/" + rel
}

// Of is the libraries of fs whose folder holds another's or is
// inside it, on the same computer; nil when there are none.
func Of(fs []Folder) *Nesting {
	var n *Nesting
	for i, a := range fs {
		depth := 0
		for _, b := range fs {
			if a.Host == b.Host && folderHolds(b.Root, a.Root) {
				depth++
			}
		}
		if depth < 2 {
			continue
		}
		if n == nil {
			n = &Nesting{by: map[string]Folder{}}
		}
		n.Max = max(n.Max, depth)
		for j, b := range fs {
			if i != j && a.Host == b.Host && folderHolds(b.Root, a.Root) {
				n.by[a.ID] = a
				n.by[b.ID] = b
			}
		}
	}
	return n
}

// Depth is n.Max, 1 for no nesting.
func (n *Nesting) Depth() int {
	if n == nil {
		return 1
	}
	return n.Max
}

// file is where a library's hit is: its library's folder and the file's
// key (computer and path), false where the library takes no part.
func (n *Nesting) file(id, rel string) (Folder, string, bool) {
	if n == nil {
		return Folder{}, "", false
	}
	f, ok := n.by[id]
	if !ok {
		return Folder{}, "", false
	}
	return f, f.Host + "\x00" + joinRel(f.Root, filepath.ToSlash(rel)), true
}

// closer is whether a's folder is closer to a file both hold than b's: the
// deeper folder, or for one folder added twice the library listed first.
func closer(a, b Folder) bool {
	if len(a.Root) != len(b.Root) {
		return len(a.Root) > len(b.Root)
	}
	return a.Order < b.Order
}

// Moves is, for hits tagged library-id + sep + path, the new tag of each
// hit whose file a closer library also found: that library's id and the
// path within its folder. Hits of a file no closer library found are not
// in it.
func (n *Nesting) Moves(tagged []string, sep string) map[string]string {
	if n == nil {
		return nil
	}
	best := map[string]Folder{}
	type at struct {
		f   Folder
		key string
	}
	where := make([]at, len(tagged))
	for i, t := range tagged {
		j := strings.Index(t, sep)
		if j < 0 {
			continue
		}
		f, key, ok := n.file(t[:j], t[j+1:])
		if !ok {
			continue
		}
		where[i] = at{f, key}
		if b, ok := best[key]; !ok || closer(f, b) {
			best[key] = f
		}
	}
	out := map[string]string{}
	for i, t := range tagged {
		w := where[i]
		if w.key == "" {
			continue
		}
		b := best[w.key]
		if b.ID == w.f.ID {
			continue
		}
		full := w.key[len(w.f.Host)+1:]
		rel := ""
		if full != b.Root {
			rel = strings.TrimPrefix(full[len(b.Root):], "/")
		}
		out[t] = b.ID + sep + rel
	}
	return out
}

// RealFolder is dir, absolute, with its links followed where it can be.
func RealFolder(dir string) string {
	a, err := filepath.Abs(dir)
	if err != nil {
		a = dir
	}
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	return filepath.ToSlash(filepath.Clean(a))
}

// Pairs is each library of n inside another's folder, with the library
// whose folder is nearest around it: [inner id, outer id], in libs order.
func (n *Nesting) Pairs() [][2]string {
	if n == nil {
		return nil
	}
	var fs []Folder
	for _, f := range n.by {
		fs = append(fs, f)
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].Order < fs[j].Order })
	var out [][2]string
	for _, a := range fs {
		var near *Folder
		for j, b := range fs {
			if a.ID == b.ID || a.Host != b.Host || !folderHolds(b.Root, a.Root) || closer(b, a) {
				continue
			}
			if near == nil || closer(b, *near) {
				near = &fs[j]
			}
		}
		if near != nil {
			out = append(out, [2]string{a.ID, near.ID})
		}
	}
	return out
}
