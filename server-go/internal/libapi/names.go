package libapi

import (
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// setName is PUT /api/libraries/{id}/name, {name}: the name the person
// gives a library, or, with an empty name or null, the one it had (names.go
// in internal/libraries). The library keeps its id, index and everything
// kept under them. The main library's and a deployment library's name is
// everyone's when an administrator gives it (the main library's is the
// kbLabel setting); anyone else's name for them, and a name for a folder
// shared with them, is theirs alone.
func (s *Service) setName(w http.ResponseWriter, r *http.Request) error {
	body, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	raw := body.Get("name")
	if _, ok := raw.(string); raw != nil && !ok {
		return apierr.New(400, "name is a string, or null for the library's own name")
	}
	name, err := libraries.CleanName(reqbody.JSString(raw))
	if err != nil {
		return err
	}
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	admin, _ := mainlib.AdminRequest(s.a, r)
	t, err := s.Reg.NameTargetOf(r.Context(), r.PathValue("id"), s.kbLabel(), viewer, admin)
	if err != nil {
		return err
	}
	// The name it would have with none given is no name of its own.
	if name == t.Baseline {
		name = ""
	}
	if t.Main {
		var v any
		if name != "" {
			v = name
		}
		if err := s.a.Settings.Update(map[string]any{"kbLabel": v}); err != nil {
			return err
		}
	} else if err := s.Reg.SetName(t, viewer, name); err != nil {
		return err
	}
	l, err := s.Reg.Get(r.Context(), t.Library.ID, s.kbLabel(), viewer)
	if err != nil {
		return err
	}
	l = s.forRequest(r, l)
	apierr.JSON(w, 200, struct {
		Library libraries.PublicLibrary `json:"library"`
	}{libraries.Public(l)})
	return nil
}
