package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// A search's block has each hit's path, library and kinds, never its
// snippet, and the summary as the Studio chat's row has it.
func TestARowsBlockHoldsWhatTheRowNeeds(t *testing.T) {
	out := &Outcome{Result: "a.md\n  the pump", Summary: "2 hits", Hits: &conversations.Hits{Entries: []conversations.Hit{
		{Path: "a.md", Kinds: []string{"fts", "name"}, Snippet: "the [pump] margin"},
		{Path: "specs/b.pdf", Library: "archive", Kinds: []string{"vector"}, Snippet: "flow"},
	}}}
	data, _ := json.Marshal(rowContent("search_kb", out))
	if got := string(data); got != `{"summary":"2 hits","hits":{"entries":[{"path":"a.md","kinds":["fts","name"]},{"path":"specs/b.pdf","library":"archive","kinds":["vector"]}]}}` {
		t.Errorf("%s", got)
	}
	// A listing: its summary and library, not its entries, which its text
	// is.
	l := &Outcome{Result: "- a.md (3b)", Summary: "1 entries", Listing: &conversations.Listing{Library: "archive", Total: 1, Entries: []conversations.ListEntry{{Path: "a.md"}}}}
	if data, _ := json.Marshal(rowContent("list_kb_dir", l)); string(data) != `{"summary":"1 entries","library":"archive"}` {
		t.Errorf("listing: %s", data)
	}
	if data, _ := json.Marshal(rowContent("read_kb_file", &Outcome{Result: "x", Summary: "12 chars (index)"})); string(data) != `{"summary":"12 chars (index)"}` {
		t.Errorf("a read: %s", data)
	}
	// None for another tool, a failure or a call with no summary.
	if b := rowContent("get_labels", &Outcome{Result: "x", Summary: "3 labels"}); b != nil {
		t.Errorf("another tool: %+v", b)
	}
	for _, o := range []*Outcome{nil, {Result: "x"}, {Result: "x", Summary: "error", Failed: true}} {
		if b := rowContent("search_kb", o); b != nil {
			t.Errorf("%+v: %+v", o, b)
		}
	}
}

// Past rowBlockMax bytes the block keeps the first hits that fit and how
// many more there are; one hit too long to fit leaves the summary.
func TestARowsBlockIsCut(t *testing.T) {
	hits := func(n int, path string) *Outcome {
		o := &Outcome{Summary: strconv.Itoa(n) + " hits", Hits: &conversations.Hits{}}
		for i := 0; i < n; i++ {
			o.Hits.Entries = append(o.Hits.Entries, conversations.Hit{Path: path + strconv.Itoa(i) + ".pdf", Kinds: []string{"fts"}, Snippet: strings.Repeat("s", 300)})
		}
		return o
	}
	for _, n := range []int{6, 20, 50, 200} {
		b := rowContent("search_kb", hits(n, "reports/2026/quarterly/plant-"))
		size := jsonSize(b)
		if size > rowBlockMax || b.Hits == nil || len(b.Hits.Entries)+b.Hits.More != n || b.Summary != strconv.Itoa(n)+" hits" {
			t.Errorf("%d hits: %d bytes, %d kept, %d more", n, size, len(b.Hits.Entries), b.Hits.More)
		}
		// As many as fit: one more would not.
		if b.Hits.More > 0 {
			all := hits(n, "reports/2026/quarterly/plant-").Hits.Entries
			k := len(b.Hits.Entries) + 1
			more := &rowBlock{Summary: b.Summary, Hits: &blockHits{More: n - k}}
			for _, h := range all[:k] {
				more.Hits.Entries = append(more.Hits.Entries, blockHit{Path: h.Path, Kinds: h.Kinds})
			}
			if s := jsonSize(more); s <= rowBlockMax {
				t.Errorf("%d hits: %d kept, but %d fit in %d bytes", n, k-1, k, s)
			}
		}
	}
	if b := rowContent("search_kb", hits(6, "short-")); b.Hits.More != 0 || len(b.Hits.Entries) != 6 {
		t.Errorf("six short hits: %+v", b.Hits)
	}
	if b := rowContent("search_kb", hits(1, strings.Repeat("x", 3000))); b == nil || b.Hits != nil || b.Summary != "1 hits" {
		t.Errorf("a hit too long to fit: %+v", b)
	}
}

