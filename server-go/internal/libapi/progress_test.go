package libapi

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// A library's card shows the phase its passes are in, with their counts.
func TestPhaseProgress(t *testing.T) {
	var phase string
	var cur *string
	at := func(p string, _ int, c *string) { phase, cur = p, c }
	embed, write := "embed", "write"
	for _, c := range []struct {
		p           index.Phase
		share       string
		phase, want string
	}{
		{index.Phase{ID: "documents", State: "running", Done: 12, Total: 1130}, "", "Extracting text", "12 of 1,130 documents"},
		{index.Phase{ID: "documents", State: "running", Done: 1, Total: 2}, "smbfs", "Extracting text", "1 of 2 documents, each copied from the network share first"},
		{index.Phase{ID: "text", State: "running", Done: 3, Total: 9}, "", "Adding the text to the index", "3 of 9 folders"},
		{index.Phase{ID: "meaning", State: "running", Step: &embed, Unit: "passages", Done: 4, Total: 40}, "", "Computing search by meaning", "4 of 40 passages"},
		{index.Phase{ID: "meaning", State: "running", Step: &write, Unit: "folders", Done: 3, Total: 12}, "", "Computing search by meaning", "3 of 12 folders"},
		{index.Phase{ID: "documents", State: "running"}, "", "Extracting text", ""},
	} {
		phase, cur = "", nil
		phaseProgress(c.p, c.share, at)
		got := ""
		if cur != nil {
			got = *cur
		}
		if phase != c.phase || got != c.want {
			t.Errorf("%+v: %q %q", c.p, phase, got)
		}
	}
	phase = "unchanged"
	phaseProgress(index.Phase{ID: "documents", State: "done"}, "", at)
	phaseProgress(index.Phase{ID: "names", State: "running"}, "", at)
	if phase != "unchanged" {
		t.Errorf("a finished phase, or one shown otherwise, moved the card: %q", phase)
	}
}
