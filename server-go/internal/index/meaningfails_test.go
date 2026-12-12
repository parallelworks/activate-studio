//go:build unix

package index

import (
	"strings"
	"testing"
)

// A build whose passages none can be embedded (no ONNX model, and a GGUF
// model sqlite-lembed cannot load, or no sqlite-lembed at all) ends done,
// with a warning; its meaning phase counts no new vector and says why.
func TestAMeaningPhaseThatEmbedsNothingSaysWhy(t *testing.T) {
	f, _ := embedderFixture(t)
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "meaning-full"}); err != nil {
		t.Fatal(err)
	}
	j := f.finished(mustBuild(t, f.ix).ID)
	if j.State != "done" {
		t.Fatalf("build %s %v: %s", j.State, j.Error, phaseStates(j))
	}
	var note string
	for _, p := range j.Phases {
		if p.ID == "meaning" {
			note = noteOf(p.Note)
		}
	}
	for _, want := range []string{" passages, 0 new; ", " not embedded: the ONNX backend cannot run (no ONNX model in ", "sqlite-lembed"} {
		if !strings.Contains(note, want) {
			t.Errorf("the meaning note does not say %q: %s", want, note)
		}
	}
	if j.WarningCount == 0 || !strings.Contains(strings.Join(j.Warnings, "\n"), "sqlite-lembed") {
		t.Errorf("the job has no warning about it: %d %q", j.WarningCount, j.Warnings)
	}
}
