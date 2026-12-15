package server

import (
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/route"
	"github.com/parallelworks/activate-studio/server-go/internal/terminal"
)

func init() {
	registerTrack(55, "terminal", func(mux route.Mux, a *app.App) { terminal.Register(mux, a, platform.Of(a)) })
}
