package libraries

import (
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Access is what a library is, in the terms Add a library asks them in:
// where it is, whose account reads it, whether the viewer may write in it,
// and whether the Studio built its index or connected one that was there.
// It is worked out from the library's record each time it is listed, so
// libraries added before it, and library lists exported from them, read
// the same as ones added now; nothing is stored or migrated.
type Access struct {
	// Where: "here" (this computer), "system" (a cluster or host reached
	// over pw ssh, ssh or the platform's workflow) or "bucket".
	Where string `json:"where"`
	// System names the cluster or host, for a library there.
	System string `json:"system,omitempty"`
	// Via: "pw", "ssh" or "workflow", for a library on a system.
	Via string `json:"via,omitempty"`
	// ReadAs: "you", the viewer's own sign-in or ssh keys, or "studio",
	// the account the Studio runs as, which the deployment's libraries
	// are read with.
	ReadAs string `json:"readAs"`
	// Write: the viewer may change its files from the Library.
	Write bool `json:"write"`
	// SharedFrom: the account that shared the folder with the viewer.
	SharedFrom string `json:"sharedFrom,omitempty"`
	// Index: "built" by the Studio, or "connected" as it was.
	Index string `json:"index"`
	// Who says in a line who can open the library here and who changes its
	// files, as the server holds people to it; "" where nobody signs in.
	Who string `json:"who,omitempty"`
}

// onlyYou is Access.Who of a person's own library, shared with nobody. The
// Studio shows it to nobody else; its folder's permissions are the system's.
const onlyYou = "Only you in this Studio."

// Sharing is whom a person shared folders of a library of theirs with.
type Sharing struct {
	People, Groups int
	// Everyone: a folder is shared with every account on its system.
	Everyone bool
}

// who is Access.Who for the library's owner; system is where it is.
func (s Sharing) who(system string) string {
	var with []string
	count := func(n int, one, more string) {
		if n == 1 {
			with = append(with, "1 "+one)
		} else if n > 1 {
			with = append(with, strconv.Itoa(n)+" "+more)
		}
	}
	if s.Everyone {
		with = append(with, "every account on "+system)
	}
	count(s.People, "person", "people")
	count(s.Groups, "group", "groups")
	switch len(with) {
	case 0:
		return onlyYou
	case 1:
		return "You, and " + with[0] + " you shared folders with."
	}
	last := len(with) - 1
	return "You, and " + strings.Join(with[:last], ", ") + " and " + with[last] + " you shared folders with."
}

// SetSharing says whom a person shared folders of a library of theirs with.
func (r *Registry) SetSharing(fn func(owner, id string) Sharing) { r.sharingFn = fn }

// WhoOpens is Access.Who for the person whose library d is, written as them
// when writable, its folders shared with those in s.
func WhoOpens(d UserDef, writable bool, s Sharing) string {
	if d.Shared == nil {
		return s.who(remote.ShortName(d.Site))
	}
	if writable {
		return d.Shared.From + " shared it with you. You can read it and change files."
	}
	return d.Shared.From + " shared it with you. You can read it."
}

// OpenTo is l, one of the deployment's libraries, with who can open it and
// change its files.
func OpenTo(l Library, who string) Library {
	l.Access = accessOf(l)
	l.Access.Who = who
	return l
}

// UserAccess is the access of d, a library a person added on one of their
// systems: read as them, always, and written as them when writable.
func UserAccess(d UserDef, writable bool) Access {
	a := Access{Where: "system", ReadAs: "you", Write: writable, Index: "connected", Via: "pw"}
	if d.Shared != nil {
		a.SharedFrom = d.Shared.From
	}
	switch {
	case d.IsSSH():
		a.Via = "ssh"
		if d.Destination != nil {
			a.System = *d.Destination
			if d.Port != nil && *d.Port != 0 {
				a.System += ":" + strconv.Itoa(*d.Port)
			}
		}
	case d.Run != nil:
		a.Via = "workflow"
	}
	if a.System == "" {
		a.System = remote.ShortName(d.Site)
	}
	if d.Build != nil || d.Run != nil || d.Space != nil || d.Shared != nil {
		a.Index = "built"
	}
	return a
}

// localAccess is the access of a library on this computer or in a bucket:
// read with the Studio's own account, an ACTIVATE bucket with its owner's
// pw sign-in.
func localAccess(l Library) Access {
	a := Access{Where: "here", ReadAs: "studio", Write: l.Writable, Index: "connected"}
	if l.Bucket != nil {
		a.Where = "bucket"
		if l.Bucket.PW() {
			a.ReadAs = "you"
		}
	}
	if l.Owner != "" {
		a.Who = onlyYou
	}
	if l.Primary || l.Build != nil || l.CopyOf != nil || l.Bucket != nil {
		a.Index = "built"
	}
	return a
}

// Personal is whether l is one person's, in nobody else's list: a library
// they added from a system of theirs, or their own bucket library. The main
// library read as the person is everyone's.
func (l Library) Personal() bool {
	return l.Owner != "" || !l.Primary && strings.HasPrefix(l.IndexRoot, RemotePrefix)
}
