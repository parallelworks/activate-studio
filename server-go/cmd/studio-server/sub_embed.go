package main

import (
	embedcli "github.com/parallelworks/activate-studio/server-go/internal/embed/cli"
)

func init() {
	registerSubcommand("embed", subcommand{
		Run:     embedcli.Main,
		Summary: "the index's meaning phase (indexer/embed.py): passages, embeddings, vec0 tables",
		Net:     true, // a library's embeddings endpoint
	})
	registerSubcommand("embed-query", subcommand{
		Run:     embedcli.QueryMain,
		Summary: "query vectors over JSON lines (indexer/embed_query.py)",
	})
}
