package main

import (
	"encoding/json"
	"io"
	"log/slog"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/server"
)

// routes: which routes of the API inventory the server serves, as JSON
// ({served, missing}). Nothing is started. Packaging checks and the
// cluster workflow run it to see that the binary runs on the machine.
func init() {
	registerSubcommand("routes", subcommand{
		Summary: "print the API routes the server serves and any it does not, as JSON",
		Run: func(_ []string, _ io.Reader, stdout, stderr io.Writer) int {
			cfg, err := config.Load(nil)
			if err != nil {
				io.WriteString(stderr, err.Error()+"\n")
				return 2
			}
			log := slog.New(slog.DiscardHandler)
			s := server.New(cfg, log, auth.NewFront(cfg, log, nil))
			json.NewEncoder(stdout).Encode(map[string]any{"served": s.Served(), "missing": s.Missing()})
			return 0
		},
	})
}
