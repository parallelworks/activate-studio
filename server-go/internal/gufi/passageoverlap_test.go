package gufi

import (
	"reflect"
	"testing"
)

// A file's passages count once where they show the same text: one within
// another, a seam that neighbouring chunks share, a words snippet's
// fragment; two paragraphs that share a sentence are two.
func TestDistinctPassages(t *testing.T) {
	shared := "The volunteers counted every set of prints twice."
	a := "On day 6 a lynx left tracks in fresh snow near spruce flats. " + shared + " Snow depth was forty …"
	b := "On day 17 a lynx was seen with two young near beaver pond. " + shared + " Snow depth was forty …"
	seamEnd := "near the frozen creek during the second week of the winter survey."
	c := "Field notes record three lynx sightings " + seamEnd
	d := seamEnd + " The survey ended early."
	words := "… a lynx left [tracks] in fresh snow near spruce flats. The volunteers …"
	rows := []WalkRow{{R: 1, Snippet: a}, {R: 2, Snippet: b}, {R: 3, Snippet: c}, {R: 4, Snippet: d}, {R: 5, Snippet: "  " + b + " "}, {R: 6, Snippet: "Snow depth was forty"}}
	got := distinctPassages(words, rows)
	want := []string{words, b, c}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("passages:\n%q\nwant\n%q", got, want)
	}
}
