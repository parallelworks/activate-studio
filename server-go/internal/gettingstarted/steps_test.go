package gettingstarted

import (
	"strings"
	"testing"
)

// states is a checklist's steps as id=state[:why], in order.
func states(c Checklist) string {
	var out []string
	for _, s := range c.Steps {
		x := s.ID + "=" + s.State
		if s.Optional {
			x += "(optional)"
		}
		if s.Why != "" {
			x += ":" + s.Why
		}
		out = append(out, x)
	}
	return strings.Join(out, " ")
}

// A person signed in to a Studio several people use, who may sign in with
// ACTIVATE, connected to a platform: what each step is found done from.
func signedIn() Facts { return Facts{SignedIn: true, PersonalOffered: true, Platform: true} }

func TestEachStepIsDoneFromWhatTheStudioKeeps(t *testing.T) {
	cases := []struct {
		name string
		f    func(*Facts)
		want string
	}{
		{"nothing yet", func(f *Facts) {},
			"signin=todo data=todo index=todo:" + WhySignInFirst + " pwcode=todo:" + WhySignInFirst},
		{"signed in with ACTIVATE", func(f *Facts) { f.Activate = true },
			"signin=done data=todo index=todo pwcode=todo"},
		{"a file uploaded", func(f *Facts) { f.Activate, f.AddedFile = true, "2026-12-01T10:00:00Z" },
			"signin=done data=done index=todo pwcode=todo"},
		{"a transfer into a library", func(f *Facts) { f.Activate, f.TransferredIn = true, true },
			"signin=done data=done index=todo pwcode=todo"},
		{"files in My library", func(f *Facts) { f.Activate, f.SpaceFiles = true, true },
			"signin=done data=done index=todo pwcode=todo"},
		// The main library's files are everyone's, not this person's doing.
		{"the main library has files", func(f *Facts) { f.Activate, f.MainFiles = true, true },
			"signin=done data=todo index=todo pwcode=todo"},
		{"a library added", func(f *Facts) { f.Activate, f.Libraries = true, 1 },
			"signin=done data=todo index=done pwcode=todo"},
		{"a piko chat", func(f *Facts) { f.Activate, f.PWCodeChats = true, 2 },
			"signin=done data=todo index=todo pwcode=done"},
		{"the Studio's own account acts for everyone", func(f *Facts) { f.PersonalOffered = false },
			"signin=done data=todo index=todo pwcode=todo"},
		{"no platform", func(f *Facts) { f.Activate, f.Platform = true, false },
			"signin=done data=todo index=unavailable:" + WhyNoPlatform + " pwcode=unavailable:" + WhyNoPWCode},
		{"piko turned off", func(f *Facts) { f.Activate, f.PWCodeOff = true, true },
			"signin=done data=todo index=todo pwcode=unavailable:" + WhyPWCodeOff},
		// Done stays done whatever has changed since.
		{"done before the platform went", func(f *Facts) { f.Activate, f.Platform, f.Libraries, f.PWCodeChats = true, false, 1, 1 },
			"signin=done data=todo index=done pwcode=done"},
		{"signed out", func(f *Facts) { *f = Facts{Platform: true, AddedFile: "x", Libraries: 3} },
			"signin=todo data=todo:" + WhyNotSignedIn + " index=todo:" + WhyNotSignedIn + " pwcode=todo:" + WhyNotSignedIn},
	}
	for _, c := range cases {
		f := signedIn()
		c.f(&f)
		if got := states(Decide(f)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// On a Studio of one, signing in with ACTIVATE is optional; the main
// library's files are the person's own; any library beside it counts;
// and with no ACTIVATE, adding a library still applies (a folder on the
// computer) while pw code does not.
func TestAStudioOfOne(t *testing.T) {
	cases := []struct {
		name string
		f    Facts
		want string
		done bool
	}{
		{"new, no ACTIVATE", Facts{Single: true},
			"signin=todo(optional) data=todo index=todo pwcode=unavailable:" + WhyNoPWCode, false},
		{"files and a library, no ACTIVATE", Facts{Single: true, MainFiles: true, Libraries: 1},
			"signin=todo(optional) data=done index=done pwcode=unavailable:" + WhyNoPWCode, true},
		{"with ACTIVATE", Facts{Single: true, Platform: true, Activate: true, MainFiles: true},
			"signin=done(optional) data=done index=todo pwcode=todo", false},
		{"all of it", Facts{Single: true, Platform: true, Activate: true, MainFiles: true, Libraries: 2, PWCodeChats: 1},
			"signin=done(optional) data=done index=done pwcode=done", true},
		// The Studio offers to install piko or give it a model: Use piko is
		// a step to do, and the checklist is not finished without it.
		{"piko offered, no ACTIVATE", Facts{Single: true, MainFiles: true, Libraries: 1, PikoOffered: true},
			"signin=todo(optional) data=done index=done pwcode=todo", false},
		// piko installed and answering with the Studio's endpoint, no
		// ACTIVATE: a chat with it is the step to do.
		{"piko on the endpoint, no ACTIVATE", Facts{Single: true, MainFiles: true, Libraries: 1, PikoReady: true},
			"signin=todo(optional) data=done index=done pwcode=todo", false},
		{"piko offered, turned off for chats", Facts{Single: true, PikoOffered: true, PWCodeOff: true},
			"signin=todo(optional) data=todo index=todo pwcode=unavailable:" + WhyPWCodeOff, false},
	}
	for _, c := range cases {
		got := Decide(c.f)
		if s := states(got); s != c.want || got.Finished != c.done || !got.Single {
			t.Errorf("%s:\n got %s finished=%v\nwant %s finished=%v", c.name, s, got.Finished, c.want, c.done)
		}
	}
}

// The checklist is finished when every step that counts is done or cannot
// apply here, never while one waits.
func TestFinished(t *testing.T) {
	f := signedIn()
	f.Activate, f.AddedFile, f.Libraries = true, "x", 1
	if Decide(f).Finished {
		t.Fatal("finished with piko still to do")
	}
	f.PWCodeOff = true
	if !Decide(f).Finished {
		t.Fatal("not finished though piko cannot apply here")
	}
	f.PWCodeOff, f.PWCodeChats = false, 1
	if !Decide(f).Finished {
		t.Fatal("not finished with every step done")
	}
}
