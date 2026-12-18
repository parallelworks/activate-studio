package search

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// The refined form's text field without its syntax is the phrase searched
// by meaning.
func TestMeaningPhrase(t *testing.T) {
	for _, c := range [][2]string{
		{`"wind turbine" AND blade NOT crack*`, "wind turbine blade crack"},
		{"NEAR(blade fatigue, 5) OR (rotor AND gearbox)", "blade fatigue rotor gearbox"},
		{"title:budget ^first", "budget first"},
		{"why did the blades crack", "why did the blades crack"},
	} {
		if got := MeaningPhrase(c[0]); got != c[1] {
			t.Errorf("MeaningPhrase(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestRefineNeedsOneOfItsFields(t *testing.T) {
	if r := RefineOf("", "", ""); r != nil {
		t.Errorf("no fields: %+v", r)
	}
	if r := RefineOf("  ", "", ""); r != nil {
		t.Errorf("a blank name: %+v", r)
	}
	if r := RefineOf("*.docx", "", ""); r == nil || *r != (gufi.RefineSpec{Name: "*.docx", Match: "any"}) {
		t.Errorf("a name: %+v", r)
	}
	if r := RefineOf("", "budget", "ALL"); r == nil || *r != (gufi.RefineSpec{Text: "budget", Match: "all"}) {
		t.Errorf("text with ALL: %+v", r)
	}
}

// Meaning found apart from the walk is kept as the walk's name field keeps
// files.
func TestNamePathMatches(t *testing.T) {
	for _, c := range []struct {
		name, rel string
		want      bool
	}{
		{"*.docx", "a/plan.docx", true},
		{"*.docx", "a/near.md", false},
		{"budget", "budget/plan.docx", true},
		{"reports/*.pdf", "reports/q3.pdf", true},
		{"*.docx -old", "old.docx", false},
		{"*.pdf OR *.docx", "x.docx", true},
	} {
		if got := NamePathMatches(c.name, c.rel); got != c.want {
			t.Errorf("NamePathMatches(%q, %q) = %v", c.name, c.rel, got)
		}
	}
}
