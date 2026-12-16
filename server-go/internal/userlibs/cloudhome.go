package userlibs

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A note for folders under home on a cloud cluster (docs/MULTI-USER.md,
// Home folders on cloud clusters): home there is on the cluster's own
// disks, which can be lost when its nodes are replaced or it is destroyed.
// GET /api/user-libraries/cloud-home?cluster=<site> says whether a cluster
// is a cloud cluster, where home is on it, and the shared storage mounted
// there (storage attached to the cluster on the platform is mounted so),
// with a folder of the person's own on it to suggest.

// cloudKept is how long what was found of a cluster is kept.
const cloudKept = 10 * time.Minute

type cloudSeen struct {
	at  time.Time
	val *jsonv.Object
}

var (
	cloudMu    sync.Mutex
	cloudCache = map[string]cloudSeen{}
	typesCache = map[string]typesSeen{}
)

type typesSeen struct {
	at   time.Time
	rows map[string]clusterType
}

type clusterType struct{ typ, csp string }

// clusterTypes is the platform's type of each of the key's clusters, by
// name and by pw://<owner>/<name>.
func (m *Module) clusterTypes(ctx context.Context, key string) map[string]clusterType {
	id := remote.KeyID(key)
	cloudMu.Lock()
	if t, ok := typesCache[id]; ok && time.Since(t.at) < cloudKept {
		cloudMu.Unlock()
		return t.rows
	}
	cloudMu.Unlock()
	out, err := m.pw(ctx, []string{"clusters", "ls", "-o", "json"}, key, 60*time.Second)
	if err != nil {
		return nil
	}
	doc, err := firstJSON(out)
	if err != nil {
		return nil
	}
	rows := jsonv.Arr(doc)
	if rows == nil {
		rows = jsonv.Arr(get(jsonv.Obj(doc), "clusters"))
	}
	types := map[string]clusterType{}
	for _, row := range rows {
		r := jsonv.Obj(row)
		name := jsonv.String(get(r, "name"))
		if name == "" {
			continue
		}
		t := clusterType{jsonv.String(get(r, "type")), jsonv.String(get(r, "csp"))}
		if owner := clusterOwner(r); owner != "" {
			types["pw://"+owner+"/"+name] = t
		}
		if _, taken := types[name]; !taken {
			types[name] = t
		}
	}
	cloudMu.Lock()
	typesCache[id] = typesSeen{time.Now(), types}
	cloudMu.Unlock()
	return types
}

// typeOf is the platform's type of the cluster site, as far as is known:
// the Studio's own from how it was started, any other from the key's list.
func (m *Module) typeOf(ctx context.Context, site, key string) (clusterType, bool) {
	if home := HomeCluster(); home != "" && sameSite(site, home) {
		if p := cloudhome.StudioProvider(); p != "" {
			return clusterType{typ: p}, true
		}
	}
	if key == "" {
		return clusterType{}, false
	}
	types := m.clusterTypes(ctx, key)
	if t, ok := types[site]; ok {
		return t, true
	}
	// The Studio's own, which the list may name bare.
	if t, ok := types[remote.ShortName(site)]; ok && (!strings.HasPrefix(site, "pw://") || sameSite(site, HomeCluster())) {
		return t, true
	}
	return clusterType{}, false
}

// cloudHomeSh is, as the person: their home, their account, and the
// host's mounts.
const cloudHomeSh = `printf 'home=%s\nuser=%s\n' "$(cd ~ 2>/dev/null && pwd -P)" "$(id -un 2>/dev/null)"; cat /proc/mounts 2>/dev/null; exit 0`

// cloudFolderSh is, for each storage path given after the account ($1), a
// folder of the person's own there: <path>/<account> where it is theirs to
// write in, or where the path itself is; "-" where neither is.
const cloudFolderSh = `u=$1; shift; for m in "$@"; do if [ -d "$m/$u" ] && [ -w "$m/$u" ]; then printf '%s\n' "$m/$u"; elif [ -w "$m" ]; then printf '%s\n' "$m/$u"; else echo -; fi; done; exit 0`

// cloudHome answers GET /api/user-libraries/cloud-home: for the cluster a
// request names (the Studio's own where it names none), whether it is a
// cloud cluster and, for one, where home is and what storage outlives it.
func (m *Module) cloudHome(r *http.Request, w who, _ *jsonv.Object) (any, error) {
	name := strings.TrimSpace(r.URL.Query().Get("cluster"))
	site := HomeCluster()
	if name != "" {
		s, ok := clusterSite(name)
		if !ok {
			return jsonv.NewObject("cluster", name, "cloud", false), nil
		}
		site = s
	}
	if site == "" {
		return jsonv.NewObject("cluster", "", "cloud", false), nil
	}
	owner := w.owner()
	key := ""
	if owner != "" {
		key = m.keyOf(w, owner)
	}
	return m.cloudHomeOf(r.Context(), site, key), nil
}

func (m *Module) cloudHomeOf(ctx context.Context, site, key string) *jsonv.Object {
	ck := remote.KeyID(key) + "|" + site
	cloudMu.Lock()
	if c, ok := cloudCache[ck]; ok && time.Since(c.at) < cloudKept {
		cloudMu.Unlock()
		return c.val
	}
	cloudMu.Unlock()
	short := remote.ShortName(site)
	t, known := m.typeOf(ctx, site, key)
	o := jsonv.NewObject("cluster", short, "cloud", known && cloudhome.IsCloud(t.typ, t.csp), "type", nullable(t.typ))
	keep := func() *jsonv.Object {
		cloudMu.Lock()
		cloudCache[ck] = cloudSeen{time.Now(), o}
		cloudMu.Unlock()
		return o
	}
	if !known {
		// Not kept: the platform may not have answered, and a cluster taken
		// for one that keeps its home is where files are lost.
		return o
	}
	if !cloudhome.IsCloud(t.typ, t.csp) || key == "" {
		return keep()
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := m.Pool.Run(ctx, site, key, []string{"sh", "-c", cloudHomeSh}, 40*time.Second)
	if err != nil {
		// Not kept: the cluster may be starting.
		return o.Set("storage", []any{}).Set("error", err.Error())
	}
	kv := keyValues(res.Stdout)
	home, user := kv["home"], kv["user"]
	mounts := cloudhome.Parse(res.Stdout)
	shared := cloudhome.Shared(mounts, home)
	o.Set("home", nullable(home)).Set("homeShared", cloudhome.HomeShared(mounts, home))
	// /shared is the one the Studio's own defaults use (indexplace.go).
	sort.SliceStable(shared, func(i, j int) bool { return shared[i].Path == sharedTop && shared[j].Path != sharedTop })
	storage := []any{}
	var suggested any
	if len(shared) > 0 && user != "" {
		args := []string{"sh", "-c", cloudFolderSh, "_", user}
		for _, s := range shared {
			args = append(args, s.Path)
		}
		folders := []string{}
		if fr, err := m.Pool.Run(ctx, site, key, args, 30*time.Second); err == nil {
			folders = strings.Split(strings.TrimRight(fr.Stdout, "\n"), "\n")
		}
		for i, s := range shared {
			var folder any
			if i < len(folders) && strings.HasPrefix(folders[i], "/") {
				folder = folders[i]
				if suggested == nil {
					suggested = folders[i] + "/studio"
				}
			}
			storage = append(storage, jsonv.NewObject("path", s.Path, "fs", s.FSType, "kind", s.Kind, "folder", folder))
		}
	}
	o.Set("storage", storage).Set("suggested", suggested)
	// Where pw code works for them there by default (chat.pwcodeTargetIn,
	// agentsites.defaultWorkspace): on that storage, where there is any.
	if w := whereOf(o); w.Storage != "" {
		o.Set("pwcode", jsonv.NewObject("chat", w.Lasting(PWCodeChatFolder), "agents", w.Lasting(PWCodeAgentsFolder)))
	}
	return keep()
}

// PWCodeChatFolder and PWCodeAgentsFolder are the names of pw code's own
// folders, under home or on storage that outlives a cloud cluster.
const (
	PWCodeChatFolder   = "studio-chat"
	PWCodeAgentsFolder = "studio-agents"
)

// CloudWhere is what is known of the cluster site for key's owner, as
// GET /api/user-libraries/cloud-home finds it; nil where it is not known.
func (m *Module) CloudWhere(ctx context.Context, site, key string) *cloudhome.Where {
	if site == "" {
		return nil
	}
	w := whereOf(m.cloudHomeOf(ctx, site, key))
	return &w
}

// whereOf reads a cloud-home answer.
func whereOf(o *jsonv.Object) cloudhome.Where {
	w := cloudhome.Where{Cluster: jsonv.String(get(o, "cluster")), Cloud: get(o, "cloud") == true,
		Home: jsonv.String(get(o, "home")), HomeShared: get(o, "homeShared") == true}
	for _, x := range jsonv.Arr(get(o, "storage")) {
		s := jsonv.Obj(x)
		if f := jsonv.String(get(s, "folder")); f != "" {
			w.Storage, w.Kind, w.Mount = f, jsonv.String(get(s, "kind")), jsonv.String(get(s, "path"))
			break
		}
	}
	return w
}
