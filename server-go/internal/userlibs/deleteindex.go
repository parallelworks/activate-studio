package userlibs

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Remove can delete the index the Studio built of a library on a remote
// system: over the session, as the person, before it is taken off the list.
// Only what a build writes in the index folder goes (the index tree, its
// record .studio-index.json, its caches and spare copies), then the folder
// itself where nothing else is left in it. The folder that was indexed is
// never touched, nor an index connected as it is.

// IndexFolder is the folder of the index the Studio built for d on its
// system, "" for an index it only reads (connected as it is).
func IndexFolder(d *libraries.UserDef) string {
	if d.Build != nil {
		return d.Build.IndexDir
	}
	if d.IsSSH() || (d.Existing != nil && *d.Existing) {
		return ""
	}
	// Built on a cluster by the index workflow: <index dir>/<name of the
	// folder> (deploy/gufi-index.yaml).
	if root := deref(d.IndexRoot); strings.HasPrefix(root, "/") {
		return path.Dir(root)
	}
	return ""
}

// indexDeleteSh deletes the index the Studio wrote in $1, which indexed $2,
// and says what it did: deleted, kept (the folder holds other files, which
// stay), gone (nothing there), or why not: refused (the folder is /, home,
// or the indexed folder, inside it or around it), foreign (no index the
// Studio wrote), notdir. A folder inside the indexed one is the Studio's
// where it is in a .activate-studio there, which the index leaves out.
// What says the Studio wrote it is its record, or the mark a build leaves
// until it has one (build_run.sh); only under the Studio's own folder at
// home is one with neither taken for its own.
const indexDeleteSh = `idx=$1 src=$2
[ -e "$idx" ] || [ -L "$idx" ] || { echo gone; exit 0; }
[ -d "$idx" ] && [ ! -L "$idx" ] || { echo notdir; exit 0; }
real=$(cd -P -- "$idx" 2>/dev/null && pwd -P) || { echo notdir; exit 0; }
home=$(cd ~ 2>/dev/null && pwd -P)
case "$real" in /|"$home") echo refused; exit 0 ;; esac
for s in "$src" "$(cd -P -- "$src" 2>/dev/null && pwd -P)"; do
  [ -n "$s" ] || continue
  case "$real/" in "${s%/}/"*)
    case "${real#"${s%/}"}" in */.activate-studio/?*) ;; *) echo refused; exit 0 ;; esac ;;
  esac
  case "${s%/}/" in "$real/"*) echo refused; exit 0 ;; esac
done
if [ ! -f "$real/.studio-index.json" ] && [ ! -f "$real/.studio-index-of" ]; then
  case "$real" in "$home"/.activate-studio/indexes/?*) ;; *) echo foreign; exit 0 ;; esac
fi
for t in "$real"/*; do
  [ -d "$t" ] && [ ! -L "$t" ] && [ -f "$t/db.db" ] && rm -rf -- "$t"
done
rm -rf -- "$real/.studio-index.json" "$real/.studio-index.json.tmp" "$real/.studio-index-of" "$real/.build" "$real"/.build-* "$real/.old" "$real"/.old-* \
  "$real/.extract" "$real/.embed-cache.db" "$real/.extdb" "$real/.parking" "$real/.skip" "$real/.update.log"
rmdir -- "$real" 2>/dev/null
# The Studio's own folder on shared storage goes with its last index.
up=${real%/*}
case "$up" in "$home"/*) ;; */.activate-studio/indexes) rmdir -- "$up" "${up%/*}" 2>/dev/null ;; esac
if [ -d "$real" ]; then echo kept; else echo deleted; fi
exit 0`

// deleteIndex deletes the index the Studio built for the person's library
// id, and says what became of its folder: deleted, kept or gone. The
// library stays listed when it cannot.
func (m *Module) deleteIndex(ctx context.Context, w who, id string) (string, error) {
	owner := w.owner()
	if owner == "" {
		return "", apierr.New(404, "no such library")
	}
	d := find(m.load(owner), id)
	if d == nil {
		return "", apierr.New(404, "no such library")
	}
	folder := IndexFolder(d)
	if folder == "" {
		return "", apierr.New(409, "%s is an index the Studio only reads, so Remove leaves it where it is.", d.Label)
	}
	if d.State == "building" || d.State == "updating" {
		return "", apierr.New(409, "%s is being built. Wait for the build to finish, then remove it with its index.", d.Label)
	}
	site, key, err := m.sessionOf(w, owner, d)
	if err != nil {
		return "", err
	}
	src := spaceRoot(d)
	if src == "" {
		src = d.SourceDir
	}
	name := remote.SiteName(d.Site)
	if d.IsSSH() {
		name = deref(d.Destination)
	}
	r, err := m.Pool.Run(ctx, site, key, []string{"sh", "-c", indexDeleteSh, "_", folder, src}, 5*time.Minute)
	if err != nil {
		return "", m.sessionErr(name, key, err)
	}
	switch out := strings.TrimSpace(r.Stdout); out {
	case "deleted", "kept", "gone":
		return out, nil
	case "refused":
		return "", apierr.New(409, "The index of %s was not deleted: %s is not a folder of its own, apart from the folder it indexes. Remove it without deleting the index.", d.Label, folder)
	case "foreign":
		return "", apierr.New(409, "The index of %s was not deleted: %s holds no index the Studio wrote. Remove it without deleting the index.", d.Label, folder)
	case "notdir":
		return "", apierr.New(409, "The index of %s was not deleted: %s is not a folder. Remove it without deleting the index.", d.Label, folder)
	default:
		return "", apierr.New(502, "The index of %s could not be deleted on %s: %s", d.Label, name, strings.TrimSpace(r.Stderr+" "+out))
	}
}
