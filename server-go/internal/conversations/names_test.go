package conversations

import (
	"encoding/json"
	"testing"
)

func TestADefaultTitleIsTheStartOfTheFirstMessage(t *testing.T) {
	long := "Find the **newest** spreadsheet in `data/` and say what changed since last week's run"
	for title, want := range map[string]bool{
		"": true, "Untitled session": true, "piko in solver": true, "pw code in solver": true,
		"Find the newest spreadsheet in data/ and say...": true,
		"Find the newest spreadsheet":                     true,
		"Spreadsheet review":                              false,
		"newest spreadsheet":                              false,
	} {
		if got := IsDefaultTitle(title, long); got != want {
			t.Errorf("%q: %v", title, got)
		}
	}
	if IsDefaultTitle("Budget", "") {
		t.Error("a title with no message is a chosen one")
	}
}

// A chat from before pw code was named piko says so on its replies; it is
// read as piko's, and by the name it has now.
func TestAReplyFromBeforeTheRenameIsPikos(t *testing.T) {
	for model, want := range map[string]bool{"piko": true, "piko · m1": true, "pw code": true, "pw code · m1": true, "piko-mini": false, "gpt · piko": false, "": false} {
		if got := PikoReply(model); got != want {
			t.Errorf("%q: %v", model, got)
		}
	}
	for stored, want := range map[string]string{"pw code": "piko", "pw code · m1": "piko · m1", "piko · m1": "piko · m1", "pw codex": "pw codex"} {
		var m Message
		if err := json.Unmarshal([]byte(`{"id":"a1","role":"assistant","content":"hi","model":`+jsonString(stored)+`}`), &m); err != nil || m.Model == nil || *m.Model != want {
			t.Errorf("%q read as %v %v", stored, m.Model, err)
		}
	}
}

func TestANameIsOneLineAndCut(t *testing.T) {
	if got := oneName("  two\n lines "); got != "two lines" {
		t.Errorf("%q", got)
	}
	long := ""
	for range 200 {
		long += "é"
	}
	if got := []rune(oneName(long)); len(got) != maxName || got[maxName-1] != '…' {
		t.Errorf("%d", len(got))
	}
}
