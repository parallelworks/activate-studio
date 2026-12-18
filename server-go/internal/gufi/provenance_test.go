package gufi

import "testing"

func TestWithoutProvenance(t *testing.T) {
	for in, want := range map[string]string{
		"<!-- extracted by downmark 0.10.0 -->\n\nInlet [pressure] notes": "Inlet [pressure] notes",
		"<!-- extracted by downmark 0.10.0 —>Inlet [pressure] notes":      "Inlet [pressure] notes",
		"by downmark 0.10.0 (no OCR) --> Quarterly [budget]":              "Quarterly [budget]",
		"the downmark converter is fast":                                  "the downmark converter is fast",
		"":                                                                "",
	} {
		if got := WithoutProvenance(in); got != want {
			t.Errorf("WithoutProvenance(%q) = %q, want %q", in, got, want)
		}
	}
}
