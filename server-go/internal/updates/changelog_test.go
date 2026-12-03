package updates

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseNotesPullRequestLists(t *testing.T) {
	got := ParseNotes("### Fixes (#1064, #1066,#1070 , #1084)\n\nFour fixes.\n\n### Other ( #660 )\n\nBumps.\n\n### Not a list (#1 #2)\n\nText.\n")
	if len(got) != 2 {
		t.Fatalf("%d entries: %+v", len(got), got)
	}
	if got[0].Title != "Fixes" || *got[0].PR != 1064 || !reflect.DeepEqual(got[0].PRs, []int{1064, 1066, 1070, 1084}) || got[0].Body != "Four fixes." {
		t.Fatalf("a list: %+v", got[0])
	}
	if got[1].Title != "Other" || !reflect.DeepEqual(got[1].PRs, []int{660}) || !strings.Contains(got[1].Body, "### Not a list (#1 #2)") {
		t.Fatalf("one number in spaces, then a heading that is not a list: %+v", got[1])
	}
	if hand := ParseNotes("## Changes\n\n- Faster search.\n"); len(hand) != 1 || hand[0].PR != nil || hand[0].PRs == nil || len(hand[0].PRs) != 0 {
		t.Fatalf("notes written by hand: %+v", hand)
	}
}

// The v1.219 and v1.220 sections of this repository's change log have
// headings that list pull requests.
func TestChangelogPullRequestListsInThisRepository(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		title string
		prs   []int
	}
	want := map[string][]entry{
		"v1.220": {
			{"Libraries converted before v1.219 are written in GUFI's format alone at start", []int{1090}},
			{"A large index on another system keeps its text while it is counted", []int{1091}},
			{"index-extract writes GUFI's common external database format by default", []int{1092}},
			{"Other", []int{660, 1056, 1088, 1089}},
		},
		"v1.219": {
			{"Indexes in GUFI's format alone are read from their external databases alone", []int{1085}},
			{"A library converted on this computer keeps its text and vectors in GUFI's external databases alone", []int{1086}},
			{"Anthropic API endpoints", []int{1065}},
			{"Meaning on whole files, and smaller vector tables and embed cache", []int{1071}},
			{"Faster syncs, embedding and search", []int{1072, 1073, 1074, 1075, 1076, 1079, 1080}},
			{"Fixes", []int{1064, 1066, 1070, 1084}},
			{"Other", []int{1067, 1068, 1083}},
		},
	}
	seen := 0
	for _, v := range ParseChangelog(string(b)) {
		w, ok := want[v.Version]
		if !ok {
			continue
		}
		seen++
		var got []entry
		for _, e := range v.Entries {
			got = append(got, entry{e.Title, e.PRs})
			if e.PR == nil || *e.PR != e.PRs[0] {
				t.Errorf("%s %q: pr %v, prs %v", v.Version, e.Title, e.PR, e.PRs)
			}
			if strings.Contains(e.Body, "\n### ") || strings.HasPrefix(e.Body, "### ") {
				t.Errorf("%s %q holds a heading in its body", v.Version, e.Title)
			}
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s: %+v", v.Version, got)
		}
	}
	if seen != 2 {
		t.Fatalf("found %d of v1.219 and v1.220", seen)
	}
}
