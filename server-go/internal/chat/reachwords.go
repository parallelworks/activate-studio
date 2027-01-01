package chat

import (
	"errors"

	"github.com/parallelworks/activate-studio/server-go/internal/libapi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// reachSaid is why lib could not be reached, in the words search_kb and the
// library's card have for it (libraries.FailureReason), where said is ssh
// refusing the sign-in to lib's computer or not reaching it: the computer,
// and what the person can do. ok is false for every other failure, and for
// a library on this computer.
func reachSaid(lib libraries.Library, said string) (string, bool) {
	if lib.Site == "" || !remote.UnreachedText(said) {
		return "", false
	}
	return libraries.FailureReason(lib, errors.New(said)), true
}

// originalReachSaid is reachSaid for an original that could not be opened
// on lib's own computer.
func originalReachSaid(lib libraries.Library, ou *libapi.OriginalUnreachable) (string, bool) {
	if ou == nil {
		return "", false
	}
	for _, a := range ou.Attempts {
		if a.Where == lib.Site && !a.Missing {
			if why, ok := reachSaid(lib, a.Error); ok {
				return why, true
			}
		}
	}
	return "", false
}
