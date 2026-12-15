package userlibs

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// The people and groups a share can name, listed from the cluster the
// share is on, as the person sharing: getent passwd there, with system
// accounts left out (an id under the cluster's UID_MIN, 1000 where
// login.defs does not say; nobody; an account with no home or no login
// shell), and the person's own groups from GID_MIN, since a folder is
// shared only with a group its owner is in. A cluster that does not
// enumerate its directory (SSSD or LDAP with enumerate off) lists only its
// local accounts, so the person's own account missing from the list marks
// it partial, and the page says to type a name. Names are kept briefly per
// cluster and key, and never mixed across clusters.
//
// A group there that is one of the person's ACTIVATE groups says so, with
// what the platform tells of it. It is one when both its name and its
// number (gid) are the platform's: a group of the same name with another
// number is another group. Their ACTIVATE groups that cannot be shared
// with there are listed apart, each with why. Nothing is made, widened or
// expanded into members for one: the cluster's own group is what a share
// names. Without an ACTIVATE sign-in, or with the platform not answering,
// the list is the cluster's alone.

// shareNamesTTL is how long a cluster's names are kept.
const shareNamesTTL = 2 * time.Minute

// shareNamesMax bounds each list, shareNamesGroups the groups asked about
// by name.
const (
	shareNamesMax    = 5000
	shareNamesGroups = 500
)

// shareNamesScript prints me=, then u:<name>:<gecos> for each person,
// m:<gid>:<gid the name gives>:<name> for each of the person's groups, and
// a:<gid the name gives>:<name> for each group name in its arguments (the
// person's ACTIVATE groups), the gid empty where the cluster has no such
// group; then passwd= and group= saying whether each getent answered. Two
// groups may have one name there, and a share names a group by name, so
// each is looked up both ways.
const shareNamesScript = `
umin=$(awk '$1=="UID_MIN"{print $2}' /etc/login.defs 2>/dev/null); case "$umin" in ''|*[!0-9]*) umin=1000;; esac
gmin=$(awk '$1=="GID_MIN"{print $2}' /etc/login.defs 2>/dev/null); case "$gmin" in ''|*[!0-9]*) gmin=1000;; esac
echo "me=$(id -un)"
if p=$(getent passwd 2>/dev/null); then echo passwd=ok; fi
printf '%s\n' "$p" | awk -F: -v m="$umin" '$3>=m && $3!=65534 && $3!=65535 && $6 ~ /^\/./ && $6 !~ /^\/(nonexistent|dev\/null|bin|sbin|proc|var\/empty)(\/|$)/ && $7 !~ /(nologin|false)$/ {print "u:" $1 ":" $5}'
if getent group >/dev/null 2>&1; then echo group=ok; fi
number() { getent group -- "$1" 2>/dev/null | awk -F: 'NR==1{print $3}'; }
k=0
for i in $(id -G); do
  [ "$i" -ge "$gmin" ] && [ "$i" -ne 65534 ] && [ "$i" -ne 65535 ] || continue
  k=$((k+1)); [ "$k" -le 500 ] || break
  n=$(getent group "$i" 2>/dev/null | awk -F: 'NR==1{print $1}'); [ -n "$n" ] || continue
  printf 'm:%s:%s:%s\n' "$i" "$(number "$n")" "$n"
done
for n in "$@"; do printf 'a:%s:%s\n' "$(number "$n")" "$n"; done
`

// shareNames is what a cluster offers to share with.
type shareNames struct {
	Users  []shareName `json:"users"`
	Groups []shareName `json:"groups"`
	// Absent is the person's ACTIVATE groups a folder there cannot be
	// shared with, each with why.
	Absent  []absentGroup `json:"absent"`
	Partial bool          `json:"partial"`
	Why     string        `json:"why,omitempty"`
	at      time.Time
}

type shareName struct {
	Name string `json:"name"`
	// Full is the account's full name (GECOS), where the cluster has one.
	Full string `json:"full,omitempty"`
	// Mine marks a group the person is in, which every group listed is.
	Mine bool `json:"mine,omitempty"`
	// Activate is set on a group that is an ACTIVATE group.
	Activate *activateGroup `json:"activate,omitempty"`
}

