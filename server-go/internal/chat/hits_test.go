package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A search call keeps the files it found on the call and streams them, for
// the call's row to show; the model still gets them as text.
func TestSearchKeepsItsHitsForTheRow(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	m.Tools = realTools{goTools{m: m}, m.Tools.(fakeTools)}
	// No GUFI here, so the search is the grep over the main folder.
	m.A.Cfg.GufiBin = t.TempDir()
	notes := filepath.Join(os.Getenv("KB_ROOT"), "plant", "notes")
	os.MkdirAll(notes, 0o755)
	os.WriteFile(filepath.Join(notes, "2025-03-04 pump service.md"), []byte("# Pump service\n\nThe pump on line 2 was serviced on March 4.\n"), 0o644)
	os.WriteFile(filepath.Join(notes, "shift log.md"), []byte("# Shift log\n\nNothing to report.\n"), 0o644)
	gw.load([]reply{call("search_kb", `{"query":"pump"}`), text(strings.Repeat("The pump on line 2 was serviced on March 4. ", 6))})
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c-pump", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "When was the pump serviced?"}}})

	want := conversations.Hits{Entries: []conversations.Hit{{Path: "plant/notes/2025-03-04 pump service.md"}}}
	var streamed *conversations.Hits
	for _, block := range strings.Split(sse, "\n\n") {
		if data, ok := strings.CutPrefix(block, "event: tool\ndata: "); ok && strings.Contains(data, `"phase":"result"`) {
			var ev struct{ Hits *conversations.Hits }
			json.Unmarshal([]byte(data), &ev)
			streamed = ev.Hits
		}
	}
	if streamed == nil || !sameHits(*streamed, want) {
		t.Fatalf("streamed hits %+v", streamed)
	}

	time.Sleep(150 * time.Millisecond)
	res, err := http.Get(srv.URL + "/api/chat/conversations/c-pump")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var stored struct {
		Messages []struct{ Parts []conversations.Part }
	}
	json.NewDecoder(res.Body).Decode(&stored)
	var part *conversations.Part
	for _, m := range stored.Messages {
		for i := range m.Parts {
			if m.Parts[i].Name == "search_kb" {
				part = &m.Parts[i]
			}
		}
	}
	if part == nil || part.Hits == nil || !sameHits(*part.Hits, want) {
		t.Fatalf("stored call %+v", part)
	}
	if sent := string(gw.requests[len(gw.requests)-1]); !strings.Contains(sent, "plant/notes/2025-03-04 pump service.md") {
		t.Errorf("the model did not get the hit: %s", sent)
	}
}

// A hit's row keeps its snippet on one line and short, names its library
// unless it is the main folder, and says how it was found.
func TestRowHit(t *testing.T) {
	long := "The pump on [line 2] was\nserviced   on March 4. " + strings.Repeat("Bearings were greased and the seal replaced. ", 10)
	h := search.ScopedHit{SearchHit: gufi.SearchHit{Path: "plant/notes/pump.md", Snippet: long, Mode: "fts", Kinds: []string{"fts", "vector"}}}
	got := rowHit(h, "shelf")
	if got.Library != "shelf" || strings.Join(got.Kinds, ",") != "fts,vector" {
		t.Errorf("hit %+v", got)
	}
	if !strings.HasPrefix(got.Snippet, "The pump on [line 2] was serviced on March 4. Bearings") || !strings.HasSuffix(got.Snippet, "…") ||
		len([]rune(got.Snippet)) != conversations.HitSnippetMax+1 {
		t.Errorf("snippet %q", got.Snippet)
	}
	main := rowHit(search.ScopedHit{SearchHit: gufi.SearchHit{Path: "pump.md", Mode: "name"}}, libraries.PrimaryID)
	if main.Library != "" || strings.Join(main.Kinds, ",") != "name" || main.Snippet != "" {
		t.Errorf("main folder hit %+v", main)
	}
}

func sameHits(a, b conversations.Hits) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
