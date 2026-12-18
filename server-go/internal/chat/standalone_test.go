package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A Studio on a computer of its own, as the macOS app runs it: a model
// server named by OPENAI_BASE_URL, no pw CLI sign-in, no platform. Nothing
// that needs a platform is offered or run.

type sentRequest struct {
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name       string          `json:"name"`
			Parameters json.RawMessage `json:"parameters"`
		} `json:"function"`
	} `json:"tools"`
}

func (g *fakeGateway) sent(t *testing.T, i int) sentRequest {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if i < 0 {
		i += len(g.requests)
	}
	var s sentRequest
	if err := json.Unmarshal(g.requests[i], &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s sentRequest) toolNames() []string {
	var out []string
	for _, x := range s.Tools {
		out = append(out, x.Function.Name)
	}
	return out
}

func (s sentRequest) toolResults() []string {
	var out []string
	for _, m := range s.Messages {
		if m.Role == "tool" {
			var c string
			json.Unmarshal(m.Content, &c)
			out = append(out, c)
		}
	}
	return out
}

func standaloneModule(t *testing.T) (*Module, string, *fakeGateway, string) {
	t.Helper()
	dir := t.TempDir()
	// A pw CLI that notes every call, which nothing here may make.
	pwLog := filepath.Join(dir, "pw.log")
	os.WriteFile(filepath.Join(dir, "pw"), []byte("#!/bin/sh\necho \"$@\" >> '"+pwLog+"'\necho '[]'\n"), 0o755)
	m, srv, gw, _ := newTestModule(t, map[string]string{"PW_CLI": filepath.Join(dir, "pw"), "PW_CREDENTIALS_DIR": filepath.Join(dir, "no-pw-sign-in")})
	m.Tools = realTools{goTools{m: m}, m.Tools.(fakeTools)}
	m.A.Cfg.GufiBin = t.TempDir()
	return m, srv.URL, gw, pwLog
}

func TestAStudioWithoutAPlatformOffersNoPlatformTools(t *testing.T) {
	m, base, gw, pwLog := standaloneModule(t)
	if m.A.Providers.PlatformAvailable(nil, "") {
		t.Fatal("a model server beside the Studio is taken for a platform")
	}
	gw.load([]reply{text("He is not named in the knowledge base. " + strings.Repeat("That is what the knowledge base says about it, and nothing in it says otherwise. ", 3))})
	post(t, base, map[string]any{"model": "local-model", "conversationId": "c-storage", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "Who is the godfather of parallel file systems and storage?"}}})
	req := gw.sent(t, 0)
	sent := req.toolNames()
	for _, n := range []string{"search_kb", "read_kb_file", "list_kb_dir"} {
		if !slices.Contains(sent, n) {
			t.Errorf("%s is not offered", n)
		}
	}
	for _, n := range []string{"list_workflows", "list_clusters", "pw_help", "list_storage", "list_sessions", "start_agent", "delegate", "stop_cluster", "run_workflow"} {
		if slices.Contains(sent, n) {
			t.Errorf("%s is offered", n)
		}
	}
	for _, x := range req.Tools {
		if x.Function.Name != MoreTools {
			continue
		}
		var p struct {
			Properties struct {
				Group struct {
					Enum []string `json:"enum"`
				} `json:"group"`
			} `json:"properties"`
		}
		json.Unmarshal(x.Function.Parameters, &p)
		for _, g := range PlatformGroups {
			if slices.Contains(p.Properties.Group.Enum, g) {
				t.Errorf("more_tools names the platform group %s: %q", g, p.Properties.Group.Enum)
			}
		}
	}
	var system string
	json.Unmarshal(req.Messages[0].Content, &system)
	if regexp.MustCompile(`Platform workflows registered|Platform tools are not listed|list_sessions|When delegating`).MatchString(system) || !strings.Contains(system, "search_kb") {
		t.Errorf("system prompt: %.400s", system)
	}
	if _, err := os.Stat(pwLog); err == nil {
		t.Error("the pw CLI was asked for a catalog")
	}

	// The reader's Tools menu has no switch for the platform.
	var ids []string
	for _, o := range get(t, base+"/api/chat/tool-options")["tools"].([]any) {
		ids = append(ids, o.(map[string]any)["id"].(string))
	}
	if !slices.Contains(ids, "kb") {
		t.Errorf("no kb switch: %q", ids)
	}
	for _, id := range PlatformGroups {
		if slices.Contains(ids, id) {
			t.Errorf("a %s switch: %q", id, ids)
		}
	}
}

