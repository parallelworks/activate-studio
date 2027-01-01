package index

import (
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
)

// registerEmbedEndpoint serves Settings, Indexing, Embedding model: the
// endpoint search by meaning embeds with, its models, and a test.
//
// The key is write-only: no answer carries it, only its last four
// characters. Saving an endpoint replaces the deployment's
// STUDIO_EMBED_* variables; removing it puts them back in force.
func (ix *Indexer) registerEmbedEndpoint(mux *http.ServeMux, wrap func(func(http.ResponseWriter, *http.Request) error) http.HandlerFunc) {
	store := func() *embedendpoint.Store { return embedendpoint.Of(ix.P.IndexBase) }
	// After a change, every library whose model is no longer offered goes
	// back to the offline model, and the sync re-embeds (or clears) it.
	changed := func() {
		ix.RequestSweep(2 * time.Second)
		ix.Hooks.RequestAllLibrarySyncs()
	}

	mux.HandleFunc("GET /api/embed/endpoint", wrap(func(w http.ResponseWriter, r *http.Request) error {
		return writeOK(w, store().Summary())
	}))

	mux.HandleFunc("PUT /api/embed/endpoint", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireEndpointAdmin(r); err != nil {
			return err
		}
		body := readBody(r)
		baseURL, _ := body["baseUrl"].(string)
		key, _ := body["key"].(string)
		models := stringList(body["models"])
		maxChars := 0
		if f, ok := body["maxChars"].(float64); ok && f > 0 {
			maxChars = int(f)
		}
		summary, err := store().Save(baseURL, key, models, maxChars)
		if err != nil {
			code := 400
			if embedendpoint.Unwritten(err) {
				code = 409
			}
			return apierr.New(code, "%s", err.Error())
		}
		ix.Settings.ReconcileEmbedModels(summary.Models)
		changed()
		return writeOK(w, store().Summary())
	}))

	clear := func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireEndpointAdmin(r); err != nil {
			return err
		}
		if err := store().Clear(); err != nil {
			return apierr.New(500, "could not remove the endpoint: %s", err.Error())
		}
		ix.Settings.ReconcileEmbedModels(nil)
		changed()
		return writeOK(w, store().Summary())
	}
	mux.HandleFunc("DELETE /api/embed/endpoint", wrap(clear))
	mux.HandleFunc("POST /api/embed/endpoint/clear", wrap(clear))

	mux.HandleFunc("POST /api/embed/endpoint/models", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireEndpointAdmin(r); err != nil {
			return err
		}
		body := readBody(r)
		baseURL, _ := body["baseUrl"].(string)
		key, _ := body["key"].(string)
		models, err := store().ListModels(r.Context(), baseURL, key)
		if err != nil {
			return apierr.New(400, "%s", err.Error())
		}
		return writeOK(w, ordered{{"models", models}}.Map())
	}))

	mux.HandleFunc("POST /api/embed/endpoint/test", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireEndpointAdmin(r); err != nil {
			return err
		}
		body := readBody(r)
		baseURL, _ := body["baseUrl"].(string)
		key, _ := body["key"].(string)
		model, _ := body["model"].(string)
		dims, limit, reported, err := store().Test(r.Context(), baseURL, key, model)
		if err != nil {
			return apierr.New(400, "%s", err.Error())
		}
		out := ordered{{"ok", true}, {"model", model}, {"dims", dims}}
		if reported {
			out = append(out, [2]any{"inputLimit", ordered{
				{"tokens", limit.Tokens}, {"chars", limit.Chars}, {"from", limit.From},
			}.Map()})
		}
		return writeOK(w, out.Map())
	}))
}

// stringList reads a JSON list of names, or a comma-separated string.
func stringList(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	case string:
		out = strings.Split(x, ",")
	}
	return out
}

// requireEndpointAdmin is requireAdmin for the endpoint's changes, which
// also need the embedding endpoint preview on (Settings, Feature
// previews): off, they answer 404 as if the routes were not there.
func (ix *Indexer) requireEndpointAdmin(r *http.Request) error {
	if !embedendpoint.Enabled() {
		return apierr.New(404, "the embedding endpoint is a feature preview that is off: turn it on under Settings, Feature previews")
	}
	return ix.requireAdmin(r)
}
