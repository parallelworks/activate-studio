package harness

import (
	"reflect"
	"testing"
)

// Changed is what a turn made: the files that were not there before it, and
// those it wrote again.
func TestChanged(t *testing.T) {
	before := []File{{Path: "a.csv", Version: "1"}, {Path: "b.py", Version: "1"}, {Path: "gone.txt", Version: "1"}}
	after := []File{{Path: "a.csv", Version: "2"}, {Path: "b.py", Version: "1"}, {Path: "out/c.png", Version: "1"}}
	var got []string
	for _, f := range Changed(before, after) {
		got = append(got, f.Path)
	}
	if want := []string{"a.csv", "out/c.png"}; !reflect.DeepEqual(got, want) {
		t.Errorf("changed %v, want %v", got, want)
	}
	if c := Changed(after, after); len(c) != 0 {
		t.Errorf("nothing changed, and %v did", c)
	}
}
