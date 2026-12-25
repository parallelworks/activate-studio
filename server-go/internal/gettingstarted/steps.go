// Package gettingstarted is each person's getting-started checklist: four
// steps (sign in with ACTIVATE, move your data, add an index, use pw code),
// each found done from what the Studio already keeps about the person,
// never ticked by hand. GET /api/me/getting-started answers it for the
// viewer (docs/HELP.md, Getting started).
package gettingstarted

// The steps, in the order the checklist shows them.
const (
	StepSignIn = "signin"
	StepData   = "data"
	StepIndex  = "index"
	StepPWCode = "pwcode"
)

// A step's state.
const (
	Done        = "done"
	Todo        = "todo"
	Unavailable = "unavailable"
)

// Facts is what the Studio keeps about one person that the steps are read
// from.
type Facts struct {
	// Single: a Studio of one, nobody signs in.
	Single bool
	// SignedIn: a person signed in to this Studio (with sign-in on).
	SignedIn bool
	// PersonalOffered: each person may sign in with ACTIVATE here, as the
	// Studio's posture allows (not DISABLE_PERSONAL_KEYS).
	PersonalOffered bool
	// Activate: the Studio holds an ACTIVATE credential for the person,
	// their own sign-in or a key they gave; with no sign-in, the
	// Studio's own (the pw CLI's sign-in or the deployment key).
	Activate bool
	// Platform: this Studio reaches ACTIVATE at all, for this person.
	Platform bool
	// PWCodeOff: the Studio is set to answer chats itself (chatEngine
	// "studio"), so it starts no pw code chat.
	PWCodeOff bool
	// PikoOffered: the Studio offers to install piko or give it a model
	// (internal/pikoinstall), so Use piko is a step to do.
	PikoOffered bool
	// PikoReady: piko answers here without ACTIVATE (an endpoint of its
	// list), so Use piko is a chat to have.
	PikoReady bool
	// PikoTurnedOff: an administrator turned piko's offer off here
	// (STUDIO_PIKO_OFFER=off or STUDIO_PIKO_SETUP=off), so without
	// ACTIVATE the reason is that, not ACTIVATE.
	PikoTurnedOff bool
	// AddedFile is when the person first put a file into a library by
	// upload, URL or copy, "" for never.
	AddedFile string
	// TransferredIn: a transfer of theirs finished into a library.
	TransferredIn bool
	// SpaceFiles: their own space (My library) holds files, as its last
	// build counted them.
	SpaceFiles bool
	// MainFiles: on a Studio of one, the main library (My library there)
	// has a file.
	MainFiles bool
	// Libraries is how many libraries they added: on a cluster or host,
	// a folder shared with them, a bucket; with no sign-in, any library
	// besides the main one.
	Libraries int
	// PWCodeChats is how many of their chats have a pw code session.
	PWCodeChats int
}

// Step is one step as the checklist shows it.
type Step struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Why is the reason a step is unavailable, or what it waits for.
	Why string `json:"why,omitempty"`
	// Optional: the checklist is finished without it (signing in with
	// ACTIVATE on a Studio of one).
	Optional bool `json:"optional,omitempty"`
	// At is when it was done, where the Studio keeps that.
	At string `json:"at,omitempty"`
}

// Checklist is the viewer's checklist.
type Checklist struct {
	// Single: a Studio of one, which shows the short form.
	Single bool   `json:"single"`
	Steps  []Step `json:"steps"`
	// Finished: every step that counts is done or unavailable.
	Finished bool `json:"finished"`
}

// Reasons a step cannot apply here.
const (
	WhyNoPlatform  = "This Studio is not connected to ACTIVATE, so it has no clusters or buckets to add."
	WhyNoPWCode    = "piko runs under ACTIVATE, and this Studio is not connected to it."
	WhyPWCodeOff   = "This Studio answers chats itself; piko is turned off in its settings."
	WhyPikoOff     = "This Studio does not offer piko."
	WhyNotSignedIn = "Sign in to this Studio first."
	WhySignInFirst = "Sign in with ACTIVATE first (step 1)."
)

// Decide reads the steps from f.
func Decide(f Facts) Checklist {
	state := func(done bool) string {
		if done {
			return Done
		}
		return Todo
	}
	signIn := Step{ID: StepSignIn}
	switch {
	case f.Single:
		// Optional on a computer of one's own: it adds pw code, clusters
		// and buckets, and the rest of the Studio works without it.
		signIn.State, signIn.Optional = state(f.Activate), true
	case !f.SignedIn:
		signIn.State = Todo
	case !f.PersonalOffered:
		// The Studio's own account acts for everyone; a session with the
		// Studio is the whole sign-in.
		signIn.State = Done
	default:
		signIn.State = state(f.Activate)
	}

	data := Step{ID: StepData, State: state(f.AddedFile != "" || f.TransferredIn || f.SpaceFiles || (f.Single && f.MainFiles)), At: f.AddedFile}

	index := Step{ID: StepIndex, State: state(f.Libraries > 0)}
	// On a computer of one's own a folder there is a library, so there is
	// always something to add.
	if index.State == Todo && !f.Single && !f.Platform {
		index.State, index.Why = Unavailable, WhyNoPlatform
	}

	pw := Step{ID: StepPWCode, State: state(f.PWCodeChats > 0)}
	if pw.State == Todo {
		switch {
		case f.PWCodeOff:
			pw.State, pw.Why = Unavailable, WhyPWCodeOff
		case f.PikoOffered, f.PikoReady:
			// The Studio installs piko or gives it a model, or piko answers
			// with an endpoint: a step to do.
		case !f.Platform && f.Single && f.PikoTurnedOff:
			// piko could answer with an endpoint here, were it offered: the
			// reason is the offer turned off, not ACTIVATE.
			pw.State, pw.Why = Unavailable, WhyPikoOff
		case !f.Platform && (f.Single || f.SignedIn):
			// Signed out on a sign-in Studio, the platform is not asked yet.
			pw.State, pw.Why = Unavailable, WhyNoPWCode
		}
	}

	// Where each person signs in with ACTIVATE, their clusters, buckets
	// and pw code come with that sign-in: still to do, and said so.
	if !f.Single && f.SignedIn && f.PersonalOffered && !f.Activate {
		for _, s := range []*Step{&index, &pw} {
			if s.State == Todo {
				s.Why = WhySignInFirst
			}
		}
	}

	c := Checklist{Single: f.Single, Steps: []Step{signIn, data, index, pw}, Finished: true}
	if !f.Single && !f.SignedIn {
		// Nothing of a person signed out counts as theirs.
		for i := range c.Steps {
			c.Steps[i] = Step{ID: c.Steps[i].ID, State: Todo}
		}
		c.Steps[1].Why, c.Steps[2].Why, c.Steps[3].Why = WhyNotSignedIn, WhyNotSignedIn, WhyNotSignedIn
	}
	for _, s := range c.Steps {
		if s.State == Todo && !s.Optional {
			c.Finished = false
		}
	}
	return c
}
