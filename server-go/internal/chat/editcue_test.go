package chat

import "testing"

// Asking for a table file, such as a CSV or a spreadsheet, brings the
// editing tools into the reply, so the model need not call more_tools
// before it writes one.
func TestEditingCueTakesATableFile(t *testing.T) {
	for _, q := range []string{
		"find the top five files on this topic and the top 5 phrases in each file, and put them in a CSV",
		"make a spreadsheet of the pump tests",
		"list them as a table file",
		"export the results to xlsx",
		"put these in a .tsv",
	} {
		if !initialToolGroups(q, nil)["editing"] {
			t.Errorf("%q does not bring the editing tools", q)
		}
	}
	for _, q := range []string{"what is in the report", "which files talk about seals"} {
		if initialToolGroups(q, nil)["editing"] {
			t.Errorf("%q brings the editing tools", q)
		}
	}
}
