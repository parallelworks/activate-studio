package refine

import "testing"

func TestValidateText(t *testing.T) {
	if ValidateText("pump house") != nil || ValidateText("  ") != nil {
		t.Error("a plain search is refused")
	}
	if err := ValidateText(`"open`); err == nil || err.Error() != `The text search cannot be read (a quotation mark is not closed). Put a word with punctuation in double quotes, such as "covid-19", and write AND, OR and NOT in capitals between words.` {
		t.Errorf("%v", err)
	}
}
