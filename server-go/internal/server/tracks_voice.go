package server

import (
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/outbound"
	"github.com/parallelworks/activate-studio/server-go/internal/voice"
)

func init() {
	registerTrack(65, "voice", func(mux *http.ServeMux, a *app.App) {
		voice.Register(mux, a)
		outbound.Register(mux, a)
	})
}
