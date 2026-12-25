package pikoinstall

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

type updateBody struct {
	Update   bool `json:"update"`
	WhenIdle bool `json:"whenIdle"`
}

type removeBody struct {
	Remove bool `json:"remove"`
	// InUse is the person's second word: remove it although a program of
	// this Studio's runs it.
	InUse bool `json:"inUse"`
}

// updateRoutes serves POST and GET /api/piko/update, POST
// /api/piko/update/stop and POST /api/piko/remove. Each POST is a person's
// press in this Studio's own page, and asks for what it does by name.
func (m *Module) updateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/piko/update", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot update piko."})
			return
		}
		var b updateBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); err != nil || !b.Update {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": `Nothing was asked for: send {"update": true}.`})
			return
		}
		if m.State(r).State == StateHidden {
			apierr.JSON(w, http.StatusNotFound, map[string]string{"error": "piko is not offered on this Studio."})
			return
		}
		if err := m.StartUpdate(r, b.WhenIdle); err != nil {
			var turns *TurnsRunning
			switch {
			case errors.As(err, &turns):
				apierr.JSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "running": turns.N})
			case errors.Is(err, ErrUpdating) || errors.Is(err, ErrBusy):
				apierr.JSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "phase": m.UpdateState().Phase})
			default:
				apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			}
			return
		}
		apierr.JSON(w, http.StatusAccepted, m.UpdateState())
	})
	mux.HandleFunc("POST /api/piko/update/stop", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot change an update."})
			return
		}
		if !m.StopUpdate() {
			apierr.JSON(w, http.StatusConflict, map[string]any{"error": "No update is waiting now.", "phase": m.UpdateState().Phase})
			return
		}
		apierr.JSON(w, http.StatusAccepted, m.UpdateState())
	})
	mux.HandleFunc("GET /api/piko/update", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		apierr.JSON(w, http.StatusOK, m.UpdateState())
	})
	mux.HandleFunc("POST /api/piko/remove", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot remove piko."})
			return
		}
		var b removeBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); err != nil || !b.Remove {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": `Nothing was asked for: send {"remove": true}.`})
			return
		}
		if m.State(r).State == StateHidden {
			apierr.JSON(w, http.StatusNotFound, map[string]string{"error": "piko is not offered on this Studio."})
			return
		}
		out, err := m.RemovePW(r, b.InUse)
		if err != nil {
			var turns *TurnsRunning
			var used *InUse
			var stuck *notStopped
			switch {
			case errors.As(err, &turns):
				apierr.JSON(w, http.StatusConflict, map[string]any{"error": err.Error() + " Remove it when that ends.", "running": turns.N})
			case errors.As(err, &used):
				apierr.JSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "inUse": used.Uses})
			case errors.As(err, &stuck):
				apierr.JSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			case errors.Is(err, ErrNotOurs):
				apierr.JSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			default:
				apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			}
			return
		}
		apierr.JSON(w, http.StatusOK, out)
	})
}