func TestAToolThatWasNotOfferedIsNotRun(t *testing.T) {
	_, base, gw, pwLog := standaloneModule(t)
	calls := []any{}
	for i, c := range [][2]string{{"list_clusters", `{}`}, {"pw_help", `{"command":"clusters"}`}, {MoreTools, `{"group":"workflows"}`}} {
		calls = append(calls, map[string]any{"index": i, "id": "call_" + c[0], "type": "function", "function": map[string]any{"name": c[0], "arguments": c[1]}})
	}
	gw.load([]reply{
		{frames: []any{delta(map[string]any{"tool_calls": calls}), finish("tool_calls")}},
		text("Answered without them. " + strings.Repeat("That is what the knowledge base says about it, and nothing in it says otherwise. ", 3)),
	})
	sse := post(t, base, map[string]any{"model": "local-model", "conversationId": "c-clusters", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "Which clusters can I use?"}}})
	last := gw.sent(t, -1)
	want := []string{
		"list_clusters is not available in this Studio, so it did not run. Answer with the tools you have.",
		"pw_help is not available in this Studio, so it did not run. Answer with the tools you have.",
		"The workflows tools are not available in this Studio. Answer with the tools you have.",
	}
	if got := last.toolResults(); !slices.Equal(got, want) {
		t.Errorf("tool results %q", got)
	}
	if slices.Contains(last.toolNames(), "list_clusters") {
		t.Error("the workflows group joined")
	}
	if _, err := os.Stat(pwLog); err == nil {
		t.Error("the pw CLI ran")
	}
	if !strings.Contains(sse, `"summary":"not available"`) {
		t.Error("no tool result says not available")
	}
}

// read_kb_file returns a document's text from a library the Studio built
// of another folder, from that library's own extraction cache.
func TestReadKBFileOfABuiltLibrary(t *testing.T) {
	_, base, gw, _ := standaloneModule(t)
	ix := os.Getenv("INDEX_BASE")
	shelf := filepath.Join(filepath.Dir(ix), "shelf")
	cache := filepath.Join(ix, "libraries", "shelf", "extract")
	os.MkdirAll(filepath.Join(shelf, "reports"), 0o755)
	os.WriteFile(filepath.Join(shelf, "reports", "site survey.docx"), []byte("PK\x03\x04 not text"), 0o644)
	os.WriteFile(filepath.Join(shelf, "reports", "scan.pdf"), []byte("%PDF-1.4 not text"), 0o644)
	os.MkdirAll(filepath.Join(cache, "reports"), 0o755)
	os.WriteFile(filepath.Join(cache, "reports", "site survey.docx.txt"), []byte("<!-- extracted by downmark 0.10.0 -->\n\n# Site survey\n\nThe pump house floods in spring.\n"), 0o644)
	defs, _ := json.Marshal([]map[string]any{{"id": "shelf", "label": "Shelf", "indexRoot": filepath.Join(ix, "libraries", "shelf", "index"), "sourceRoot": shelf,
		"build": map[string]any{"indexDir": filepath.Join(ix, "libraries", "shelf"), "cacheRoot": cache, "managed": true, "state": "ready", "error": nil, "builtAt": nil, "files": 2, "dirs": 1}}})
	os.WriteFile(filepath.Join(ix, "libraries.json"), defs, 0o644)

	gw.load([]reply{
		call("read_kb_file", `{"paths":["reports/site survey.docx","reports/scan.pdf"]}`),
		text("It floods in spring [reports/site survey.docx]. " + strings.Repeat("That is what the knowledge base says about it, and nothing in it says otherwise. ", 3)),
	})
	post(t, base, map[string]any{"model": "local-model", "conversationId": "c-shelf", "userMessageId": "u1", "library": "shelf",
		"messages": []any{map[string]any{"role": "user", "content": "When does the pump house flood?"}}})
	results := gw.sent(t, -1).toolResults()
	if len(results) != 1 {
		t.Fatalf("tool results %q", results)
	}
	r := results[0]
	if !strings.Contains(r, "### reports/site survey.docx\n[source: extracted text kept by the library]\n# Site survey\n\nThe pump house floods in spring.") || strings.Contains(r, "downmark") {
		t.Errorf("the document's text: %s", r)
	}
	if !regexp.MustCompile(`### reports/scan\.pdf\nNo text has been read out of reports/scan\.pdf \(a document, \d+ bytes\): Shelf has not extracted it`).MatchString(r) {
		t.Errorf("the scan: %s", r)
	}
}
