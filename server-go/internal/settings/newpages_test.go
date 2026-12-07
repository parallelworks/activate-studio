package settings

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A page added after a sections list was saved shows on that list; a list
// saved since keeps the choice it records.
func TestSavedSectionsGainNewPages(t *testing.T) {
	old := []string{"chat", "library", "search", "query", "overview", "history", "agents", "settings", "help"}
	for _, c := range []struct {
		name  string
		saved string
		want  []string
	}{
		{"saved before Transfers", `{"setupDone":true,"sections":["chat","library","search","query","overview","history","agents","settings","help"]}`,
			[]string{"chat", "library", "transfers", "search", "query", "overview", "history", "agents", "terminal", "settings", "help"}},
		{"saved at generation 1 gains Terminal", `{"setupDone":true,"sections":["chat","library","transfers","search","query","overview","history","agents","settings","help"],"sectionsGen":1}`,
			[]string{"chat", "library", "transfers", "search", "query", "overview", "history", "agents", "terminal", "settings", "help"}},
		{"switched off since", `{"setupDone":true,"sections":["chat","library","search","query","overview","history","agents","settings","help"],"sectionsGen":1}`,
			[]string{"chat", "library", "search", "query", "overview", "history", "agents", "terminal", "settings", "help"}},
		{"switched off since generation 2", `{"setupDone":true,"sections":["chat","library","transfers","search","settings","help"],"sectionsGen":2}`,
			[]string{"chat", "library", "transfers", "search", "settings", "help"}},
		{"no library on the list", `{"setupDone":true,"sections":["chat","search","settings","help"]}`,
			[]string{"terminal", "transfers", "chat", "search", "settings", "help"}},
		{"every page", `{"setupDone":true,"sections":[]}`, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "settings.json"), []byte(c.saved), 0o644)
			s := Open(dir, "/somewhere/kb", false, func(string) (string, bool) { return "", false })
			if got := s.Effective().Sections; !slices.Equal(got, c.want) {
				t.Errorf("sections %q, want %q", got, c.want)
			}
		})
	}
	// The saved list itself is not changed.
	in := slices.Clone(old)
	WithNewPages(in, 0)
	if !slices.Equal(in, old) {
		t.Errorf("the saved list changed: %q", in)
	}
}

// A personal install with nothing saved starts with every page it shows,
// Terminal among them.
func TestFreshPersonalInstallIncludesTerminal(t *testing.T) {
	s := Open(t.TempDir(), "/somewhere/kb", false, func(string) (string, bool) { return "", false })
	got := s.Effective().Sections
	if !slices.Equal(got, PersonalSections) {
		t.Errorf("sections %q, want the personal list %q", got, PersonalSections)
	}
	if !slices.Contains(got, "terminal") {
		t.Errorf("sections %q do not include terminal", got)
	}
}
