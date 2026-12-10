package userlibs

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Where the Studio's defaults go on another computer (docs/LIBRARIES.md,
// Libraries on other systems): where it has a /shared, in the person's
// folder there, /shared/<account>, made where it is not there; else, or
// where they cannot make that folder or keep one in it to themselves, under
// home. My library is studio in it, and an index goes in the Studio's own
// folder in it, .activate-studio, mode 700.

// sharedTop is the folder a computer's shared storage is on (tests give
// another).
var sharedTop = "/shared"

// ownDir is the Studio's own folder, under home or on shared storage.
const ownDir = ".activate-studio"

// placeSh prints place=, the person's folder in $1, where they have one or
// can make it, and can keep a folder in it to themselves: one made there
// stays mode 700, which a bucket or a share whose modes are fixed does not
// keep. What it makes to find out is removed. $2 is a folder of GUFI's: it
// prints leaves=1 where gufi_dir2index can leave a folder out by its name,
// as the Studio's own does, which is put there where there is none yet.
const placeSh = `umask 077
if [ -n "$2" ]; then
  if [ ! -x "$2/gufi_dir2index" ] || "$2/gufi_dir2index" --help 2>&1 | grep -q -e --skip-file; then echo leaves=1; fi
fi
u=$(id -un 2>/dev/null); d="$1/$u"; a="$d/` + ownDir + `"; t="$d/.studio-try-$$"; made= ok=
[ -d "$1" ] && case "$u" in ''|.|..|*/*) false ;; esac || exit 0
[ -e "$d" ] || { mkdir -- "$d" 2>/dev/null && made=1; }
mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1" 2>/dev/null; }
mine() { [ -d "$1" ] && [ ! -L "$1" ] && [ -O "$1" ] && [ -w "$1" ] && [ -x "$1" ]; }
if [ -d "$d" ] && [ -O "$d" ] && [ -w "$d" ] && { { [ ! -e "$a" ] && [ ! -L "$a" ]; } || mine "$a"; }; then
  mkdir -- "$t" 2>/dev/null && chmod 700 -- "$t" 2>/dev/null && mine "$t" && case "$(mode "$t")" in *00) ;; *) false ;; esac && ok=1
  rmdir -- "$t" 2>/dev/null
fi
[ -n "$made" ] && rmdir -- "$d" 2>/dev/null
[ -n "$ok" ] && printf 'place=%s\n' "$d"
exit 0`

// leftOutIn is whether idx, a folder inside the folder src, is left out of
// src's index: it is in a folder named .activate-studio there, a name
// gufi_dir2index is told to pass over.
func leftOutIn(idx, src string) bool {
	rel, ok := strings.CutPrefix(idx, strings.TrimRight(src, "/")+"/")
	if !ok {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ownDir {
			return true
		}
	}
	return false
}

// indexPlaces is what a host says of where the index of a folder may go.
type indexPlaces struct {
	// Dir is the folder the Studio's own goes in: the person's in /shared,
	// or their home.
	Dir string
	// Leaves: gufi_dir2index there can leave a folder out.
	Leaves bool
}

// placesFor asks the host where the index of the folder source may go,
// with the GUFI in bin; home where it does not say.
func placesFor(run runFn, bin, home, source string) indexPlaces {
	out := indexPlaces{Dir: home}
	r := run([]string{"sh", "-c", placeSh, "_", sharedTop, bin}, 0)
	if r.Code != 0 {
		return out
	}
	kv := keyValues(r.Stdout)
	out.Leaves = kv["leaves"] == "1"
	d := kv["place"]
	if !strings.HasPrefix(d, "/") || inside(source, d+"/"+ownDir) || (inside(defaultIndexDir(d, source), source) && !out.Leaves) {
		return out
	}
	out.Dir = d
	return out
}

// SuggestedSpace is the folder My library is made of by default, where
// there is no /shared.
const SuggestedSpace = "~/studio"

