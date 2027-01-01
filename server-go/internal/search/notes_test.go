package search

import (
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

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
// files are listed by meaning, and only those, and says what is known:
// one word or phrase no file was found with; several, of which files may
// hold some; alternatives; an excluded word, which leaves out files that
// hold them. A word of a script written without spaces, which the word
// index does not split, gets nothing.
func TestMeaningNote(t *testing.T) {
	hit := func(id, label, mode string, kinds ...string) ScopedHit {
		h := ScopedHit{Library: HitLibrary{ID: id, Label: label}}
		h.Mode, h.Kinds = mode, kinds
		return h
	}
	hits := []ScopedHit{hit("kb", "My library", "vector", "vector"), hit("labq", "Lab quotes", "name", "name", "v1"), hit("field", "Field notes", "name", "name"), hit("desk", "Desk", "fts", "fts", "vector")}
	one := []libraries.Library{{ID: "kb", Label: "My library"}}
	all := append(slices.Clone(one), libraries.Library{ID: "labq", Label: "Lab quotes"}, libraries.Library{ID: "field", Label: "Field notes"}, libraries.Library{ID: "desk", Label: "Desk"})
	for _, c := range []struct {
		q       string
		no      []string
		several bool
		want    string
	}{
		{"lubrication", []string{"kb"}, false, "No file was found with the word searched; the files found by meaning are the nearest to it."},
		{`"lubrication schedule"`, []string{"kb"}, false, "No file was found with the phrase searched; the files found by meaning are the nearest to it."},
		{"pump seal leakage rate", []string{"kb"}, false, "No file was found with all the words searched; the files found by meaning are the nearest to them and may hold some of them."},
		{"why did the seal leak", []string{"kb"}, false, "No file was found with all the words searched; the files found by meaning are the nearest to them and may hold some of them."},
		{"pump OR valve", []string{"kb"}, false, "No file was found with any of the words searched; the files found by meaning are the nearest to them."},
		{"pump seal OR valve", []string{"kb"}, false, "No file was found with all the words searched; the files found by meaning are the nearest to them and may hold some of them."},
		{"compressor -compressor", []string{"kb"}, false, "No file matches the words searched; the files found by meaning are the nearest to them."},
		{"compressor bearing -alarm", []string{"kb"}, false, "No file matches the words searched; the files found by meaning are the nearest to them and may hold some of them."},
		{"pump seal leakage rate", []string{"kb"}, true, "In My library no file was found with all the words searched; its files found by meaning are the nearest to them and may hold some of them."},
		{"lubrication", []string{"kb", "labq"}, true, "In My library and Lab quotes no file was found with the word searched; their files found by meaning are the nearest to it."},
		{"軸封", []string{"kb"}, false, ""},
		{"漏れ", []string{"kb"}, false, ""},
		{"ซีล", []string{"kb"}, false, ""},
		{"축봉", []string{"kb"}, false, ""},
		{"pump 軸封", []string{"kb"}, false, ""},
		{"pump -軸封", []string{"kb"}, false, ""},
		{"ລະບົບ", []string{"kb"}, false, ""},
		{"Müller pompe", []string{"kb"}, false, "No file was found with all the words searched; the files found by meaning are the nearest to them and may hold some of them."},
		{"lubrication", []string{"field"}, true, ""},
		{"lubrication", []string{"other"}, true, ""},
		{"lubrication", nil, false, ""},
	} {
		libs := one
		if c.several {
			libs = all
		}
		if got := MeaningNote(hits, c.no, libs, WordsOf(c.q, nil)); got != c.want {
			t.Errorf("%q %v %v: %q, want %q", c.q, c.no, c.several, got, c.want)
		}
	}
	if !WordsOf("lubrication", nil).One() || !WordsOf(`"lubrication schedule"`, nil).One() || WordsOf("pump seal", nil).One() || WordsOf("pump -seal", nil).One() || WordsOf("pump OR seal", nil).One() {
		t.Error("One")
	}
	if got := andList([]string{"a", "b", "c"}); got != "a, b and c" {
		t.Errorf("andList: %q", got)
	}
}

// The Search page gives the meaning line for one word or one phrase only,
// and the number line always.
func TestPageNotes(t *testing.T) {
	h := ScopedHit{Library: HitLibrary{ID: "kb", Label: "My library"}}
	h.Mode, h.Kinds = "vector", []string{"vector"}
	hits, no := []ScopedHit{h}, []string{"kb"}
	for q, want := range map[string][]string{
		"lubrication":            {"No file was found with the word searched; the files found by meaning are the nearest to it."},
		`"lubrication schedule"`: {"No file was found with the phrase searched; the files found by meaning are the nearest to it."},
		"why did the seal leak":  nil,
		"pump OR valve":          nil,
		"軸封":                     nil,
		"lubrication -40":        {`Files holding "40" were left out, as -40 leaves a word out. To search for it, write "-40" in quotes.`},
	} {
		if got := PageNotes(hits, no, nil, q, nil, nil); !slices.Equal(got, want) {
			t.Errorf("%q: %q", q, got)
		}
	}
	if got := PageNotes(hits, no, nil, "", &gufi.RefineSpec{Text: "lubrication"}, nil); len(got) != 1 {
		t.Errorf("refined: %q", got)
	}
}

// The meaning line names each library by the name people see, from the
// libraries searched: search_kb's hits of the main library carry its id
// alone ("kb"), and the line said "In kb, Flat files and Lab files".
func TestTheMeaningLineNamesTheMainLibraryByItsName(t *testing.T) {
	hit := func(id, label string) ScopedHit {
		h := ScopedHit{Library: HitLibrary{ID: id, Label: label}}
		h.Mode, h.Kinds = "vector", []string{"vector"}
		return h
	}
	hits := []ScopedHit{hit("kb", ""), hit("flat", "Flat files"), hit("lab", "Lab files")}
	libs := []libraries.Library{{ID: "kb", Label: "My library", Primary: true}, {ID: "flat", Label: "Flat files"}, {ID: "lab", Label: "Lab files"}}
	want := "In My library, Flat files and Lab files no file was found with all the words searched; their files found by meaning are the nearest to them and may hold some of them."
	if got := MeaningNote(hits, []string{"kb", "flat", "lab"}, libs, WordsOf("pump seal leakage", nil)); got != want {
		t.Errorf("%q", got)
	}
	want = "In My library no file was found with all the words searched; its files found by meaning are the nearest to them and may hold some of them."
	if got := MeaningNote(hits, []string{"kb"}, libs, WordsOf("pump seal leakage", nil)); got != want {
		t.Errorf("%q", got)
	}
}
