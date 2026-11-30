package userlibs

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// The cluster the Studio runs on is one person's: pw://<owner>/<name>. The
// menus name it bare, as the person's own clusters are named, but pw ssh
// looks a bare name up among the clusters of the key it is given, so for
// anyone but its owner the bare name finds nothing ("Cluster not found").
// Others reach it, when its owner has shared it with them, only by its
// full name.

// homeSite is the pw ssh site of a cluster a person names: the Studio's own,
// by its bare name or its full one, is HomeCluster(); any other is as named.
func homeSite(name string) string {
	home := HomeCluster()
	if home == "" || name == "" || remote.IsSSH(name) {
		return name
	}
	if name == home || name == remote.ShortName(home) {
		return home
	}
	return name
}

// clusterSite is the pw ssh site of the cluster a request names, or false
// when the name is not a cluster's: a name pw ssh takes, bare, or in full
// as pw://<owner>/<name>, which is how a cluster someone shared with the
// person is reached (a bare name is looked up among the key's own).
func clusterSite(name string) (string, bool) {
	site := homeSite(name)
	if site != "" && site == HomeCluster() {
		return site, true
	}
	if clusterRe.MatchString(site) {
		return site, true
	}
	if owner, short, ok := fullCluster(site); ok && platformUserRe.MatchString(owner) && clusterRe.MatchString(short) {
		return site, true
	}
	return "", false
}

// platformUserRe is an account's name on the platform, as a cluster's full
// name holds it.
var platformUserRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@+-]{0,119}$`)

// fullCluster is the owner and name of pw://<owner>/<name>.
func fullCluster(site string) (owner, name string, ok bool) {
	rest, found := strings.CutPrefix(site, "pw://")
	if !found {
		return "", "", false
	}
	owner, name, found = strings.Cut(rest, "/")
	return owner, name, found && owner != "" && name != "" && !strings.Contains(name, "/")
}

// sameSite: a and b name one cluster, the Studio's own named bare or in full
// being one.
func sameSite(a, b string) bool { return homeSite(a) == homeSite(b) }

// homeOwner is the account the Studio's cluster belongs to, "" when it is
// not known (STUDIO_HOME_CLUSTER names it bare, or there is none).
func homeOwner() string {
	rest, ok := strings.CutPrefix(HomeCluster(), "pw://")
	if !ok {
		return ""
	}
	if i := strings.Index(rest, "/"); i > 0 {
		return rest[:i]
	}
	return ""
}

// notReachedRe is what pw ssh says of a cluster the key's account may not
// open: none of that name it can see, or one it is refused.
var notReachedRe = regexp.MustCompile(`(?i)not found|no such (?:cluster|resource)|does not exist|unknown (?:resource|cluster)|could not find|forbidden|\b403\b|not authori[sz]ed|access denied|no access`)

// shellMissRe is a shell on the cluster saying a command is missing, which
// is no word on the cluster itself.
var shellMissRe = regexp.MustCompile(`(?i)(?:^|\s)(?:ba|z|c|tc|k)?sh: |command not found`)

// homeNotShared is what to do when pw ssh did not find the Studio's own
// cluster for the person, named name, with message what it said: its owner
// shares it with them. "" when name is another cluster, or pw ssh said
// something else. The Studio runs there, so the cluster is running; not
// finding it means the person's account cannot see it.
func homeNotShared(name, message string) string {
	home := HomeCluster()
	if home == "" || name == "" || remote.ShortName(name) != remote.ShortName(home) || !notReachedRe.MatchString(message) || shellMissRe.MatchString(message) {
		return ""
	}
	short := remote.ShortName(home)
	if owner := homeOwner(); owner != "" {
		return fmt.Sprintf("%s is the cluster this Studio runs on, and it belongs to %s on ACTIVATE. It is not shared with your ACTIVATE account, so the Studio cannot open a session there as you. Ask %s to share %s with you on ACTIVATE, then try again.", short, owner, owner, short)
	}
	return fmt.Sprintf("%s is the cluster this Studio runs on, and it is not shared with your ACTIVATE account, so the Studio cannot open a session there as you. Ask the person who runs this Studio to share %s with you on ACTIVATE, then try again.", short, short)
}
