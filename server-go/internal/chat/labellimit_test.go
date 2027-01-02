package chat

import (
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// labelFarName is the file that matches "reservoir" least of its library's
// 121, and carries the label.
const labelFarName = "reservoir-the-one-labeled-with-the-longest-name-of-all.txt"

// labeledLibraries is eightLibraries with 120 more files matching by name
// in desktop and in the main library, and the label "review" on the one
// each ranks last.
func labeledLibraries(t *testing.T) *Module {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skipf("no gufi_dir2index in %s", bin)
	}
	m, roots := eightLibraries(t, bin)
	os.MkdirAll(m.A.Cfg.IndexBase, 0o755)
	libs, _, err := m.Corpus.Reg.Scope(t.Context(), []string{"all"}, viewerOfCtx(ToolCtx{}), "kb")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range libs {
		if l.ID != "desktop" && l.ID != libraries.PrimaryID {
			continue
		}
		for i := range 120 {
			os.WriteFile(filepath.Join(l.SourceRoot, fmt.Sprintf("reservoir-%03d.txt", i)), []byte("x"), 0o644)
		}
		os.WriteFile(filepath.Join(l.SourceRoot, labelFarName), []byte("x"), 0o644)
		if l.ID == libraries.PrimaryID {
			roots[l.ID] = m.A.Cfg.GufiIndex
			os.MkdirAll(filepath.Dir(roots[l.ID]), 0o755)
		}
		os.RemoveAll(roots[l.ID])
		if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", l.SourceRoot, filepath.Dir(roots[l.ID])).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		if l.ID == "desktop" {
			if _, err := m.Corpus.Search.Tags.Library.Set(kbpkg.Library{ID: l.ID, IndexRoot: l.IndexRoot}, labelFarName, []string{"review"}); err != nil {
				t.Fatal(err)
			}
		} else if err := m.Corpus.Search.Tags.Overlay.Set(labelFarName, []string{"review"}); err != nil {
			t.Fatal(err)
		}
	}
	m.Corpus.Search.Tags.Invalidate(t.Context())
	return m
}

