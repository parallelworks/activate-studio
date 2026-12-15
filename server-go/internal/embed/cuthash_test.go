package embed

import "testing"

// TestCutFromHash is the window a stored passage was cut with, from the cut
// version its hash starts with: what the semantic map joins passages by.
func TestCutFromHash(t *testing.T) {
	for _, c := range []struct {
		h    string
		w    Window
		ok   bool
		note string
	}{
		{"w800.680:c23906778d34aa07d958da7afbc3a58430b7548d", Window{Cap: 800, Step: 680}, true, "the window"},
		{"w400.340:abc", Window{Cap: 400, Step: 340}, true, "a narrower one"},
		{"dbbafec83c124e10965ce6e7993c18afe4f5ce68", Window{}, false, "before the cut version"},
		{"w800:x", Window{}, false, "no step"},
		{"w800.680", Window{}, false, "no version"},
		{"w0.0:x", Window{}, false, "no characters"},
		{"w800.9999:x", Window{}, false, "a step past the window"},
		{"", Window{}, false, "nothing"},
	} {
		got, ok := CutFromHash(c.h)
		if ok != c.ok || got != c.w {
			t.Errorf("%q (%s): %v %v, want %v %v", c.h, c.note, got, ok, c.w, c.ok)
		}
	}
}
