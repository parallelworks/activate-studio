package chat

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestTheEarlierMessagesOfASessionPass: the page reads what came before the
// end of a long session a page at a time, and where in it a search matches,
// from the Studio's own machine and through the relay. What it gets is
// without the Studio's words, also where a page begins after a tool's call,
// whose answer then has none beside it.
func TestTheEarlierMessagesOfASessionPass(t *testing.T) {
	local, remote := &fakePW{}, &fakePW{}
	m, base, _, _ := relayModule(t, local, remote)
	scope := "The person changed this chat's Scope."
	quoted := "notes.md: " + scope
	page := map[string]any{"start": 40, "prefix": "p40", "items": []any{
		map[string]any{"kind": "tool_result", "callId": "c1", "text": m.studioWordsAbove(scope, "notes/a.md")},
		map[string]any{"kind": "tool_result", "callId": "c2", "text": quoted},
		map[string]any{"kind": "user", "text": told("Find the survey.")},
		map[string]any{"kind": "assistant", "text": "Found it." + m.studioWords(scope)},
		map[string]any{"kind": "tool_call", "callId": "c3", "toolName": "mcp__studio__search_kb"},
	}}
	tail := map[string]any{"older": []any{}, "tail": map[string]any{"id": "s1", "status": "idle", "historyStart": 45, "historyPrefix": "p45",
		"earlier": map[string]any{"prompt": told("Find the survey."), "prompts": []any{"One.", told("Find the survey.")}, "imageSeq": 2},
		"history": []any{map[string]any{"kind": "tool_result", "callId": "c3", "text": m.studioWordsAbove(scope, "notes/b.md")}}}}
	for machine, f := range map[string]*fakePW{"studio": local, "m2": remote} {
		f.mu.Lock()
		f.routes = map[string]http.HandlerFunc{
			"GET /v1/sessions/s1/history":    serveAs("application/json", mustJSON(page)),
			"GET /v1/sessions/s1/search":     serveAs("application/json", `{"matches":[3,41],"truncated":true}`),
			"GET /v1/sessions/s1/transcript": serveAs("application/json", mustJSON(tail)),
		}
		f.asked = nil
		f.mu.Unlock()
		at := base + "/api/code/machines/" + machine + "/sessions/s1"
		code, out, _ := send(t, http.MethodGet, at+"/history?before=45&prefix=p45&previews=refs", "")
		items, _ := out["items"].([]any)
		if code != 200 || len(items) != 5 || fmt.Sprint(out["start"]) != "40" || out["prefix"] != "p40" {
			t.Fatalf("%s: a page: %d %v", machine, code, out)
		}
		text := func(i int) any { return items[i].(map[string]any)["text"] }
		if text(0) != "notes/a.md" || text(1) != quoted || text(2) != "Find the survey." || text(3) != "Found it."+m.studioWords(scope) {
			t.Errorf("%s: a page's words: %q", machine, items)
		}
		if code, out, _ := send(t, http.MethodGet, at+"/search?q=survey&before=45&prefix=p45", ""); code != 200 || fmt.Sprint(out["matches"]) != "[3 41]" || out["truncated"] != true {
			t.Errorf("%s: a search: %d %v", machine, code, out)
		}
		_, out, _ = send(t, http.MethodGet, at+"/transcript?tail=1&older=omit", "")
		if got := mustJSON(out); strings.Contains(got, "ACTIVATE Studio") || strings.Contains(got, "Scope") || !strings.Contains(got, "notes/b.md") ||
			!strings.Contains(got, `"prompts":["One.","Find the survey."]`) || !strings.Contains(got, `"prompt":"Find the survey."`) {
			t.Errorf("%s: the end: %s", machine, got)
		}
		f.mu.Lock()
		asked := strings.Join(f.asked, " | ")
		f.mu.Unlock()
		for _, want := range []string{"GET /v1/sessions/s1/history?before=45&prefix=p45&previews=refs", "GET /v1/sessions/s1/search?q=survey&before=45&prefix=p45"} {
			if !strings.Contains(asked, want) {
				t.Errorf("%s: asked %s, want %s", machine, asked, want)
			}
		}
	}
}

// TestARefusedPageOfASessionKeepsItsStatus: the page tells a history
// rewritten since (409, the end is read again) from a piko that does not
// know the route (404, the chat shows its end alone), so the status is the
// daemon's own, with the session there still.
func TestARefusedPageOfASessionKeepsItsStatus(t *testing.T) {
	local, remote := &fakePW{}, &fakePW{}
	_, base, _, _ := relayModule(t, local, remote)
	for machine, f := range map[string]*fakePW{"studio": local, "m2": remote} {
		for _, status := range []int{404, 409} {
			no := func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(status)
				fmt.Fprintf(w, `{"title":"No","status":%d,"detail":"No page."}`, status)
			}
			f.mu.Lock()
			f.routes = map[string]http.HandlerFunc{"GET /v1/sessions/s1/history": no, "GET /v1/sessions/s1/search": no}
			f.mu.Unlock()
			for _, route := range []string{"history", "search"} {
				code, out, h := send(t, http.MethodGet, base+"/api/code/machines/"+machine+"/sessions/s1/"+route+"?"+url.Values{"before": {"4"}, "prefix": {"p"}}.Encode(), "")
				if code != status || fmt.Sprint(out["status"]) != fmt.Sprint(status) || h.Get("X-Studio-Chat-Moved") != "" {
					t.Errorf("%s %s: %d %v, want %d", machine, route, code, out, status)
				}
			}
		}
	}
}
