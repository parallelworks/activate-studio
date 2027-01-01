package libapi

import (
	"errors"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A copy library's card reads what its location was told from a plan's
// error, without what a saved location's plan says to do after it: the
// card says what to do for a copy, Update now.
func TestACopyCardReadsWhatItsSavedLocationWasToldAlone(t *testing.T) {
	err := errors.New("Far cannot be reached: ada@far.example.com: Permission denied (publickey). The account there did not take a key from this computer. Add this computer's public key (such as ~/.ssh/id_ed25519.pub) to ~/.ssh/authorized_keys there, or name a key it takes with -i in the location's ssh options, and run ssh ada@far.example.com in a terminal to see why. Then start the transfer again, or press Test on the location in Settings, Transfers.")
	said := copyError(&libraries.CopyOf{Location: "saved:far", Label: "Far", Every: 15}, err)
	if want := "Far refused the sign-in (ada@far.example.com: Permission denied (publickey)). The timed look tries it again at most once an hour; press Update now once the sign-in is put right."; said != want {
		t.Errorf("the card says %q", said)
	}
	// Set to look only when asked, it has no timed look.
	said = copyError(&libraries.CopyOf{Location: "saved:far", Label: "Far", Every: 0}, err)
	if want := "Far refused the sign-in (ada@far.example.com: Permission denied (publickey)). Press Update now once the sign-in is put right."; said != want {
		t.Errorf("the card of one that looks only when asked says %q", said)
	}
}
