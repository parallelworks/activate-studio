package server

import (
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/terminal"
)

func init() {
	registerTrack(55, "terminal", func(mux *http.ServeMux, a *app.App) { terminal.Register(mux, a, platform.Of(a)) })
}
