package search

import (
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/nested"
)

// A search, or a query, across libraries whose folders hold one another
// gives a file both found once, under the closer library
// (nested.Nesting).

// libFolders is the folder of each library of libs that has one the
// Studio can name: on this computer, the library's folder with links
// followed; on another system, the folder its target names there, on the
// host the Studio reaches it as. hostKeys are the remote libraries'
// RemoteHostKey, nil where none was found.
func (e *Engine) libFolders(libs []libraries.Library, hostKeys map[string]*string) []nested.Folder {
	if len(libs) < 2 {
		return nil
	}
	var out []nested.Folder
	remotes := 0
	for _, l := range libs {
		if l.Remote() && l.Bucket == nil && l.ReadThrough == nil && hostKeys[l.ID] != nil {
			remotes++
		}
	}
	for i, l := range libs {
		// On this computer: a library's folder, unless it is a bucket's,
		// one read through another host, a person's own on their system,
		// or not known.
		if l.Bucket == nil && l.ReadThrough == nil && !l.Remote() && l.Site == "" {
			if l.SourceRoot != "" {
				out = append(out, nested.Folder{ID: l.ID, Root: nested.RealFolder(l.SourceRoot), IndexRoot: l.IndexRoot, Order: i})
			}
			continue
		}
		if remotes < 2 || !l.Remote() || l.Bucket != nil || l.ReadThrough != nil || hostKeys[l.ID] == nil {
			continue
		}
		t, err := e.Target(l.IndexRoot)
		if err != nil || t == nil || t.SourceRoot == "" {
			continue
		}
		out = append(out, nested.Folder{ID: l.ID, Host: "remote\x00" + *hostKeys[l.ID], Root: strings.TrimRight(t.SourceRoot, "/"), IndexRoot: l.IndexRoot, Order: i})
	}
	return out
}

// nestingFor is the nesting of libs' folders, finding the remote
// libraries' hosts itself, only where two or more are remote: a remote
// library and one here are never on one computer as far as the Studio
// can tell.
func (e *Engine) nestingFor(libs []libraries.Library) *nested.Nesting {
	if len(libs) < 2 {
		return nil
	}
	hostKeys := map[string]*string{}
	remote := 0
	for _, l := range libs {
		if l.Remote() && l.Bucket == nil && l.ReadThrough == nil {
			remote++
		}
	}
	if remote > 1 {
		for _, l := range libs {
			if !l.Remote() {
				continue
			}
			if k, err := e.RemoteHostKey(l.IndexRoot); err == nil && k != "" {
				hostKeys[l.ID] = &k
			}
		}
	}
	return nested.Of(e.libFolders(libs, hostKeys))
}

// moveHits gives each hit of a file a closer library also found to that
// library (Nesting.Moves), hits tagged library-id + sep + path.
func moveHits(n *nested.Nesting, lists ...[]gufi.SearchHit) {
	if n == nil {
		return
	}
	var tags []string
	for _, l := range lists {
		for _, h := range l {
			tags = append(tags, h.Path)
		}
	}
	moved := n.Moves(tags, sep)
	for _, l := range lists {
		for i := range l {
			if to, ok := moved[l[i].Path]; ok {
				l[i].Path = to
			}
		}
	}
}

// dropRows leaves out each row of a file (or folder) a closer library
// also gave, rows tagged with their library, col the column with the path
// within it; the closer library's own row stays. A cell that is not a
// path within the library (the top folder, printed whole) is kept.
func dropRows(n *nested.Nesting, rows []tagged, col int) []tagged {
	if n == nil || col < 0 {
		return rows
	}
	tags := make([]string, len(rows))
	for i, t := range rows {
		if col < len(t.row) && t.row[col] != "" && !strings.HasPrefix(t.row[col], "/") {
			tags[i] = t.id + sep + t.row[col]
		}
	}
	moved := n.Moves(tags, sep)
	if len(moved) == 0 {
		return rows
	}
	var out []tagged
	for i, t := range rows {
		if _, ok := moved[tags[i]]; ok && tags[i] != "" {
			continue
		}
		out = append(out, t)
	}
	return out
}

// nestedTotals is what a total added up across libraries says of the ones
// inside another's folder: only of a pair where both gave rows, the only
// case where a file there can be counted twice; "" where none did.
func nestedTotals(n *nested.Nesting, gave map[string]bool, labels map[string]string) string {
	var said []string
	for _, p := range n.Pairs() {
		if gave[p[0]] && gave[p[1]] {
			said = append(said, labels[p[0]]+" is inside "+labels[p[1]])
		}
	}
	if len(said) == 0 {
		return ""
	}
	return strings.Join(said, ", ") + ": files there are counted in both."
}

// JoinNested is hits, of a search of libs with JoinLater, with each hit of
// a file a closer library also gave left out, at most limit of them.
func (e *Engine) JoinNested(libs []libraries.Library, hits []ScopedHit, limit int) []ScopedHit {
	if n := e.nestingFor(libs); n != nil {
		tags := make([]string, len(hits))
		for i, h := range hits {
			tags[i] = h.Library.ID + sep + h.Path
		}
		moved := n.Moves(tags, sep)
		if len(moved) > 0 {
			out := []ScopedHit{}
			for i, h := range hits {
				if _, ok := moved[tags[i]]; !ok {
					out = append(out, h)
				}
			}
			hits = out
		}
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
