package chat

import "testing"

// A library's name reads as part of the sentence, and the refusal says
// where the chat can start instead.
func TestCannotOpenFolderWords(t *testing.T) {
	for _, c := range []struct{ label, want string }{
		{"Shared library", "Your account on cluster-a cannot open the folder of the Shared library. Start the chat in My library, or in a folder you can open."},
		{"My library", "Your account on cluster-a cannot open the folder of My library. Start the chat in a folder you can open."},
		{"Runs", "Your account on cluster-a cannot open the folder of Runs. Start the chat in My library, or in a folder you can open."},
	} {
		if got := cannotOpenFolder("cluster-a", c.label); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.label, got, c.want)
		}
	}
	if got := libInSentence("My library"); got != "My library" {
		t.Errorf("My library: got %q", got)
	}
}
