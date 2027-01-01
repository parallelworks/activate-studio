package main

import (
	"io"

	"github.com/parallelworks/activate-studio/server-go/internal/remotepass"
)

// `studio-server text ...`: the index's text pass on enrich.py's command line
// (internal/remotepass, what studio-remote runs on another system), for
// indexer/reindex.sh.
func init() {
	registerSubcommand("text", subcommand{
		Run: func(args []string, _ io.Reader, stdout, stderr io.Writer) int {
			return remotepass.TextMain(args, stdout, stderr)
		},
		Summary: "the index's text pass (indexer/enrich.py): extract cache and words tables",
	})
}
