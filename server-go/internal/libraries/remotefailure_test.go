package libraries

import (
	"errors"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// What a search says of a library it could not read: of a library on
// another computer, what that computer or its ssh refused, with the host;
// of a library here, this computer's permissions as before.
func TestFailureReasonOfALibraryOnAnotherComputer(t *testing.T) {
	// As the registry gives it: Site is where ssh goes, SSHSite what was typed.
	ssh := Library{ID: "u-lab", Label: "Lab index", Site: "me@192.0.2.7", SSHSite: "ssh://me@lab-index", SourceRoot: "/data/src"}
	pw := Library{ID: "u-proj", Label: "proj", Site: "pw://jdoe/cluster-a"}
	for _, c := range []struct {
		l    Library
		err  string
		want string
	}{
		{ssh, "me@lab-index: Permission denied (publickey,gssapi-keyex,gssapi-with-mic).",
			"me@lab-index refused the sign-in over ssh: press Check on Lab index's card in Settings, Indexing, Libraries, or run ssh me@lab-index in a terminal to see why"},
		{ssh, "me@lab-index: Received disconnect from 192.0.2.7 port 22:2: Too many authentication failures",
			"me@lab-index refused the sign-in over ssh: press Check on Lab index's card in Settings, Indexing, Libraries, or run ssh me@lab-index in a terminal to see why"},
		{ssh, `gufi_query on me@lab-index failed: Error: Could not open directory "/data/idx/src/shut": Permission denied (13)`,
			"the account on me@lab-index may not open /data/idx/src/shut"},
		{ssh, "gufi_query on me@lab-index failed: Permission denied", "the account on me@lab-index may not read its index"},
		{ssh, "me@lab-index: ssh: connect to host lab-index port 22: Connection timed out",
			"not reachable over ssh: me@lab-index: ssh: connect to host lab-index port 22: Connection timed out"},
		{pw, "cluster-a: Permission denied (publickey).",
			"cluster-a refused the sign-in over ssh: press Check on proj's card in Settings, Indexing, Libraries, or run pw ssh pw://jdoe/cluster-a in a terminal to see why"},
		{Library{ID: "here", Label: "Here", SourceRoot: "/srv/notes"}, "open /srv/notes: permission denied", DeniedReason("/srv/notes")},
		// Refused before it was sent: whole, whatever the name's length.
		{ssh, QueryTooLong + "me@index-node-00042.storage-cluster.research-lab.example.org. A label on very many single files makes it so: label their folder instead.",
			"the query is too long to run on me@index-node-00042.storage-cluster.research-lab.example.org. A label on very many single files makes it so: label their folder instead"},
		// A name ending in s takes the apostrophe alone.
		{Library{ID: "u-q", Label: "Field notes", Site: "me@192.0.2.7", SSHSite: "ssh://me@lab-index"}, "me@lab-index: Permission denied (publickey).",
			"me@lab-index refused the sign-in over ssh: press Check on Field notes' card in Settings, Indexing, Libraries, or run ssh me@lab-index in a terminal to see why"},
	} {
		got := FailureReason(c.l, errors.New(c.err))
		if got != c.want {
			t.Errorf("%s %q:\n got %q\nwant %q", c.l.ID, c.err, got, c.want)
		}
		if c.l.Site != "" && strings.Contains(got, "macOS") {
			t.Errorf("%q names macOS", got)
		}
	}
}

// A refused sign-in in a line longer than what is shown of it, with a long
// host and every method ssh tried, as ssh says it and as a search's
// gufi_query on that host passes it on: still a refused sign-in.
func TestALongRefusedSignInIsStillOne(t *testing.T) {
	host := "me@index-node-00042.storage-cluster.research-lab.example.org"
	l := Library{ID: "u-lab", Label: "Lab index", Site: host, SSHSite: "ssh://" + host}
	said := host + ": Permission denied (publickey,gssapi-keyex,gssapi-with-mic,password,keyboard-interactive,hostbased)."
	want := remote.ShortName(l.SSHSite) + " refused the sign-in over ssh: "
	for _, m := range []string{said, "gufi_query on " + host + " failed: " + said} {
		if len(m) <= 160 {
			t.Fatalf("not longer than what is shown: %d %q", len(m), m)
		}
		got := FailureReason(l, errors.New(m))
		if !strings.HasPrefix(got, want) {
			t.Errorf("%q:\n got %q\nwant %q...", m, got, want)
		}
	}
}

func TestUnreadReason(t *testing.T) {
	l := Library{ID: "u-lab", Label: "Lab index", Site: "me@192.0.2.7", SSHSite: "ssh://me@lab-index"}
	for _, c := range []struct {
		root    string
		paths   []string
		want    string
		partial bool
	}{
		{"/data/idx/src", nil, "", false},
		{"/data/idx/src", []string{"/data/idx/src/shut"}, "the account on me@lab-index may not open a folder of its index, such as shut; the rest was searched", true},
		{"/data/idx/src", []string{"/data/idx/src/a/b", "/data/idx/src/c"}, "the account on me@lab-index may not open 2 folders of its index, such as a/b; the rest was searched", true},
		{"/data/idx/src/", []string{"/data/idx/src"}, "the account on me@lab-index may not open its index", false},
		{"~/idx/src", []string{"/home/me/idx/src/shut"}, "the account on me@lab-index may not open a folder of its index, such as shut; the rest was searched", true},
		{"/data/idx/src", []string{"/elsewhere/x"}, "", false},
	} {
		got, partial, _ := UnreadReason(l, c.root, gufi.Unread{Denied: c.paths})
		if got != c.want || partial != c.partial {
			t.Errorf("%s %q: %q %v, want %q %v", c.root, c.paths, got, partial, c.want, c.partial)
		}
	}
}

// A library none of which was searched says only why: what was said of
// the part that would have been searched goes.
func TestALibraryLeftOutWholeSaysOnlyWhy(t *testing.T) {
	om := &Omissions{}
	om.Add(Omission{ID: "u-q", Label: "Field notes", Reason: "words not searched: its index has no text yet", Partial: true})
	om.Add(Omission{ID: "u-q", Label: "Field notes", Reason: "its index is not there on lab (deleted or moved), so none of it was searched"})
	om.Add(Omission{ID: "u-q", Label: "Field notes", Reason: "a folder could not be read (x)", Partial: true})
	got := om.Items()
	if len(got) != 1 || got[0].Partial || got[0].Reason != "its index is not there on lab (deleted or moved), so none of it was searched" {
		t.Fatalf("%+v", got)
	}
}

// A reason of more than one part is said once, however many walks give it.
func TestAReasonOfTwoPartsIsSaidOnce(t *testing.T) {
	om := &Omissions{}
	why := "the account on box may not open a folder of its index, such as shut; the rest was searched"
	om.Add(Omission{ID: "a", Reason: "its index has no extracted text", Partial: true})
	om.Add(Omission{ID: "a", Reason: why, Partial: true, Quiet: true})
	om.Add(Omission{ID: "a", Reason: why, Partial: true, Quiet: true})
	if got := om.Items(); len(got) != 1 || got[0].Reason != "its index has no extracted text; "+why || got[0].Quiet {
		t.Fatalf("%+v", got)
	}
}
