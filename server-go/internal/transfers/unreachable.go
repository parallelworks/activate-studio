package transfers

import (
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// unreached is what a plan says of a location it cannot reach: its name
// and what it was told.
const unreached = " cannot be reached: "

// What a saved location that cannot be reached says to do. A library has
// its Check; a saved location has none, so it says what works there: the
// account's key, ssh in a terminal to see why, and what tries it again (a
// transfer started again, or Test in Settings, Transfers, both made by a
// press). Each begins with words of its own, so what the location was told
// can be read back before it (SaidOfUnreached).
const (
	keyTodo   = "The account there did not take a key from this computer."
	upTodo    = "Start the transfer again once it answers"
	againTodo = "start the transfer again, or press Test on the location in Settings, Transfers."
)

// CannotReach is the error of a plan, a run or a copy library begun from
// l, called called, where l cannot be reached: its name, what it was told,
// and, for a saved location, what the person can do.
func CannotReach(l Location, called string) error {
	why := strings.TrimSpace(l.Why)
	msg := called + unreached + why
	if todo := savedTodo(l); todo != "" {
		if !strings.HasSuffix(why, ".") {
			msg += "."
		}
		msg += " " + todo
	}
	return apierr.New(502, "%s", msg)
}

// savedTodo is what to do about a saved location that cannot be reached,
// "" for another kind of location or another failure.
func savedTodo(l Location) string {
	if l.Kind != KindSaved || l.site == "" {
		return ""
	}
	switch {
	case remote.SignInText(l.Why):
		return keyTodo + " Add this computer's public key (such as ~/.ssh/id_ed25519.pub) to ~/.ssh/authorized_keys there, or name a key it takes with -i in the location's ssh options, and run " + strings.Join(remote.ShellFor(l.site), " ") + " in a terminal to see why. Then " + againTodo
	case remote.UnreachedText(l.Why):
		return upTodo + ", or press Test on the location in Settings, Transfers."
	}
	return ""
}

// SaidOfUnreached is what a location was told, from a plan's error that
// it cannot be reached (CannotReach): without its name before and what to
// do after. Another message comes back as it is.
func SaidOfUnreached(msg string) string {
	if i := strings.LastIndex(msg, unreached); i >= 0 {
		msg = msg[i+len(unreached):]
	}
	for _, todo := range []string{keyTodo, upTodo} {
		if i := strings.Index(msg, " "+todo); i >= 0 {
			msg = msg[:i]
		}
	}
	return msg
}
