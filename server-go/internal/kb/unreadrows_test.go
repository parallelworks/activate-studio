package kb

import "testing"

func TestWhatIsSaidOfLabelsNotAllRead(t *testing.T) {
	for want, u := range map[string]unreadRows{
		"": {},
		"the labels of a part of its index could not be read, so a labeled file there may be missing":                            {failed: true},
		"the labels of a folder of its index could not be read, such as shut, so a labeled file there may be missing":            {folders: []string{"shut"}},
		"the labels of 2 folders of its index could not be read, such as its top folder, so a labeled file there may be missing": {folders: []string{"", "shut"}},
		"the labels of at least 2 folders of its index could not be read, such as a, so a labeled file there may be missing":     {cut: true, folders: []string{"a", "b"}},
		"the labels of at least one folder of its index could not be read, such as a, so a labeled file there may be missing":    {cut: true, folders: []string{"a"}},
	} {
		if got := u.said(); got != want {
			t.Errorf("%+v: %q, want %q", u, got, want)
		}
	}
}
