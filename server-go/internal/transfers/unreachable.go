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
// account's key, ssh in a terminal to see why, and what tries it again (an
// Again, or Test in Settings, Transfers, both made by a press). Each begins
// with words of its own, so what the location was told can be read back
// before it (SaidOfUnreached).
const (
	keyTodo  = "The account there did not take a key from this computer."
	onceUp   = " once it answers"
	testTodo = ", or press Test on the location in Settings, Transfers."
)

// Again is what a person does again once a saved location can be reached:
// what they were doing as it could not.
type Again string

const (
	AgainPlan   Again = "make the plan again"      // nothing was started yet
	AgainStart  Again = "start the transfer again" // a plan was being started
	AgainAdd    Again = "add the library again"    // a copy library being added
	AgainUpdate Again = "press Update now"         // a copy library's own look
	AgainTry    Again = "press Try again"          // the location's pane
)

// begins is a as a sentence begins.
func (a Again) begins() string { return strings.ToUpper(string(a[:1])) + string(a[1:]) }

// CannotReach is the error of a plan, a run or a copy library begun from
// l, called called, where l cannot be reached: its name, what it was told,
// and, for a saved location, what the person can do, and then again.
func CannotReach(l Location, called string, again Again) error {
	why := strings.TrimSpace(l.Why)
	msg := called + unreached + why
	if todo := savedTodo(l, again); todo != "" {
		if !strings.HasSuffix(why, ".") {
			msg += "."
		}
		msg += " " + todo
	}
	return apierr.New(502, "%s", msg)
}

// savedTodo is what to do about a saved location that cannot be reached,
// "" for another kind of location or another failure.
func savedTodo(l Location, again Again) string {
	if l.Kind != KindSaved || l.site == "" {
		return ""
	}
	// The pane ends with its own Try again.
	end := testTodo
	if again == AgainTry {
		end = "."
	}
	switch {
	case remote.SignInText(l.Why):
		return keyTodo + " Add this computer's public key (such as ~/.ssh/id_ed25519.pub) to ~/.ssh/authorized_keys there, or name a key it takes with -i in the location's ssh options, and run " + strings.Join(remote.ShellFor(l.site), " ") + " in a terminal to see why. Then " + string(again) + end
	case l.quiet || remote.UnreachedText(l.Why):
		return again.begins() + onceUp + end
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
	todos := []string{keyTodo}
	for _, a := range []Again{AgainPlan, AgainStart, AgainAdd, AgainUpdate, AgainTry} {
		todos = append(todos, a.begins()+onceUp)
	}
	for _, todo := range todos {
		if i := strings.Index(msg, " "+todo); i >= 0 {
			msg = msg[:i]
		}
	}
	return msg
}