// suggestedSpace is the folder a space on site is made of by default.
func (m *Module) suggestedSpace(ctx context.Context, site, key string) (string, error) {
	r, err := m.Pool.Run(ctx, site, key, []string{"sh", "-c", placeSh, "_", sharedTop, ""}, 40*time.Second)
	if err != nil {
		return "", err
	}
	if d := keyValues(r.Stdout)["place"]; strings.HasPrefix(d, "/") {
		return d + "/studio", nil
	}
	return SuggestedSpace, nil
}

// spaceDefault answers GET /api/user-libraries/space/folder?cluster=: the
// folder My library is made of there by default.
func (m *Module) spaceDefault(r *http.Request, w who, _ *jsonv.Object) (any, error) {
	b := jsonv.NewObject()
	if c := r.URL.Query().Get("cluster"); c != "" {
		b.Set("cluster", c)
	}
	t, err := m.spaceSession(w, b)
	if err != nil {
		return nil, err
	}
	folder, err := m.suggestedSpace(r.Context(), t.site, t.key)
	if err != nil {
		return nil, m.reachErr(r.Context(), t, err)
	}
	return jsonv.NewObject("folder", folder), nil
}

// gufiFor is the folder of the GUFI a library built over the session is
// built and searched with: bin, or where that is not there any more (it was
// under a home that was lost) the Studio's own, sent again, or one
// installed there. One installed there is not taken for a folder written as
// the person (space): what runs as them is the Studio's own.
func (m *Module) gufiFor(ctx context.Context, site, key, bin string, space bool) (string, error) {
	if bin == "" {
		return bin, nil
	}
	r, err := m.Pool.Run(ctx, site, key, []string{"sh", "-c", `[ -x "$1/gufi_query" ] && [ -x "$1/gufi_dir2index" ] && echo there=1
printf 'platform=%s\nhome=%s\n' "$(uname -sm)" "$HOME"`, "_", bin}, 60*time.Second)
	if err != nil {
		return "", m.sessionErr(remote.SiteName(site), key, err)
	}
	kv := keyValues(r.Stdout)
	home := kv["home"]
	if kv["there"] == "1" || !strings.HasPrefix(home, "/") {
		return bin, nil
	}
	if _, version := m.gufiBundle(); version != "" && bundleRuns(kv["platform"]) {
		if err := m.sendGufi(ctx, site, key); err != nil {
			return "", err
		}
		return strings.TrimRight(home, "/") + "/" + ownDir + "/gufi/" + version + "/bin", nil
	}
	h := probeHost{Site: site, Key: key, Name: remote.SiteName(site)}
	if space {
		return "", apierr.New(409, "The GUFI in %s on %s is gone, and the Studio has none to put there.", bin, h.Name)
	}
	var steps []step
	g := m.gufiStep(h, m.runner(ctx, h), &steps, nil, home, strings.HasPrefix(kv["platform"], "Darwin"), true)
	if !g.Ran {
		return "", apierr.New(409, "%s", steps[len(steps)-1].Detail)
	}
	return g.Bin, nil
}

// gufiBack puts the Studio's GUFI back on site where it was lost with
// home, for owner's libraries there that are searched with it: one whose
// index is on shared storage is still there.
func (m *Module) gufiBack(ctx context.Context, owner, site, key string) {
	bins := map[string]bool{}
	on := func(d *libraries.UserDef) bool {
		at := d.Site
		if d.IsSSH() {
			at = sshSiteOf(d)
		}
		return at == site && d.Build != nil && strings.Contains(deref(d.GufiBin), "/"+ownDir+"/gufi/")
	}
	for _, d := range m.load(owner) {
		if on(&d) {
			bins[*d.GufiBin] = true
		}
	}
	for was := range bins {
		bin, err := m.gufiFor(ctx, site, key, was, true)
		if err != nil || bin == was {
			continue
		}
		for _, d := range m.load(owner) {
			if !on(&d) || *d.GufiBin != was {
				continue
			}
			m.update(owner, d.ID, func(x *libraries.UserDef) {
				b := *x.Build
				b.GufiBin = bin
				x.GufiBin, x.Build = &bin, &b
			})
		}
	}
}
