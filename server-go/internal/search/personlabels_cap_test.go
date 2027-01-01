package search

import (
	"encoding/hex"
	"strings"
	"testing"
)

// A label walk past personLabelRowsMax rows is not read: the sentence
// that the labels could not be read, never a part of them.
func TestALabelWalkPastItsCapIsNotRead(t *testing.T) {
	row := func(name string) string {
		return strings.Join([]string{"f", hex.EncodeToString([]byte("/ix/top/a")), hex.EncodeToString([]byte(name)), hex.EncodeToString([]byte("red"))}, "\x1e")
	}
	out := row("one.md") + "\n" + row("two.md") + "\n" + row("three.md") + "\n"
	m, err := parsePersonLabels(out, "/ix/top", 3)
	if err != nil || len(m.Files()) != 3 {
		t.Fatalf("within the cap: %v %v", m, err)
	}
	m, err = parsePersonLabels(out, "/ix/top", 2)
	if err == nil || m != nil || !strings.Contains(err.Error(), "could not be read as you") {
		t.Errorf("past the cap: %v %v", m, err)
	}
}
