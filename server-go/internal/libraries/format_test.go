package libraries

import "testing"

func TestReadsEntriesOnlyWhenEveryFormatHasIsrolledup(t *testing.T) {
	lib := func(f string) Library {
		if f == "" {
			return Library{}
		}
		return Library{Format: &FormatRecord{Format: f}}
	}
	for _, c := range []struct {
		formats []string
		want    bool
	}{
		{[]string{FormatCurrent}, true},
		{[]string{FormatCurrent, FormatEarlier}, true},
		{[]string{FormatCurrent, FormatOlder}, false},
		{[]string{FormatCurrent, ""}, false},
		{nil, false},
	} {
		var ls []Library
		for _, f := range c.formats {
			ls = append(ls, lib(f))
		}
		if got := ReadsEntries(ls); got != c.want {
			t.Errorf("%v: got %v, want %v", c.formats, got, c.want)
		}
	}
}