// activateGroup is what the platform tells of a group.
type activateGroup struct {
	Description string `json:"description,omitempty"`
	Members     int    `json:"members"`
}

type absentGroup struct {
	Name string `json:"name"`
	activateGroup
	Why string `json:"why"`
}

// allDigits: a name that is a number is read as one by the system's tools
// (getent, setfacl), so a share with it would go to whatever group or
// account has that number.
func allDigits(name string) bool { return name != "" && strings.Trim(name, "0123456789") == "" }

// askable is the names of groups the cluster is asked about.
func askable(groups []platform.Group) []string {
	var out []string
	for _, g := range groups {
		if accountRe.MatchString(g.Name) && !allDigits(g.Name) && !slices.Contains(out, g.Name) && len(out) < shareNamesGroups {
			out = append(out, g.Name)
		}
	}
	sort.Strings(out)
	return out
}

type shareNameCache struct {
	mu   sync.Mutex
	byID map[string]*shareNames
}

// parseShareNames reads what shareNamesScript printed on cluster, with the
// person's ACTIVATE groups as the platform gives them, nil for none.
func parseShareNames(out, cluster string, activate []platform.Group) *shareNames {
	n := &shareNames{Users: []shareName{}, Groups: []shareName{}, Absent: []absentGroup{}}
	var me string
	passwd, group := false, false
	seenU, seenG := map[string]bool{}, map[string]bool{}
	mine := map[string]int{} // the number of each group of theirs a share can name
	there := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "me="):
			me = strings.TrimSpace(line[3:])
		case line == "passwd=ok":
			passwd = true
		case line == "group=ok":
			group = true
		case strings.HasPrefix(line, "u:"):
			parts := strings.SplitN(line[2:], ":", 2)
			name := parts[0]
			if !accountRe.MatchString(name) || allDigits(name) || seenU[name] || len(n.Users) >= shareNamesMax {
				continue
			}
			seenU[name] = true
			full := ""
			if len(parts) == 2 {
				full = strings.TrimSpace(strings.SplitN(parts[1], ",", 2)[0])
			}
			n.Users = append(n.Users, shareName{Name: name, Full: full})
		case strings.HasPrefix(line, "m:"):
			parts := strings.SplitN(line[2:], ":", 3)
			if len(parts) != 3 {
				continue
			}
			gid, err := strconv.Atoi(parts[0])
			name := parts[2]
			// A name that gives another group's number would share with
			// that group.
			if err != nil || parts[1] != parts[0] || !accountRe.MatchString(name) || allDigits(name) || seenG[name] || len(n.Groups) >= shareNamesMax {
				continue
			}
			seenG[name], mine[name] = true, gid
			n.Groups = append(n.Groups, shareName{Name: name, Mine: true})
		case strings.HasPrefix(line, "a:"):
			parts := strings.SplitN(line[2:], ":", 2)
			if gid, err := strconv.Atoi(parts[0]); err == nil && len(parts) == 2 {
				there[parts[1]] = gid
			}
		}
	}
	sort.SliceStable(n.Groups, func(i, j int) bool { return n.Groups[i].Name < n.Groups[j].Name })
	for _, g := range activate {
		if g.Name == "" {
			continue
		}
		about := activateGroup{Description: g.Description, Members: g.Members}
		if gid, ok := mine[g.Name]; ok && g.GID > 0 && gid == g.GID {
			for i := range n.Groups {
				if n.Groups[i].Name == g.Name {
					n.Groups[i].Activate = &about
				}
			}
			continue
		}
		// Where the cluster's groups could not be asked, nothing is said of
		// which it has.
		if !group && len(mine) == 0 && len(there) == 0 {
			continue
		}
		gid, has := there[g.Name]
		why := g.Name + " is not a group on " + cluster + ", so nothing there can be shared with it."
		switch {
		case !accountRe.MatchString(g.Name) || allDigits(g.Name):
			why = cluster + " would read the name " + g.Name + " as a number, so nothing there can be shared with it."
		case has && gid == g.GID:
			why = "Your account on " + cluster + " is not in " + g.Name + " there, so you cannot share with it. Someone added to a group is in it from their next sign-in there."
		case has:
			why = cluster + " has a group named " + g.Name + " that is not this one (its number is another), so nothing there can be shared with this one."
		}
		n.Absent = append(n.Absent, absentGroup{Name: g.Name, activateGroup: about, Why: why})
	}
	sort.SliceStable(n.Absent, func(i, j int) bool { return n.Absent[i].Name < n.Absent[j].Name })
	sort.SliceStable(n.Users, func(i, j int) bool { return n.Users[i].Name < n.Users[j].Name })
	if !passwd || !group {
		n.Partial = true
		n.Why = "This cluster did not list its accounts and groups, so type a name."
		return n
	}
	if me != "" && !seenU[me] {
		// The person's own account is not in the list: the cluster lists
		// only part of its directory.
		n.Partial = true
		n.Why = "This cluster lists only some of its accounts and groups, so type a name if it is not here."
	}
	// A folder is not shared with its own owner.
	users := n.Users[:0]
	for _, u := range n.Users {
		if u.Name != me {
			users = append(users, u)
		}
	}
	n.Users = users
	return n
}

