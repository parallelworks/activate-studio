package server

import (
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/route"
	"github.com/parallelworks/activate-studio/server-go/internal/updates"
)

func init() {
	registerTrack(60, "updates", func(mux route.Mux, a *app.App) { updates.Register(mux, a) })
}
