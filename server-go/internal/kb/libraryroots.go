package kb

import (
	"net/http"
	"strings"
)

// LibraryRoot is where a library's folder is, as the Studio keeps it, said
// without going there: the system ("" for the host the Studio runs on), the
// folder there, and whether that system is a host reached over ssh, whose
// pw code alone can say which machine it is (FolderRoots.Daemon).
type LibraryRoot struct {
	Lib        Library
	Site, Root string
	SSH        bool
}

// FolderRoots says where the viewer's own libraries on their systems are,
// from what the Studio keeps of them. The libraries track sets it beside
// Folders.
type FolderRoots interface {
	// Root is lib's folder, false where the Studio has none to give: a
	// library read through another host, or one that is not the viewer's.
	Root(r *http.Request, lib Library) (LibraryRoot, bool)
	// Daemon is the id of the pw code that runs for the viewer on the host
	// of an ssh library, "" where none answers.
	Daemon(r *http.Request, root LibraryRoot) string
}

// LibraryFolders is set by the libraries track; nil, and only this host's
// libraries have folders the Studio can name.
var LibraryFolders FolderRoots

// LibraryRoots is each library the viewer sees whose folder a pw code
// session could work in, with that folder, as far as the Studio knows
// without looking: the libraries on this host, by their folders here, and
// the viewer's own on their systems. A bucket library has no folder (no
// machine records a mount of one), nor does one whose files are read
// through another host.
func (m *Module) LibraryRoots(r *http.Request) ([]LibraryRoot, error) {
	libs, err := m.allLibs(r)
	return m.libraryRootsOf(r, libs), err
}

// libraryRootsOf is LibraryRoots of libs, which allLibs gave for r.
func (m *Module) libraryRootsOf(r *http.Request, libs []Library) []LibraryRoot {
	var out []LibraryRoot
	for _, lib := range libs {
		switch {
		case lib.Bucket, lib.ReadThrough:
		case lib.Site == "" && !strings.HasPrefix(lib.IndexRoot, remotePrefix):
			if lib.SourceRoot != "" {
				out = append(out, LibraryRoot{Lib: lib, Root: lib.SourceRoot})
			}
		case LibraryFolders != nil:
			if at, ok := LibraryFolders.Root(r, lib); ok {
				out = append(out, at)
			}
		}
	}
	return out
}
