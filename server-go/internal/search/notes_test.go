package search

import "testing"

// An excluded word that begins with a digit gets one line, with the quoted
// form that searches for it; other exclusions have none.
func TestNumbersNote(t *testing.T) {
	one := `Files holding "40" were left out, as -40 leaves a word out. To search for it, write "-40" in quotes.`
	for _, c := range []struct{ q, want string }{
		{"seal rated -40", one},
		{"seal NOT 40", one},
		{"temperature below -5 C -40 -5", `Files holding "5" or "40" were left out, as -5 and -40 leave words out. To search for them, write "-5" and "-40" in quotes.`},
		{"report -2023", `Files holding "2023" were left out, as -2023 leaves a word out. To search for it, write "-2023" in quotes.`},
		{`seal rated "-40"`, ""},
		{`seal -"40 C"`, ""},
		{"seal -alarm", ""},
		{"seal OR gasket -40", ""},
		{"seal rated", ""},
	} {
		if got := NumbersNote(c.q); got != c.want {
			t.Errorf("%q: %q, want %q", c.q, got, c.want)
		}
	}
}

// The meaning line names the libraries whose words found nothing and whose
// files are listed by meaning, and only those.
func TestMeaningNote(t *testing.T) {
	hit := func(id, label, mode string, kinds ...string) ScopedHit {
		h := ScopedHit{Library: HitLibrary{ID: id, Label: label}}
		h.Mode, h.Kinds = mode, kinds
		return h
	}
	hits := []ScopedHit{hit("kb", "My library", "vector", "vector"), hit("labq", "Lab quotes", "name", "name", "v1"), hit("field", "Field notes", "name", "name"), hit("desk", "Desk", "fts", "fts", "vector")}
	for _, c := range []struct {
		no      []string
		several bool
		want    string
	}{
		{[]string{"kb"}, false, "No file matches the words searched; the files found by meaning are the nearest to them."},
		{[]string{"kb"}, true, "In My library no file matches the words searched; its files found by meaning are the nearest to them."},
		{[]string{"kb", "labq"}, true, "In My library and Lab quotes no file matches the words searched; their files found by meaning are the nearest to them."},
		{[]string{"field"}, true, ""},
		{[]string{"other"}, true, ""},
		{nil, false, ""},
	} {
		if got := MeaningNote(hits, c.no, c.several); got != c.want {
			t.Errorf("%v %v: %q, want %q", c.no, c.several, got, c.want)
		}
	}
	if got := andList([]string{"a", "b", "c"}); got != "a, b and c" {
		t.Errorf("andList: %q", got)
	}
}
