package kb

import (
	"errors"
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// allLibsKeeping is allLibs for a route that keeps the other libraries
// (foldergate Entry.Others): where the shared library may not be reached
// or read as the person in r, it is left out, and sharedErr says why.
func (m *Module) allLibsKeeping(r *http.Request) (libs []Library, sharedErr error, err error) {
	if LibraryResolver != nil {
		libs, err = LibraryResolver.All(r)
	} else {
		libs = m.Libs.ScopeAll()
	}
	out := libs[:0:0]
	for _, l := range libs {
		if !l.Primary {
			out = append(out, ForRequest(r, l))
			continue
		}
		if e := foldergate.Require(r.Context(), m.A.FolderGateOn()); e != nil {
			sharedErr = e
			continue
		}
		s, e := m.sharedFor(r, l)
		if e != nil {
			sharedErr = e
			continue
		}
		out = append(out, s)
	}
	return out, sharedErr, err
}

// othersOf is others for libs from allLibsKeeping: every library but the
// main one, as GET /api/tags counts them.
func (m *Module) othersOf(libs []Library) []Library {
	out := m.Libs.List()[1:]
	seen := map[string]bool{PrimaryID: true}
	for _, l := range out {
		seen[l.ID] = true
	}
	for _, l := range libs {
		if !seen[l.ID] && !l.Primary {
			seen[l.ID] = true
			out = append(out, l)
		}
	}
	return out
}

// personReason is the sentence err says to the person: an apierr's own,
// which the gate and asPersonErr make so as to name nothing of where the
// library is; never what a system said.
func personReason(err error) string {
	var ae *apierr.Error
	if errors.As(err, &ae) {
		return ae.Message
	}
	return "it could not be read as you"
}
