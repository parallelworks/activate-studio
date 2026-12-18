package chat

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/extensions"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

func TestPlatformToolHashesMatchTheCatalog(t *testing.T) {
	for name, want := range nodeHashes {
		if got := toolHash(name); got != want {
			t.Errorf("toolHash(%s) = %s, Node's is %s", name, got, want)
		}
	}
	if len(nodeHashes) != len(platformByName) {
		t.Errorf("%d hashes for %d platform tools", len(nodeHashes), len(platformByName))
	}
}

func TestSplitToolArgs(t *testing.T) {
	got := splitToolArgs(`--flag "two words" 'it''s' "" x`)
	want := []string{"--flag", "two words", "its", "", "x"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
}

// Only the groups a reply needs go to the model: the knowledge base tools
// always, the others when the question or the conversation calls for them,
// and more_tools to add the rest.
func TestToolGroups(t *testing.T) {
	groups := initialToolGroups("Which proposals mention cybersecurity? Summarize them.", nil)
	sent := specNames(selectToolSpecs(builtinSpecs, groups))
	if len(groups) != 0 || len(sent) >= len(builtinSpecs)/2 {
		t.Errorf("a question about documents: groups %v, %d of %d tools", groups, len(sent), len(builtinSpecs))
	}
	for _, n := range []string{"search_kb", "read_kb_file", "list_kb_dir", MoreTools} {
		if !slices.Contains(sent, n) {
			t.Errorf("%s not sent", n)
		}
	}
	for _, n := range []string{"run_workflow", "start_agent", "write_kb_file"} {
		if slices.Contains(sent, n) {
			t.Errorf("%s sent", n)
		}
	}

	for _, c := range []struct {
		text, group string
		used        []string
	}{
		{"Launch the DOE workflow on the cluster", "workflows", nil},
		{"What applications does my ACTIVATE account offer?", "workflows", nil},
		{"Delegate this to two agents", "agents", nil},
		{"Label these files as draft", "editing", nil},
		{"And what about the second one?", "workflows", []string{"watch_run"}},
		{"Stop cluster-a, it is idle", "changes", nil},
		{"cancel that run", "changes", nil},
		{"How much storage do I have in buckets?", "workflows", nil},
	} {
		if !initialToolGroups(c.text, c.used)[c.group] {
			t.Errorf("%q (after %v) does not bring %s", c.text, c.used, c.group)
		}
	}
	if initialToolGroups("Which clusters are running?", nil)["changes"] {
		t.Error("a question about clusters is taken for a change")
	}
	all := map[string]bool{"workflows": true, "agents": true, "editing": true, "changes": true, "transfers": true}
	if slices.Contains(specNames(selectToolSpecs(builtinSpecs, all)), MoreTools) {
		t.Error("more_tools offered with nothing left to add")
	}
	for name, want := range map[string]string{"stop_cluster": "changes", "list_storage": "workflows", "run_workflow": "workflows", "search_kb": ""} {
		if got := toolGroupOf(name); got != want {
			t.Errorf("toolGroupOf(%s) = %q, want %q", name, got, want)
		}
	}
}

// The reader switches tools by kind, and a kind switched off is neither
// sent nor offered through more_tools.
func TestReaderToolSwitches(t *testing.T) {
	m := commandsModule(t)
	for name, want := range map[string]string{"search_kb": "kb", "run_workflow": "workflows", "write_kb_file": "editing"} {
		if got := m.toolOptionOf(name); got != want {
			t.Errorf("toolOptionOf(%s) = %q, want %q", name, got, want)
		}
	}
	var ids []string
	for _, o := range m.readerToolOptions() {
		var e struct{ ID string }
		b, _ := json.Marshal(o)
		json.Unmarshal(b, &e)
		ids = append(ids, e.ID)
	}
	if len(ids) == 0 || ids[0] != "kb" {
		t.Errorf("the knowledge base is not first: %q", ids)
	}
	for _, id := range []string{"kb", "workflows", "agents", "editing"} {
		if !slices.Contains(ids, id) {
			t.Errorf("no %s switch: %q", id, ids)
		}
	}

	allowed := map[string]bool{"kb": true, "agents": true}
	if !m.readerAllows("search_kb", allowed) || m.readerAllows("run_workflow", allowed) || !m.readerAllows(MoreTools, allowed) || !m.readerAllows("run_workflow", nil) {
		t.Error("readerAllows")
	}
	var on []ToolSpec
	for _, s := range builtinSpecs {
		if m.readerAllows(s.Name, allowed) {
			on = append(on, s)
		}
	}
	sent := selectToolSpecs(on, map[string]bool{})
	if slices.Contains(specNames(sent), "run_workflow") {
		t.Error("run_workflow sent with workflows switched off")
	}
	i := slices.IndexFunc(sent, func(s ToolSpec) bool { return s.Name == MoreTools })
	if i < 0 {
		t.Fatal("no more_tools")
	}
	var params struct {
		Properties struct {
			Group struct {
				Enum []string `json:"enum"`
			} `json:"group"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(sent[i].Parameters, &params); err != nil || !slices.Equal(params.Properties.Group.Enum, []string{"agents"}) {
		t.Errorf("more_tools offers %q (%v)", params.Properties.Group.Enum, err)
	}
}

// read_kb_file reads several files in one call, each under its own heading.
func TestReadSeveralFiles(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	os.WriteFile(filepath.Join(kb, "a.md"), []byte("alpha body"), 0o644)
	os.WriteFile(filepath.Join(kb, "b.md"), []byte("bravo body"), 0o644)
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web")}[k]
	})
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	out, ok := Default.executeInGo(r, "read_kb_file", `{"paths":["a.md","b.md","missing.md"]}`, ToolCtx{})
	if !ok || out == nil || out.Summary != "3 files" {
		t.Fatalf("%v %+v", ok, out)
	}
	for _, want := range []string{"### a.md\n[source: ", "alpha body", "### b.md\n[source: ", "bravo body", "### missing.md\nnot read: "} {
		if !strings.Contains(out.Result, want) {
			t.Errorf("lacks %q:\n%s", want, out.Result)
		}
	}
	if strings.Index(out.Result, "### a.md") > strings.Index(out.Result, "### b.md") || strings.Index(out.Result, "### b.md") > strings.Index(out.Result, "### missing.md") {
		t.Errorf("not in the order asked:\n%s", out.Result)
	}
}

func TestLargeSkillLibraryKeepsUseSkillShort(t *testing.T) {
	idx := t.TempDir()
	dir := filepath.Join(idx, "extensions", "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	long := "Produces a structured competitive analysis from corpus material, covering positioning, pricing, and differentiators"
	for i := range 60 {
		body := fmt.Sprintf("---\nname: skill_%d\ndescription: %s\n---\n\nBody.", i, long)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("skill-%d.md", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	spec := skillToolSpec(extensions.New(idx, t.TempDir(), t.TempDir()))
	if spec == nil {
		t.Fatal("no use_skill with 60 skills")
	}
	// Unclipped, the description is about 8,800 characters on every request.
	if n := len([]rune(spec.Description)); n >= 5000 {
		t.Errorf("description is %d characters", n)
	}
	if !strings.Contains(spec.Description, "shortened") {
		t.Errorf("description does not say it is shortened: %.200s", spec.Description)
	}
	var params struct {
		Properties struct {
			Name struct {
				Enum []string `json:"enum"`
			} `json:"name"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(spec.Parameters, &params); err != nil {
		t.Fatal(err)
	}
	if len(params.Properties.Name.Enum) != 60 {
		t.Errorf("%d skills selectable, want 60", len(params.Properties.Name.Enum))
	}
}
