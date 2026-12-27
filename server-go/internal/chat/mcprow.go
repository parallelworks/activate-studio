package chat

import (
	"encoding/json"
)

// What a piko session's call of the Studio's tools carries for its row in
// the chat. The Studio assistant's calls reach their rows as fields of the
// stream (loop.go): the summary and the files a search found. A piko
// session gets only the tool's answer, which its view shows as it is; so
// the answer to piko also carries them as MCP structuredContent. pw
// appends that to the tool's text as one JSON object after a blank line,
// which is what its session keeps and the page reads
// (web/src/components/GufiCommands.tsx, studioBlock). piko's model reads
// it too, on this turn and every later one, so it holds only what the row
// needs and the text does not say as plainly: the summary, and for a
// search each file's path, library and how it was found, with no snippets
// and no scores, in at most rowBlockMax bytes. A listing's text is the
// listing itself, so its block has the summary and its library only.

// rowBlockMax is the most bytes a row's block takes; a search with more
// hits than fit keeps the first and says how many more it found.
const rowBlockMax = 2048

type rowBlock struct {
	Summary string `json:"summary"`
	// The listed library, absent for the main one (list_kb_dir).
	Library string     `json:"library,omitempty"`
	Hits    *blockHits `json:"hits,omitempty"`
}

type blockHits struct {
	Entries []blockHit `json:"entries"`
	// How many hits did not fit.
	More int `json:"more,omitempty"`
}

type blockHit struct {
	Path string `json:"path"`
	// Absent for the main library.
	Library string   `json:"library,omitempty"`
	Kinds   []string `json:"kinds,omitempty"`
}

// pikoRowCaller says whether a call's answer carries the row's block: a
// piko chat's session (a chat grant with no outside harness), or a
// person's own session on another machine (the person grant). Outside
// harnesses and other MCP clients have no such row.
func pikoRowCaller(person bool, chat *chatToken) bool {
	return person || (chat != nil && chat.Harness == "")
}

// rowTools are the tools whose rows read the block: those the Studio chat
// words as its own (GufiCommands.tsx, WORDS). Another tool's row shows its
// text, which a block would only add to.
var rowTools = map[string]bool{"search_kb": true, "list_kb_dir": true, "read_kb_file": true, "query_corpus": true}

// rowContent is the block for tool's row, or nil where it has none: another
// tool, a failed call, or one with no summary.
func rowContent(tool string, out *Outcome) *rowBlock {
	if !rowTools[tool] || out == nil || out.Failed || out.Summary == "" {
		return nil
	}
	b := &rowBlock{Summary: out.Summary}
	if out.Listing != nil {
		b.Library = out.Listing.Library
	}
	if out.Hits == nil || len(out.Hits.Entries) == 0 {
		return b
	}
	all := out.Hits.Entries
	// As many hits as fit, in the order the text gives them: the block's
	// size is its size with no hits, the count of those left out
	// included, and each hit's with a comma between them.
	sizes := make([]int, len(all))
	hits := make([]blockHit, len(all))
	for i, h := range all {
		hits[i] = blockHit{Path: h.Path, Library: h.Library, Kinds: h.Kinds}
		sizes[i] = jsonSize(hits[i])
	}
	fit, used := 0, 0
	for fit < len(all) {
		next := used + sizes[fit]
		if fit > 0 {
			next++
		}
		b.Hits = &blockHits{Entries: []blockHit{}, More: len(all) - fit - 1}
		if jsonSize(b)+next > rowBlockMax {
			break
		}
		fit, used = fit+1, next
	}
	if fit == 0 {
		// Not one hit fits (a path near the limit): the summary says
		// how many there are.
		b.Hits = nil
		return b
	}
	b.Hits = &blockHits{Entries: hits[:fit], More: len(all) - fit}
	return b
}

func jsonSize(v any) int {
	data, err := json.Marshal(v)
	if err != nil {
		return rowBlockMax + 1
	}
	return len(data)
}
