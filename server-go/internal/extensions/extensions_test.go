package extensions

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func personaStudio(t *testing.T) (*Set, string, string) {
	root := t.TempDir()
	kb, idx := filepath.Join(root, "kb"), filepath.Join(root, "idx")
	write(t, filepath.Join(kb, ".agents", "reviewer.md"), "---\nname: reviewer\ndescription: reviews proposals\n---\n\nBe exacting.")
	write(t, filepath.Join(kb, ".agents", "shared-one.md"), "---\nname: shared_one\ndescription: from the corpus\n---\n\nCorpus version.")
	write(t, filepath.Join(idx, "extensions", "agents", "shared-one.md"), "---\nname: shared_one\ndescription: local override\n---\n\nDeployment version.")
	write(t, filepath.Join(idx, "extensions", "agents", "default.md"), "Standing instructions.")
	return New(idx, root, kb), kb, root
}

func TestPersonasMergeCorpusAndDeployment(t *testing.T) {
	s, _, _ := personaStudio(t)
	var names []string
	shared := map[string]bool{}
	for _, p := range s.Personas() {
		names = append(names, p.Name)
		shared[p.Name] = p.Shared
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"default", "reviewer", "shared_one"}) {
		t.Errorf("personas %v", names)
	}
	if !shared["reviewer"] || shared["shared_one"] {
		t.Errorf("shared %v: reviewer is the corpus's, shared_one the deployment's", shared)
	}
}

func TestAgentPrompt(t *testing.T) {
	s, _, root := personaStudio(t)
	write(t, filepath.Join(root, "outside.md"), "SHOULD NOT LOAD")
	for _, c := range []struct{ name, want string }{
		{"reviewer", "Be exacting."},
		{"shared_one", "Deployment version."},
		{"", "Standing instructions."},
		{"nope", "Standing instructions."},
		{"../../outside", "Standing instructions."},
		{"../../../../tmp/outside", "Standing instructions."},
	} {
		if got := s.AgentPrompt(c.name); got != c.want {
			t.Errorf("AgentPrompt(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPersonaIcon(t *testing.T) {
	s, kb, _ := personaStudio(t)
	write(t, filepath.Join(kb, ".agents", "iconic.md"), "---\nname: iconic\ndescription: has a mark\nicon: .agents/icons/iconic.png\n---\n\nBody.")
	write(t, filepath.Join(kb, ".agents", "emo.md"), "---\nname: emo\ndescription: d\nicon: 🛠\n---\n\nBody.")
	icons := map[string]string{}
	for _, p := range s.Personas() {
		icons[p.Name] = p.Icon
	}
	if icons["iconic"] != ".agents/icons/iconic.png" || icons["emo"] != "🛠" {
		t.Errorf("icons %v", icons)
	}
}