// labeledSearch is search_kb as a chat's tool call makes it.
func labeledSearch(t *testing.T, m *Module, scope, labels []string, args map[string]any) *Outcome {
	t.Helper()
	o, err := m.toolSearchKB(httptest.NewRequest("POST", "/", nil), args, ToolCtx{Library: scope, LabelScope: labels})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func cited(o *Outcome) []string {
	var out []string
	for _, f := range o.Files {
		id := "kb"
		if f.Library != nil {
			id = *f.Library
		}
		out = append(out, id+":"+f.Path)
	}
	slices.Sort(out)
	return out
}

// A chat's labels hold in search_kb for the libraries it searches, every
// one, several, or one, the main one or not, and so do the model's own
// tags; the labeled file is found though 120 others match better.
func TestAChatsLabelsHoldInEveryLibrary(t *testing.T) {
	m := labeledLibraries(t)
	desktop, main := "desktop:"+labelFarName, "kb:"+labelFarName
	for _, c := range []struct {
		what   string
		scope  []string
		labels []string
		tags   string
		want   []string
	}{
		{"every library", []string{"all"}, []string{"review"}, "", []string{desktop, main}},
		{"several", []string{"desktop", "papers"}, []string{"review"}, "", []string{desktop}},
		{"one, not the main one", []string{"desktop"}, []string{"review"}, "", []string{desktop}},
		{"the main one", []string{"kb"}, []string{"review"}, "", []string{main}},
		{"the model's tags, every library", []string{"all"}, nil, "review", []string{desktop, main}},
		{"the model's tags, one", []string{"desktop"}, nil, " Review", []string{desktop}},
		{"tags within the chat's labels", []string{"all"}, []string{"review", "draft"}, "review", []string{desktop, main}},
		{"tags outside them widen nothing", []string{"all"}, []string{"draft"}, "review", nil},
		{"a chat's label that can be none", []string{"all"}, []string{"!!"}, "", nil},
	} {
		for _, passages := range []float64{1, 3} {
			args := map[string]any{"query": "reservoir", "limit": 3.0, "passages": passages}
			if c.tags != "" {
				args["tags"] = c.tags
			}
			if got := cited(labeledSearch(t, m, c.scope, c.labels, args)); !slices.Equal(got, c.want) {
				t.Errorf("%s, %v passages: %q, want %q", c.what, passages, got, c.want)
			}
		}
	}
	// Without a limit it is not among them.
	if got := cited(labeledSearch(t, m, []string{"desktop"}, nil, map[string]any{"query": "reservoir", "limit": 3.0})); len(got) == 0 || slices.Contains(got, desktop) {
		t.Errorf("no label: %q", got)
	}
}

// Nothing found says that no file with the label matches, and where it
// looked; a library whose labels cannot be read is named, and is not
// among those.
func TestNothingFoundWithALabelSaysSo(t *testing.T) {
	m := labeledLibraries(t)
	args := map[string]any{"query": "nowhere"}
	o := labeledSearch(t, m, []string{"desktop", "papers"}, []string{"review"}, args)
	if o.Result != "No file with the label review matches. Searched: Desktop, Papers." {
		t.Errorf("%q", o.Result)
	}
	if o := labeledSearch(t, m, []string{"desktop", "papers"}, []string{"review", "draft"}, args); !strings.HasPrefix(o.Result, "No file with one of the labels review or draft matches. Searched: ") {
		t.Errorf("two labels: %q", o.Result)
	}
	if o := labeledSearch(t, m, []string{"desktop", "papers"}, nil, args); !strings.HasPrefix(o.Result, "No matches.") {
		t.Errorf("no label: %q", o.Result)
	}
	os.WriteFile(m.Corpus.Search.Tags.Library.LabelsFile("desktop"), []byte("{"), 0o644)
	args = map[string]any{"query": "reservoir"}
	for _, passages := range []float64{1, 3} {
		args["passages"] = passages
		o = labeledSearch(t, m, []string{"desktop", "papers"}, []string{"review"}, args)
		if len(o.Files) != 0 || !strings.HasPrefix(o.Result, "No file with the label review matches. Searched: Papers.\n") || !strings.Contains(o.Result, "Desktop") || !strings.Contains(o.Result, "its labels could not be read") {
			t.Errorf("desktop's labels not read: %q", o.Result)
		}
		o = labeledSearch(t, m, []string{"desktop"}, []string{"review"}, args)
		if len(o.Files) != 0 || !strings.HasPrefix(o.Result, "No library could be searched for files with the label review.\n") {
			t.Errorf("desktop alone, its labels not read: %q", o.Result)
		}
	}
}

// With no GUFI, the text search of the main library's files keeps to the
// labels too, and searches nothing where they cannot be read.
func TestTheTextSearchWithoutGufiKeepsToTheLabels(t *testing.T) {
	m, _ := eightLibraries(t, "")
	os.MkdirAll(m.A.Cfg.IndexBase, 0o755)
	root := m.A.Cfg.KBRoot
	for i := range 30 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("a%02d.txt", i)), []byte("reservoir"), 0o644)
	}
	os.MkdirAll(filepath.Join(root, "z", "in"), 0o755)
	os.WriteFile(filepath.Join(root, "z", "in", "last.txt"), []byte("reservoir"), 0o644)
	os.WriteFile(filepath.Join(root, "z", "own.txt"), []byte("reservoir"), 0o644)
	tags := m.Corpus.Search.Tags
	tags.Overlay.Set("z/in", []string{"review"})
	tags.Overlay.Set("z/own.txt", []string{"draft"})
	args := map[string]any{"query": "reservoir", "limit": 3.0}
	if got := cited(labeledSearch(t, m, []string{"kb"}, []string{"review"}, args)); !slices.Equal(got, []string{"kb:z/in/last.txt"}) {
		t.Errorf("a folder's label: %q", got)
	}
	if got := cited(labeledSearch(t, m, []string{"kb"}, []string{"review", "draft"}, args)); !slices.Equal(got, []string{"kb:z/in/last.txt", "kb:z/own.txt"}) {
		t.Errorf("two labels: %q", got)
	}
	if o := labeledSearch(t, m, []string{"kb"}, []string{"nobodys"}, args); len(o.Files) != 0 || !strings.HasPrefix(o.Result, "No file with the label nobodys matches. Searched: ") {
		t.Errorf("none: %q", o.Result)
	}
	if got := cited(labeledSearch(t, m, []string{"kb"}, nil, args)); len(got) != 3 {
		t.Errorf("no label: %q", got)
	}
	if os.Geteuid() != 0 {
		// A file this account may list and not read: whether it carries
		// the label cannot be told, so it is counted and not listed.
		closed := filepath.Join(root, "z", "own.txt")
		tags.Overlay.Set("z/own.txt", nil)
		os.Chmod(closed, 0o000)
		carries, unread, err := tags.FilesCarry([]string{"review"})
		if err != nil || carries("z/own.txt") || unread() != 1 {
			t.Errorf("a file's label not read: %v, %d", err, unread())
		}
		os.Chmod(closed, 0o644)
	}
	os.WriteFile(filepath.Join(m.A.Cfg.IndexBase, "tags-overlay.json"), []byte("{not json"), 0o644)
	if o := labeledSearch(t, m, []string{"kb"}, []string{"review"}, args); len(o.Files) != 0 || !strings.Contains(o.Result, "its labels could not be read") || !strings.HasPrefix(o.Result, "No library could be searched") {
		t.Errorf("labels not read: %q", o.Result)
	}
}

// The model is told which tools a chat's labels hold.
func TestTheModelIsToldWhichToolsTheLabelsHold(t *testing.T) {
	s := scopeSaid(nil, []string{"review"})
	if !strings.Contains(s, "labeled: review. search_kb, read_kb_file, read_original, list_kb_dir and query_corpus give only files with one of those labels") || !strings.Contains(s, "A file the person names in a message, links with @ or attaches is read too, and so is one these tools wrote in this chat.") {
		t.Errorf("%q", s)
	}
}
