package search

import (
	"path"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// FilePlace is where a hit's file (rel, its path in library l) is, for a
// person to copy: its path on the computer that holds it, and that
// computer's name for a library on another one ("" for this computer).
// Both are "" where the Studio does not know the folder of its originals,
// for the main library, whose path in the library is what is shown, and
// for the shared library read as the person, whose system is not named.
func (e *Engine) FilePlace(l libraries.Library, rel string) (where, host string) {
	if l.Primary || e.readsAsPersonRoot(l.IndexRoot) || l.Bucket != nil {
		return "", ""
	}
	if !l.Remote() {
		if l.SourceRoot == "" {
			return "", ""
		}
		return filepath.Join(l.SourceRoot, filepath.FromSlash(rel)), ""
	}
	if t, err := e.Target(l.IndexRoot); err == nil && t != nil && t.SourceRoot != "" {
		return path.Join(t.SourceRoot, rel), remote.SiteName(t.Site)
	}
	if rt := l.ReadThrough; rt != nil && rt.Root != nil && *rt.Root != "" {
		return path.Join(*rt.Root, rel), rt.Destination
	}
	return "", ""
}
