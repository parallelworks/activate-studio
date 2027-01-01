package pikoinstall

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

// endpointsView is GET /api/piko/endpoints: piko's list, never a token,
// and the Studio's own endpoint by its host.
type endpointsView struct {
	Endpoints []Endpoint     `json:"endpoints"`
	Studio    *studioOffered `json:"studio,omitempty"`
}

// studioOffered is the Studio's endpoint as piko could take it: carries is
// false where it uses a setting piko cannot, and why says which; handed is
// the entry made of it.
type studioOffered struct {
	Host    string `json:"host"`
	Carries bool   `json:"carries"`
	Why     string `json:"why,omitempty"`
	Handed  string `json:"handed,omitempty"`
	// Keeps is where piko keeps the key: "keychain" or "file"; Kept, that
	// the Studio keeps it itself too, so handing it over keeps nothing new
	// on this computer.
	Keeps string `json:"keeps,omitempty"`
	Kept  bool   `json:"kept"`
	// Failed is the last change to piko's entry that did not work, which
	// handing it over again tries afresh.
	Failed string `json:"failed,omitempty"`
	// Waiting is a change of piko's entry that waits for the chats on the
	// endpoint to finish their turns.
	Waiting string `json:"waiting,omitempty"`
	// MCP is the person's own MCP servers by name (pw's code.json), which
	// piko connects when a session starts: the dialog names them below
	// its sentence on where chats go.
	MCP []string `json:"mcp,omitempty"`
}

func (m *Module) studioOffered() *studioOffered {
	if m.StudioEndpoint == nil {
		return nil
	}
	e := m.StudioEndpoint()
	if e == nil || e.Host() == "" {
		return nil
	}
	keeps := ""
	if e.Token != "" {
		keeps = "file"
		if m.keychain() {
			keeps = "keychain"
		}
	}
	return &studioOffered{Host: e.Host(), Carries: e.Why == "", Why: e.Why, Handed: m.Handed(), Keeps: keeps, Kept: e.Kept, Failed: m.FollowError(), Waiting: m.FollowWaiting(), MCP: m.MCPServers()}
}

// MCPServers is the names of the person's own MCP servers in pw's settings
// file ($XDG_CONFIG_HOME/pw/code.json, "mcpServers"), sorted; none where the
// file is not there or cannot be read.
func (m *Module) MCPServers() []string {
	b, err := os.ReadFile(filepath.Join(m.configHome(), "pw", "code.json"))
	if err != nil {
		return nil
	}
	var f struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(b, &f) != nil {
		return nil
	}
	names := make([]string, 0, len(f.MCPServers))
	for n := range f.MCPServers {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

type handBody struct {
	// Use is what to hand over: "studio", the Studio's endpoint.
	Use  string `json:"use"`
	Name string `json:"name"`
	// Check: piko's list is asked for the entry's models after, and the
	// hand-over answers as done only where it gives one (CheckEntry), as
	// Give it the key again asks.
	Check bool `json:"check"`
}

// endpointRoutes serves GET and POST /api/piko/endpoints and DELETE
// /api/piko/endpoints/{name}, where piko is offered.
func (m *Module) endpointRoutes(mux *http.ServeMux) {
	shown := func(w http.ResponseWriter, r *http.Request) bool {
		if s := m.State(r).State; s == StateHidden || s == StateMissing {
			apierr.JSON(w, http.StatusNotFound, map[string]string{"error": "piko is not on this computer, or not offered on this Studio."})
			return false
		}
		return true
	}
	view := func(w http.ResponseWriter, status int) {
		list, err := m.Endpoints()
		if err != nil {
			apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		if list == nil {
			list = []Endpoint{}
		}
		apierr.JSON(w, status, endpointsView{Endpoints: list, Studio: m.studioOffered()})
	}
	mux.HandleFunc("GET /api/piko/endpoints", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if shown(w, r) {
			view(w, http.StatusOK)
		}
	})
	// How many changes the Studio has made to piko's list (Changes): a page
	// follows it (the live socket) and reads the list again when it moves,
	// as when a key put right in Settings, Accounts or through the API
	// reaches piko. Read every few seconds, it asks nothing of piko or the
	// platform: only whether piko's install is offered here.
	mux.HandleFunc("GET /api/piko/changes", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !m.On() || m.Shown == nil || !m.Shown(r) {
			apierr.JSON(w, http.StatusNotFound, map[string]string{"error": "piko's install is not offered on this Studio."})
			return
		}
		apierr.JSON(w, http.StatusOK, map[string]int64{"changes": m.Changes()})
	})
	// The models of piko's list, for a new chat's picker: under each
	// endpoint's host.
	mux.HandleFunc("GET /api/piko/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s := m.State(r).State; s == StateHidden || s == StateMissing {
			apierr.JSON(w, http.StatusOK, map[string]any{"models": []EndpointModel{}})
			return
		}
		models, failed, err := m.Models(r.Context())
		if err != nil {
			apierr.JSON(w, http.StatusOK, map[string]any{"models": []EndpointModel{}, "error": err.Error()})
			return
		}
		if models == nil {
			models = []EndpointModel{}
		}
		for i := range models {
			models[i].OlderKey = models[i].Ours && m.OlderKey(models[i].Endpoint)
		}
		for i := range failed {
			failed[i].OlderKey = m.OlderKey(failed[i].Endpoint)
		}
		// failed: each endpoint that did not list its models, said in its
		// own group of the picker. entries: of each entry, whether its
		// models were read from its endpoint now, and the line a reply on a
		// model it does not serve says where its list is fixed.
		list, _ := m.Endpoints()
		apierr.JSON(w, http.StatusOK, map[string]any{"models": models, "failed": failed, "entries": Notes(list, models, failed)})
	})
	mux.HandleFunc("POST /api/piko/endpoints", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot change piko's endpoints." + sessions.OtherSiteRemedy})
			return
		}
		if !shown(w, r) {
			return
		}
		var b handBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); err != nil || b.Use != "studio" {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": `Nothing was asked for: send {"use": "studio"}.`})
			return
		}
		now := m.studioReading()
		e := now.e
		if e == nil {
			apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "This Studio has no endpoint of its own to give piko: set one in Settings, Model."})
			return
		}
		name, err := m.hand(r.Context(), now, b.Name)
		if err != nil {
			apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		if b.Check {
			if why, refused := m.CheckEntry(r.Context(), name); why != "" {
				apierr.JSON(w, http.StatusUnprocessableEntity, map[string]any{"error": why, "refused": refused, "accounts": true})
				return
			}
		}
		view(w, http.StatusCreated)
	})
	// A model's context size in an entry the Studio made, as the person
	// sets it in Settings, piko: tokens 0 takes theirs away.
	mux.HandleFunc("PUT /api/piko/endpoints/{name}/sizes", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot change piko's endpoints." + sessions.OtherSiteRemedy})
			return
		}
		if !shown(w, r) {
			return
		}
		var b struct {
			Model  string `json:"model"`
			Tokens int64  `json:"tokens"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); err != nil || b.Model == "" {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": `Nothing was asked for: send {"model": "<id>", "tokens": <size>}.`})
			return
		}
		if err := m.SetSize(r.Context(), r.PathValue("name"), b.Model, b.Tokens); err != nil {
			apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		view(w, http.StatusOK)
	})
	mux.HandleFunc("DELETE /api/piko/endpoints/{name}", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot change piko's endpoints." + sessions.OtherSiteRemedy})
			return
		}
		if !shown(w, r) {
			return
		}
		if err := m.Remove(r.Context(), r.PathValue("name")); err != nil {
			apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		view(w, http.StatusOK)
	})
}
