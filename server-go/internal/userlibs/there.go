package userlibs

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// GET /api/user-libraries/there says, of a person's libraries on remote
// systems, which have lost their folder or their index: a cloud cluster
// destroyed and started again has a new home, without them. Each system is
// asked once, over the person's session, for every folder of theirs there;
// the answer is kept a little while. A library in the list is one the
// Studio knew, so what is not there is gone, and each card says so in one
// line.

// thereKept is how long what was found is kept.
const thereKept = 2 * time.Minute

type thereSeen struct {
	at  time.Time
	val []any
}

var (
	thereMu    sync.Mutex
	thereCache = map[string]thereSeen{}
)

// thereSh prints, for each path given, 1 where it is a folder and 0 where
// not; ~ and ~/ are the login's home.
const thereSh = `for p in "$@"; do case $p in "~") p=$HOME ;; "~/"*) p=$HOME/${p#"~/"} ;; esac; if [ -d "$p" ]; then echo 1; else echo 0; fi; done; exit 0`

// libFolders is a library's folder (its source, "" for an index connected
// as it is) and its index, as the Studio recorded them.
func libFolders(d *libraries.UserDef) (folder, index string) {
	index = deref(d.IndexRoot)
	if d.Existing == nil || !*d.Existing {
		folder = spaceRoot(d)
		if folder == "" {
			folder = d.SourceDir
		}
	}
	return folder, index
}

// checked is whether a library's folders are looked for: one that was
// built and is not being built now, on a system with a shell.
func checked(d *libraries.UserDef) bool {
	if d.Shell != nil && !*d.Shell {
		return false
	}
	switch d.State {
	case "building", "updating", "queued", "pending":
		return false
	}
	return d.BuiltAt != nil || (d.Existing != nil && *d.Existing)
}

func (m *Module) there(r *http.Request, w who, _ *jsonv.Object) (any, error) {
	owner := w.owner()
	if owner == "" {
		return jsonv.NewObject("gone", []any{}), nil
	}
	ck := owner + "|" + remote.KeyID(m.keyOf(w, owner))
	thereMu.Lock()
	if c, ok := thereCache[ck]; ok && time.Since(c.at) < thereKept && r.URL.Query().Get("fresh") == "" {
		thereMu.Unlock()
		return jsonv.NewObject("gone", c.val), nil
	}
	thereMu.Unlock()
	type ask struct {
		site, key string
		defs      []libraries.UserDef
	}
	by := map[string]*ask{}
	var order []string
	for _, d := range m.load(owner) {
		if !checked(&d) {
			continue
		}
		site, key, err := m.sessionOf(w, owner, &d)
		if err != nil {
			continue
		}
		k := site + "|" + remote.KeyID(key)
		if by[k] == nil {
			by[k] = &ask{site: site, key: key}
			order = append(order, k)
		}
		by[k].defs = append(by[k].defs, d)
	}
	gone := []any{}
	for _, k := range order {
		a := by[k]
		gone = append(gone, m.goneOn(r.Context(), a.site, a.key, a.defs)...)
	}
	thereMu.Lock()
	thereCache[ck] = thereSeen{time.Now(), gone}
	thereMu.Unlock()
	return jsonv.NewObject("gone", gone), nil
}

// goneOn asks site, over a session of key's, for the folders of defs, and
// says of each library that lost one which, in one line.
func (m *Module) goneOn(ctx context.Context, site, key string, defs []libraries.UserDef) []any {
	args := []string{"sh", "-c", thereSh, "_"}
	for _, d := range defs {
		f, i := libFolders(&d)
		args = append(args, orRoot(f), orRoot(i))
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	res, err := m.Pool.Run(ctx, site, key, args, 30*time.Second)
	if err != nil || res.Code != 0 {
		return nil
	}
	seen := strings.Fields(res.Stdout)
	if len(seen) != 2*len(defs) {
		return nil
	}
	var where *cloudhome.Where
	out := []any{}
	for n, d := range defs {
		folder, index := libFolders(&d)
		folderGone := folder != "" && seen[2*n] == "0"
		indexGone := index != "" && seen[2*n+1] == "0"
		if !folderGone && !indexGone {
			continue
		}
		if where == nil && !d.IsSSH() {
			w := whereOf(m.cloudHomeOf(ctx, site, key))
			where = &w
		}
		machine := remote.ShortName(d.Site)
		if d.IsSSH() {
			machine = deref(d.Destination)
		}
		out = append(out, jsonv.NewObject("id", d.ID, "folderGone", folderGone, "indexGone", indexGone,
			"line", goneLine(&d, machine, folder, index, folderGone, indexGone, where)))
	}
	return out
}

// goneLine is a library card's line for a folder or an index that is gone.
func goneLine(d *libraries.UserDef, machine, folder, index string, folderGone, indexGone bool, w *cloudhome.Where) string {
	var s string
	switch {
	case folderGone && indexGone:
		s = folder + " on " + machine + " is gone, and so is its index."
	case folderGone:
		s = folder + " on " + machine + " is gone. Search finds what its index still holds."
	default:
		s = "Its index " + index + " on " + machine + " is gone."
	}
	if (folderGone && w.AtRisk(folder)) || (indexGone && w.AtRisk(index)) {
		s += " " + cloudhome.Fate(machine)
	}
	switch {
	case indexGone && !folderGone && IndexFolder(d) != "":
		s += " Rebuild makes it again from the folder."
	case folderGone:
		s += " Remove it from the list, or rebuild it once the folder is back."
	default:
		s += " Remove it from the list, or connect the index again where it is now."
	}
	return s
}

// orRoot is p, or / (always there) for none.
func orRoot(p string) string {
	if p == "" {
		return "/"
	}
	return p
}
