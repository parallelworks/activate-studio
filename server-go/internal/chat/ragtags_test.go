package chat

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
)

// X-RAG-Tags: the context is of the labeled files, however low they rank
// among the library's; with none labeled or with labels that cannot be
// read there is none; and without tags no label is asked for.
func TestContextWithTagsIsOfTheLabeledFiles(t *testing.T) {
	m := labeledLibraries(t)
	ask := func(q string, tags ...string) (*ragContext, []string, error) {
		tc, done := gufitrace.Start(t.Context(), "tool")
		ok, c, err := m.retrieve(httptest.NewRequest("POST", "/", nil).WithContext(tc), q, 2, tags)
		if !ok {
			t.Fatal("no index")
		}
		var sent []string
		for _, c := range done() {
			sent = append(sent, c.Command)
		}
		return c, sent, err
	}
	for _, q := range []string{"reservoir", "reservoir turbine ledger harbor"} {
		if c, _, err := ask(q, "review"); err != nil || c == nil && q == "reservoir" || c != nil && (c.Blocks != 1 || !strings.HasPrefix(c.Text, "[1] "+labelFarName+" (labels: review)\n")) {
			t.Errorf("%s: %+v %v", q, c, err)
		}
	}
	if c, _, err := ask("reservoir", "draft"); err != nil || c != nil {
		t.Errorf("a label on no file: %+v %v", c, err)
	}
	c, sent, err := ask("reservoir")
	if err != nil || c == nil || c.Blocks != 2 || strings.Contains(c.Text, labelFarName) {
		t.Errorf("no tags: %+v %v", c, err)
	}
	for _, s := range sent {
		if strings.Contains(s, "studio_l") || strings.Contains(s, " lf") {
			t.Errorf("no tags: %q", s)
		}
	}
	f := filepath.Join(m.A.Cfg.IndexBase, "tags-overlay.json")
	if err := os.WriteFile(f, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.Corpus.Search.Tags.Invalidate(t.Context())
	if c, _, err := ask("reservoir", "review"); err == nil || c != nil || !strings.Contains(err.Error(), "was not searched: its labels could not be read") {
		t.Errorf("labels not read: %+v %v", c, err)
	}
}
