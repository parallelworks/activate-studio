package libapi

import (
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"net/http"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// details is GET /api/kb/details (libraryDetails.ts).
func (s *Service) details(w http.ResponseWriter, r *http.Request) error {
	qs := r.URL.Query()
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	label := s.kbLabel()
	var lib libraries.Library
	var sub string
	if strings.ToLower(first(qs, "library")) == "all" {
		rel, err := search.CleanDetailsPath(first(qs, "path"))
		if err != nil {
			return err
		}
		parts := strings.Split(rel, "/")
		libs, _, err := s.Reg.Scope(r.Context(), []string{"all"}, viewer, label)
		if err != nil {
			return err
		}
		if parts[0] == libraries.PrimaryID {
			if err := libraries.Reachable(r.Context(), s.a.FolderGateOn(), libs...); err != nil {
				return err
			}
		}
		found := false
		for _, l := range libs {
			if l.ID == parts[0] {
				lib, found = l, true
				break
			}
		}
		if !found {
			return apierr.New(404, "no library named %s", parts[0])
		}
		sub = strings.Join(parts[1:], "/")
	} else {
		id := first(qs, "library")
		if _, given := qs["library"]; !given {
			id = libraries.PrimaryID
		}
		if lib, err = s.Reg.Get(r.Context(), id, label, viewer); err != nil {
			return err
		}
		if sub, err = search.CleanDetailsPath(first(qs, "path")); err != nil {
			return err
		}
	}
	if err := libraries.Reachable(r.Context(), s.a.FolderGateOn(), lib); err != nil {
		return err
	}
	lib, as, err := s.asPersonLib(r, lib)
	if err != nil {
		return err
	}
	if !lib.Caps.Index && lib.Site == "" {
		return apierr.New(409, "%s has no index yet", lib.Label)
	}
	d, err := s.Engine.Describe(r.Context(), lib, sub, viewer, first(qs, "count") == "1", s.authEnabled(r))
	if err != nil {
		return s.asPersonErr(r, as, err)
	}
	if as.AsPerson {
		// Read as the person: where its index is on its system is not
		// handed to them, and its kind says how it is read.
		d.Index = nil
		d.Library.Kind = "Read as you on " + remote.ShortName(as.Site)
	}
	s.asMayWrite(r, lib, &d)
	apierr.JSON(w, 200, d)
	return nil
}

// asMayWrite says in d what the person in r may do in the main library
// (mainlib.Request).
func (s *Service) asMayWrite(r *http.Request, lib libraries.Library, d *search.Details) {
	if !lib.Primary || !d.Library.Writable {
		return
	}
	if ok, _ := mainlib.Request(s.a, r); !ok {
		d.Library.Writable = false
	}
}

// topology is GET /api/kb/topology and GET /api/libraries/:id/topology.
func (s *Service) topology(w http.ResponseWriter, r *http.Request) error {
	qs := r.URL.Query()
	var lib *libraries.Library
	if id := r.PathValue("id"); id != "" && id != libraries.PrimaryID {
		viewer, err := s.viewer(r)
		if err != nil {
			return err
		}
		l, err := s.Reg.Get(r.Context(), id, "", viewer)
		if err != nil {
			return err
		}
		lib = &l
	}
	var as kb.Library
	if lib == nil || lib.Primary {
		if err := foldergate.Require(r.Context(), s.a.FolderGateOn()); err != nil {
			return err
		}
		if s.a.FolderGateOn() && foldergate.ReadsAsPerson(r.Context()) {
			viewer, err := s.viewer(r)
			if err != nil {
				return err
			}
			l, err := s.Reg.Get(r.Context(), libraries.PrimaryID, s.kbLabel(), viewer)
			if err != nil {
				return err
			}
			if l, as, err = s.asPersonLib(r, l); err != nil {
				return err
			}
			lib = &l
		}
	}
	t, err := s.Engine.Topology(r.Context(), lib, first(qs, "dir"), first(qs, "refresh") == "1")
	if err != nil {
		return s.asPersonErr(r, as, err)
	}
	apierr.JSON(w, 200, t)
	return nil
}
