package server

import (
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/outbound"
	"github.com/parallelworks/activate-studio/server-go/internal/route"
	"github.com/parallelworks/activate-studio/server-go/internal/voice"
)

func init() {
	registerTrack(65, "voice", func(mux route.Mux, a *app.App) {
		voice.Register(mux, a)
		outbound.Register(mux, a)
	})
}
