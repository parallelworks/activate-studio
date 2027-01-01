package search

import (
	"context"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

var (
	ofMu sync.Mutex
	ofs  = map[*app.App]*Engine{}
)

// Of is a's one search engine, made on first use, over libraries.Of(a),
// the shared remote pool, the embed-query child and the files track's
// labels (kb.Default, once the files track has registered).
func Of(a *app.App) *Engine {
	ofMu.Lock()
	defer ofMu.Unlock()
	if e := ofs[a]; e != nil {
		if e.Tags == nil && kb.Default != nil {
			e.Tags = kb.Default.Tags
		}
		return e
	}
	cfg := a.Cfg
	pool, runners := libraries.SharedRemote(a)
	dir := embed.ModelDir(cfg.IndexBase)
	q := &embed.Queries{Dir: dir}
	a.OnStop("search: query embedder", func() int { q.Stop(); return 0 })
	e := &Engine{
		Reg: libraries.Of(a), Keys: OwnerKeys{A: a}, Local: a.Gufi,
		GufiBin: cfg.GufiBin, GufiIndex: cfg.GufiIndex, KBRoot: cfg.KBRoot, IndexBase: cfg.IndexBase,
		Pool: pool, Remote: runners, Embed: &QueryEmbedder{Dir: dir, Q: q}, Getenv: os.Getenv,
		SearchEngine: func() string { return a.Settings.Effective().SearchEngine }, Log: a.Log,
		TimeLimitSec: func() float64 { return float64(a.Settings.Effective().SearchTimeLimitSec) },
		VtURL:        func() string { return SelfVtURL(cfg.Host, cfg.Port) },
	}
	if kb.Default != nil {
		e.Tags = kb.Default.Tags
	}
	// Endpoint embedding models: the endpoint set up in Settings
	// (Settings, Indexing, Embedding model), or, with none, the
	// deployment's STUDIO_EMBED_ENDPOINT and STUDIO_EMBED_MODELS. Every
	// query is embedded with each model; a library that holds none of a
	// model's vectors matches nothing for it, so listing a model costs a
	// query embedding, not wrong hits. It is read on every search, so an
	// endpoint or model change applies without a restart. The query call is
	// on the request path: it gets a short timeout and no retries, and the
	// models are embedded together (QueryVectors).
	e.QueryModelsFor = func() []QueryModel {
		c := embedendpoint.Of(cfg.IndexBase).Resolve()
		if c.BaseURL == "" || len(c.Models) == 0 {
			return nil
		}
		client := &embed.OpenAI{
			BaseURL: c.BaseURL, APIKey: c.Key,
			Client: &http.Client{Timeout: 20 * time.Second}, Retries: -1,
		}
		out := make([]QueryModel, 0, len(c.Models))
		for _, name := range c.Models {
			out = append(out, QueryModel{Name: name, Client: client})
		}
		return out
	}
	// A change to the main folder's index ("dbList": a re-index after a
	// transfer or an upload, a sweep, a build) makes the counts Library
	// Details shows stale, kept ten minutes, and the lists of its folders
	// and of those with vectors, kept a minute (gufi.ts's invalidateDbList).
	changed := a.Providers.Changed
	a.Providers.Changed = func(ctx context.Context, what ...string) {
		if slices.Contains(what, "dbList") {
			InvalidateDbList()
			InvalidateCounts()
		}
		if changed != nil {
			changed(ctx, what...)
		}
	}
	e.FoldersOn = a.FolderGateOn
	ofs[a] = e
	return e
}

// OwnerKeys is keyOf(owner) (userLibraries.ts): the owner's personal key
// from the key store, through the platform track's PersonalCred; the
// deployment's key for the one user of a Studio without sign-in.
type OwnerKeys struct{ A *app.App }

func (k OwnerKeys) KeyOf(owner string) string {
	if owner == "single" {
		if k.A.Cfg.AuthEnabled() {
			return ""
		}
		return platform.Of(k.A).GatewayKey()
	}
	if f := k.A.Providers.SignInKey; f != nil {
		if key := f(owner); key != "" {
			return key
		}
	}
	if f := k.A.Providers.PersonalCred; f != nil {
		if key, base, ok := f(owner, ""); ok && base == "" {
			return key
		}
	}
	return ""
}
