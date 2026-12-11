package workflows

import (
	"context"
	"strconv"
	"sync/atomic"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/route"
)

var current atomic.Pointer[Routes]

// Current is the registered routes' state (the run registry, the schema,
// workflow definitions), for other packages; nil before Register.
func Current() *Routes { return current.Load() }

// Register serves the workflow routes and reattaches the run watcher to
// every unfinished run at start.
func Register(mux route.Mux, a *app.App, p *platform.Platform) *Routes {
	r := NewRoutes(a, p)
	r.Runs.Go = a.Go
	r.register(mux)
	mux.HandleFunc("GET /api/kb/dag", platform.Handler(p.Log(), r.kbDag))
	a.OnStart("run watcher", func(context.Context) {
		if n := r.Runs.WatchRegistered(); n > 0 {
			p.Log().Info("watching " + strconv.Itoa(n) + " unfinished workflow runs")
		}
	})
	current.Store(r)
	return r
}