// Through MCP: a piko chat's session and a person's own get the block as
// structuredContent; another MCP client, an outside harness's session and
// the Studio assistant's own call do not.
func TestOnlyPikosCallsCarryTheRowsBlock(t *testing.T) {
	m := bridgeStudio(t)
	root := m.A.Cfg.KBRoot
	os.MkdirAll(filepath.Join(root, "notes"), 0o755)
	os.WriteFile(filepath.Join(root, "notes", "pump plan.md"), []byte("cavitation\n"), 0o644)
	c := m.Conv.Create(nil, "bob")
	tok, err := m.issueChatToken(bobProxy, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	call := func(who *auth.User, h map[string]string, tool, args string) map[string]any {
		t.Helper()
		_, out := mcpAs(t, m, who, h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`)
		r, _ := out["result"].(map[string]any)
		if r == nil {
			t.Fatalf("%s: %v", tool, out)
		}
		return r
	}
	block := func(r map[string]any) string {
		if r["structuredContent"] == nil {
			return ""
		}
		b, _ := json.Marshal(r["structuredContent"])
		return string(b)
	}
	chat := map[string]string{"Authorization": "Bearer " + tok}
	if got := block(call(bobProxy, chat, "list_kb_dir", `{"path":"notes"}`)); got != `{"summary":"1 entries"}` {
		t.Errorf("a chat's session, a listing: %s", got)
	}
	if got := block(call(bobProxy, nil, "list_kb_dir", `{"path":"notes"}`)); got != `{"summary":"1 entries"}` {
		t.Errorf("a person's own session: %s", got)
	}
	if got := block(call(bobProxy, chat, "read_kb_file", `{"path":"notes/pump plan.md"}`)); !strings.HasPrefix(got, `{"summary":"`) {
		t.Errorf("a chat's session, a read: %s", got)
	}
	if got := block(call(bobOIDC, nil, "list_kb_dir", `{"path":"notes"}`)); got != "" {
		t.Errorf("another MCP client: %s", got)
	}
	// The text is as it was.
	r := call(bobProxy, chat, "list_kb_dir", `{"path":"notes"}`)
	if text, _ := json.Marshal(r["content"]); !strings.Contains(string(text), "- notes/pump plan.md (11b)") || strings.Contains(string(text), "summary") {
		t.Errorf("the text: %s", text)
	}
	if pikoRowCaller(false, &chatToken{Harness: "ursa"}) || pikoRowCaller(false, nil) || !pikoRowCaller(false, &chatToken{}) || !pikoRowCaller(true, nil) {
		t.Error("pikoRowCaller")
	}
}

// A session on another machine that reaches the Studio over a relay gets
// the block as one there that reaches it over HTTPS does.
func TestARelaysCallsCarryTheRowsBlock(t *testing.T) {
	platformFromCLI(t)
	m := parityModule(t, relayPlatform(t, "platform.example", keyFor("platform.example")))
	m.Tools = goTools{m}
	if m.Corpus == nil {
		t.Fatal("no library here")
	}
	root := m.A.Cfg.KBRoot
	os.MkdirAll(filepath.Join(root, "notes"), 0o755)
	os.WriteFile(filepath.Join(root, "notes", "pump plan.md"), []byte("cavitation\n"), 0o644)
	tr := &toolsRelay{m: m, who: localViewer}
	var out struct {
		Result struct {
			StructuredContent json.RawMessage
		}
	}
	a := tr.answer([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_kb_dir","arguments":{"path":"notes"}}}`))
	if err := json.Unmarshal([]byte(a), &out); err != nil || string(out.Result.StructuredContent) != `{"summary":"1 entries"}` {
		t.Errorf("%s %v", a, err)
	}
}
