package foldergate

import (
	"strings"
	"testing"
	"unicode"
)

// Finding a library reads an id as the Studio did before the setting
// (FindID); the gate reads it widely to refuse (MayNameShared). Every value
// the Studio finds the shared library by, the gate counts as naming it, so
// no spelling reaches it past the gate; and a spelling the gate counts
// that FindID does not finds no library at all.
func TestFindingAnIDIsNarrowerThanTheGate(t *testing.T) {
	var marks []rune
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			marks = append(marks, r)
		}
	}
	marks = append(marks, 0, 'x', '/', '.', ',')
	var vals []string
	for _, base := range []string{"kb", "KB", "Kb", "kB", "", "other", "all"} {
		vals = append(vals, base)
		for _, m := range marks {
			c := string(m)
			vals = append(vals, c+base, base+c, c+base+c, c, c+c, base[:len(base)/2]+c+base[len(base)/2:])
		}
	}
	found := 0
	for _, v := range vals {
		if FindID(v) == SharedID {
			found++
			if !MayNameShared(v) {
				t.Errorf("%q finds the shared library and the gate does not count it", v)
			}
		}
	}
	if found == 0 {
		t.Fatal("no value found the shared library")
	}
	// As before the setting: spaces trimmed, none for the shared library,
	// case and every other mark kept.
	for v, want := range map[string]string{"kb": "kb", " kb ": "kb", "\tkb\n": "kb", "": "kb", "  ": "kb", "\u00a0kb": "kb",
		"KB": "KB", "Kb": "Kb", "\u200bkb": "\u200bkb", "kb\u200b": "kb\u200b", "\ufeffkb": "\ufeffkb", "\u200b": "\u200b",
		"other\u200b": "other\u200b", "kb/": "kb/", "kb\x00": "kb\x00"} {
		if got := FindID(v); got != want {
			t.Errorf("FindID(%q) = %q, want %q", v, got, want)
		}
	}
	for _, v := range []string{"KB", "Kb", "\u200bkb", "kb\u200b", "\ufeffkb", "\u200b", " ", ""} {
		if !MayNameShared(v) {
			t.Errorf("the gate does not count %q", v)
		}
	}
	if MayNameShared("other\u200b") || MayNameShared("kb/") || strings.Contains(FindID("x"), "kb") {
		t.Error("the gate counts another library")
	}
}
