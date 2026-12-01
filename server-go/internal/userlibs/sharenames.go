package userlibs

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// The people and groups a share can name, listed from the cluster the
// share is on, as the person sharing: getent passwd and getent group there,
// with system accounts and groups left out (an id under the cluster's
// UID_MIN and GID_MIN, 1000 where login.defs does not say; nobody; an
// account with no home or no login shell). A cluster that does not enumerate its directory (SSSD or LDAP with
// enumerate off) lists only its local accounts, so the person's own
// account missing from the list marks it partial, and the page says to
// type a name. Only the person's own groups are offered, since a folder is
// shared only with a group its owner is in. Names are kept briefly per
// cluster and key, and never mixed across clusters.

// shareNamesTTL is how long a cluster's names are kept.
const shareNamesTTL = 2 * time.Minute

// shareNamesMax bounds each list.
const shareNamesMax = 5000

// shareNamesScript prints me=, mine= (the person's groups), then a line
// u:<name>:<gecos> for each person and g:<name> for each group, then
// passwd= and group= saying whether each getent answered.
const shareNamesScript = `
umin=$(awk '$1=="UID_MIN"{print $2}' /etc/login.defs 2>/dev/null); case "$umin" in ''|*[!0-9]*) umin=1000;; esac
gmin=$(awk '$1=="GID_MIN"{print $2}' /etc/login.defs 2>/dev/null); case "$gmin" in ''|*[!0-9]*) gmin=1000;; esac
echo "me=$(id -un)"
echo "mine=$(id -Gn)"
if p=$(getent passwd 2>/dev/null); then echo passwd=ok; fi
printf '%s\n' "$p" | awk -F: -v m="$umin" '$3>=m && $3<65534 && $6 ~ /^\/./ && $6 !~ /^\/(nonexistent|dev\/null|bin|sbin|proc|var\/empty)(\/|$)/ && $7 !~ /(nologin|false)$/ {print "u:" $1 ":" $5}'
if g=$(getent group 2>/dev/null); then echo group=ok; fi
printf '%s\n' "$g" | awk -F: -v m="$gmin" '$3>=m && $3<65534 {print "g:" $1}'
`

// shareNames is what a cluster offers to share with.
type shareNames struct {
	Users   []shareName `json:"users"`
	Groups  []shareName `json:"groups"`
	Partial bool        `json:"partial"`
	Why     string      `json:"why,omitempty"`
	at      time.Time
}

type shareName struct {
	Name string `json:"name"`
	// Full is the account's full name (GECOS), where the cluster has one.
	Full string `json:"full,omitempty"`
	// Mine marks a group the person is in, which every group listed is.
	Mine bool `json:"mine,omitempty"`
}

type shareNameCache struct {
	mu   sync.Mutex
	byID map[string]*shareNames
}

// parseShareNames reads what shareNamesScript printed.
func parseShareNames(out string) *shareNames {
	n := &shareNames{Users: []shareName{}, Groups: []shareName{}}
	var me string
	var mine []string
	passwd, group := false, false
	seenU, seenG := map[string]bool{}, map[string]bool{}
	var others []shareName
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "me="):
			me = strings.TrimSpace(line[3:])
		case strings.HasPrefix(line, "mine="):
			mine = strings.Fields(line[5:])
		case line == "passwd=ok":
			passwd = true
		case line == "group=ok":
			group = true
		case strings.HasPrefix(line, "u:"):
			parts := strings.SplitN(line[2:], ":", 2)
			name := parts[0]
			if !accountRe.MatchString(name) || seenU[name] || len(n.Users) >= shareNamesMax {
				continue
			}
			seenU[name] = true
			full := ""
			if len(parts) == 2 {
				full = strings.TrimSpace(strings.SplitN(parts[1], ",", 2)[0])
			}
			n.Users = append(n.Users, shareName{Name: name, Full: full})
		case strings.HasPrefix(line, "g:"):
			name := line[2:]
			if !accountRe.MatchString(name) || seenG[name] || len(others) >= shareNamesMax {
				continue
			}
			seenG[name] = true
			others = append(others, shareName{Name: name})
		}
	}
	// Only the person's own groups: a share with a group its owner is not
	// in is refused. A group of theirs below GID_MIN is a system group and
	// is not offered.
	in := map[string]bool{}
	for _, g := range mine {
		in[g] = true
	}
	for _, g := range others {
		if in[g.Name] {
			n.Groups = append(n.Groups, shareName{Name: g.Name, Mine: true})
		}
	}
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
	k := keyID(key) + "|" + site
	m.shareNames.mu.Lock()
	if n := m.shareNames.byID[k]; n != nil && time.Since(n.at) < shareNamesTTL {
		m.shareNames.mu.Unlock()
		return n, nil
	}
	m.shareNames.mu.Unlock()
	r, err := m.Pool.Run(ctx, site, key, []string{"sh", "-c", shareNamesScript}, 30*time.Second)
	if err != nil {
		var n *shareNames
		if strings.Contains(err.Error(), remote.NoShell(site)) {
			n = &shareNames{Users: []shareName{}, Groups: []shareName{}, Partial: true, Why: "The Studio cannot run commands on this cluster as you, so type a name."}
			return n, nil
		}
		return nil, m.sessionErr(remote.ShortName(site), key, err)
	}
	n := parseShareNames(r.Stdout)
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
	return jsonv.NewObject("cluster", remote.ShortName(site), "users", n.Users, "groups", n.Groups, "partial", n.Partial, "why", n.Why), nil
}
