package chat

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// viewerPartsFixture is where the parts below are kept for the page's own
// test (web/test/showInViewerRows.test.tsx), which reads the row each one
// gets: "Opened" for a file shown, "Looked for" for one that was not.
const viewerPartsFixture = "../../../web/test/fixtures/show-in-viewer-parts.json"

type viewerPartCase struct {
	Case   string          `json:"case"`
	Engine string          `json:"engine"` // "studio" (the Studio's loop) or "piko" (through /api/mcp)
	Shown  bool            `json:"shown"`
	Part   json.RawMessage `json:"part"`
}

// TestShowInViewerStoredParts runs show_in_viewer for each kind of file
// shown and each way one is not, as the Studio's loop stores the call (its
// part's result is the tool's summary) and as piko has it (the tool's whole
// answer, as /api/mcp returns it). The parts are kept in a file the page's
// test reads; when a summary's words change, this test says to write the
// file again (STUDIO_WRITE_FIXTURES=1), and the page's test then says
// whether the row still reads right.
func TestShowInViewerStoredParts(t *testing.T) {
	env, _ := eightFolders(t, "")
	dir := filepath.Dir(env["KB_ROOT"])
	put := func(root, rel, data string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(data), 0o644)
	}
	papers, kb := filepath.Join(dir, "src", "papers"), env["KB_ROOT"]
	put(papers, "specs/plot.png", string(onePNG))
	put(papers, "specs/pump.pdf", "%PDF-1.4\n")
	put(papers, "specs/pump notes.docx", "PK\x03\x04")
	put(papers, "specs/part.stl", "solid x\nendsolid x\n")
	put(papers, "specs/readme.md", "# readme\n")
	put(papers, "shared/report.pdf", "%PDF-1.4\n")
	put(kb, "shared/report.pdf", "%PDF-1.4\n")
	put(kb, "notes/pump.pdf", "%PDF-1.4\n")
	// A bucket library not listed yet, whose bucket cannot be reached: a
	// file looked for there could not be checked.
	var defs []map[string]any
	json.Unmarshal([]byte(os.Getenv("STUDIO_LIBRARIES")), &defs)
	empty := filepath.Join(dir, "idx", "scans")
	os.MkdirAll(empty, 0o755)
	defs = append(defs, map[string]any{"id": "scans", "label": "Scans", "indexRoot": empty, "bucket": map[string]any{"location": "pw://me/scans", "path": ""}})
	raw, _ := json.Marshal(defs)
	t.Setenv("STUDIO_LIBRARIES", string(raw))
	// The pw CLI: one workflow, and nothing else answers.
	cli := filepath.Join(dir, "pw")
	os.WriteFile(cli, []byte("#!/bin/sh\ncase \"$*\" in *\"workflows get mesh\"*) echo '{\"name\":\"mesh\"}'; exit 0;; esac\necho 'pw: not here' >&2\nexit 1\n"), 0o755)
	t.Setenv("PW_CLI", cli)
	env["PW_CLI"] = cli

	m, srv, gw, _ := newTestModule(t, env)
	var seen [][]string
	m.Tools = scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}
	scope := []string{"kb", "papers", "scans"}

	cases := []struct {
		name, args string
		shown      bool
	}{
		{"image in another library", `{"kind":"file","target":"specs/plot.png"}`, true},
		{"PDF page in another library", `{"kind":"file","target":"specs/pump.pdf"}`, true},
		{"Office page in another library", `{"kind":"file","target":"specs/pump notes.docx"}`, true},
		{"3D model in another library", `{"kind":"file","target":"specs/part.stl"}`, true},
		{"link only in another library", `{"kind":"file","target":"specs/readme.md"}`, true},
		{"PDF page in the main library", `{"kind":"file","target":"notes/pump.pdf"}`, true},
		{"workflow diagram", `{"kind":"workflow_dag","target":"mesh"}`, true},
		{"not found", `{"kind":"file","target":"specs/gone.pdf"}`, false},
		{"not found in the library named", `{"kind":"file","target":"specs/gone.pdf","library":"papers"}`, false},
		{"in more than one library", `{"kind":"file","target":"shared/report.pdf"}`, false},
		{"could not be checked", `{"kind":"file","target":"specs/pump.pdf","library":"scans"}`, false},
		{"outside the chat's scope", `{"kind":"file","target":"specs/pump.pdf","library":"projects"}`, false},
		{"workflow that does not exist", `{"kind":"workflow_dag","target":"nosuch"}`, false},
	}
	clean := func(b []byte) json.RawMessage {
		return json.RawMessage(bytes.ReplaceAll(b, []byte(dir), []byte("<dir>")))
	}
	var out []viewerPartCase
	for _, c := range cases {
		// The Studio's loop: the part as stored, read back from the chat.
		conv := m.Conv.Create(nil, "")
		gw.load([]reply{call("show_in_viewer", c.args), text("Done.")})
		post(t, srv.URL, map[string]any{"conversationId": conv.ID, "userMessageId": "u1", "library": scope,
			"messages": []any{map[string]any{"role": "user", "content": "Show it."}}})
		var part []byte
		for _, msg := range m.Conv.Get(conv.ID).Messages {
			for _, p := range msg.Parts {
				if p.Kind == "tool_call" && p.Name == "show_in_viewer" {
					part, _ = json.Marshal(p)
				}
			}
		}
		if part == nil {
			t.Fatalf("%s: no part stored", c.name)
		}
		out = append(out, viewerPartCase{c.name, "studio", c.shown, clean(part)})
		// piko: the tool's whole answer, as /api/mcp gives it, in the part
		// piko's history makes of the call.
		o, err := goTools{m}.Execute(httptest.NewRequest("POST", "/api/mcp", nil), "show_in_viewer", c.args, ToolCtx{Library: scope})
		status, result := "ok", ""
		switch {
		case err != nil:
			status, result = "error", err.Error()
		case o.Failed:
			status, result = "error", o.Result
		default:
			result = o.Result
		}
		pk, _ := json.Marshal(map[string]any{"kind": "tool_call", "id": "call_1", "name": "mcp__studio__show_in_viewer", "args": c.args, "status": status, "result": result})
		out = append(out, viewerPartCase{c.name, "piko", c.shown, clean(pk)})
	}
	got, _ := json.MarshalIndent(map[string]any{
		"about": "Written by TestShowInViewerStoredParts (server-go/internal/chat/viewerrows_test.go); STUDIO_WRITE_FIXTURES=1 writes it again.",
		"parts": out,
	}, "", " ")
	got = append(got, '\n')
	if os.Getenv("STUDIO_WRITE_FIXTURES") != "" {
		if err := os.WriteFile(viewerPartsFixture, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, _ := os.ReadFile(viewerPartsFixture)
	if !bytes.Equal(got, want) {
		t.Errorf("show_in_viewer's stored parts changed: write %s again with STUDIO_WRITE_FIXTURES=1 and run web/test/showInViewerRows.test.tsx\n%s", viewerPartsFixture, got)
	}
	// The link under a shown file names a library other than the main one.
	for _, c := range []struct{ name, link string }{
		{"image in another library", "[Open plot.png in Papers](#open=file:specs%2Fplot.png&lib=papers)"},
		{"PDF page in the main library", "[Open pump.pdf in the Library](#open=file:notes%2Fpump.pdf)"},
	} {
		for _, p := range out {
			var part struct{ Result string }
			json.Unmarshal(p.Part, &part)
			if p.Case == c.name && p.Engine == "piko" && !strings.Contains(part.Result, c.link) {
				t.Errorf("%s: no %s in %s", c.name, c.link, part.Result)
			}
		}
	}
	for _, c := range out {
		if strings.Contains(string(c.Part), "<dir>") {
			t.Errorf("%s (%s): a path of this computer in the part: %s", c.Case, c.Engine, c.Part)
		}
	}
}