// names is the cluster's names for the person, kept shareNamesTTL.
func (m *Module) names(ctx context.Context, site, key string) (*shareNames, error) {
	// Only what is shown comes of it, so a platform that does not answer
	// leaves the cluster's own names.
	groups, err := m.P.Groups(ctx, key)
	if err != nil {
		groups = nil
		if m.Log != nil {
			m.Log.Debug("ACTIVATE groups not listed", "err", err.Error())
		}
	}
	ask := askable(groups)
	k := keyID(key) + "|" + site + "|" + strings.Join(ask, " ")
	m.shareNames.mu.Lock()
	if n := m.shareNames.byID[k]; n != nil && time.Since(n.at) < shareNamesTTL {
		m.shareNames.mu.Unlock()
		return n, nil
	}
	m.shareNames.mu.Unlock()
	r, err := m.Pool.Run(ctx, site, key, append([]string{"sh", "-c", shareNamesScript, "_"}, ask...), 30*time.Second)
	if err != nil {
		var n *shareNames
		if strings.Contains(err.Error(), remote.NoShell(site)) {
			n = &shareNames{Users: []shareName{}, Groups: []shareName{}, Absent: []absentGroup{}, Partial: true, Why: "The Studio cannot run commands on this cluster as you, so type a name."}
			return n, nil
		}
		return nil, m.sessionErr(remote.ShortName(site), key, err)
	}
	n := parseShareNames(r.Stdout, remote.ShortName(site), groups)
	n.at = time.Now()
	m.shareNames.mu.Lock()
	if m.shareNames.byID == nil {
		m.shareNames.byID = map[string]*shareNames{}
	}
	for id, x := range m.shareNames.byID {
		if time.Since(x.at) >= shareNamesTTL {
			delete(m.shareNames.byID, id)
		}
	}
	m.shareNames.byID[k] = n
	m.shareNames.mu.Unlock()
	return n, nil
}

// shareNamesFor is GET .../share-names: library=<a space of the person's>,
// or cluster=<one of their clusters> for a space not made yet.
func (m *Module) shareNamesFor(r *http.Request, w who) (any, error) {
	owner := w.owner()
	if owner == "" {
		return nil, apierr.New(401, "Sign in to share.")
	}
	var site, key string
	if id := r.URL.Query().Get("library"); id != "" {
		_, k, d, err := m.ownSpace(r.Context(), w, id)
		if err != nil {
			return nil, err
		}
		site, key = d.Site, k
	} else {
		name := r.URL.Query().Get("cluster")
		if name == "" {
			name = HomeCluster()
		}
		s, ok := clusterSite(name)
		if !ok || name == "" {
			return nil, apierr.New(400, "cluster: the name of one of your clusters")
		}
		t, err := m.pwSpaceTarget(w, owner, s)
		if err != nil {
			return nil, err
		}
		site, key = t.site, t.key
	}
	n, err := m.names(r.Context(), site, key)
	if err != nil {
		return nil, err
	}
	return jsonv.NewObject("cluster", remote.ShortName(site), "users", n.Users, "groups", n.Groups, "absent", n.Absent, "partial", n.Partial, "why", n.Why), nil
}
