package userlibs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
// systems, which have lost their folder or their index (a cloud cluster
// destroyed and started again has a new home, without them), and which
// have one that is there but cannot be read now. Each system is asked
// once, over the person's session, for every folder of theirs there; the
// answer is kept a little while, and ?fresh=1 looks again. A library in
// the list is one the Studio knew, so a folder is gone only where the
// folder above it can be read and does not have it; one that cannot be
// looked at, for its permissions or a mount that does not open, is not
// gone, and each card says which in one line. Each library of a system
// that cannot be asked (the sign-in refused, no answer, a time limit) is
// said to be out of reach, with why (unreached).
//
// Each ask of a system where no session is open is a try to sign in, and
// some places lock an account or an address after a few refused ones. So
// one that could not be asked, or whose library a search just failed to
// reach for that reason, is not asked again, fresh or not, until the
// person does what says to: ?try= names libraries of theirs whose Check
// was pressed or whose search went through (a search noted as going
// through, or a Check that passed, counts the same). Only such an ask is
// a person's act to the pool (remote.Act), which otherwise tries no system
// that could not be reached. The systems are asked side by side, at most
// thereAtOnce at a time, and an ask of a system while one is under way
// waits for that one's answer.

// thereKept is how long what was found is kept, and thereAtOnce how many
// systems are asked at once.
const (
	thereKept   = 2 * time.Minute
	thereAtOnce = 4
)

// thereHost is what is known of one system, as one person's key reaches
// it: its last answer (val, at) or why it could not be asked (failed,
// since at; own where the pool reached it, so the ask itself failed: a time
// limit, a command that ended with an error), and the ask under way, if one
// is. of has the libraries looked at since the server started; one found
// gone leaves it when a failure takes val away.
type thereHost struct {
	at     time.Time
	of     map[string]bool
	val    []any
	failed error
	own    bool
	run    *thereRun
}

// thereRun is an ask of a system under way; done closes once val and
// failed are set.
type thereRun struct {
	done   chan struct{}
	val    []any
	failed error
}

// thereHosts is what is known of each system, under thereMu, shared by
// every window and person's request.
var (
	thereMu    sync.Mutex
	thereHosts = map[string]*thereHost{}
)

// thereSh prints the account it runs as, then for each path given one line:
//
//   - d: a folder the account can read;
//   - u<TAB>dir: there or not, it cannot be told: dir, the path itself or
//     the nearest folder above it that is there, does not let the account
//     read or go into it;
//   - s<TAB>entry: entry, the path or a folder above it, is listed in the
//     folder that has it but does not open (a stale network mount, a link
//     to nothing);
//   - g: gone: the nearest folder above it that is there can be read and
//     does not have the next folder on the way, or the path is there and
//     is not a folder.
//
// ~ and ~/ are the login's home; every other path is absolute, so none
// is taken for an option.
const thereSh = `id -un 2>/dev/null || echo "?"
for p in "$@"; do
case $p in "~") p=$HOME ;; "~/"*) p=$HOME/${p#"~/"} ;; esac
if [ -d "$p" ]; then
  if [ -r "$p" ] && [ -x "$p" ]; then echo d; else printf 'u\t%s\n' "$p"; fi
  continue
fi
if [ -e "$p" ] || [ -L "$p" ]; then echo g; continue; fi
q=$p
while :; do c=$q; q=$(dirname "$q"); if [ -e "$q" ] || [ "$q" = "$c" ]; then break; fi; done
if [ -d "$q" ] && [ -r "$q" ] && [ -x "$q" ]; then
  if ls -1A "$q" 2>/dev/null | grep -Fxq -e "$(basename "$c")"; then printf 's\t%s\n' "$c"; else echo g; fi
else printf 'u\t%s\n' "$q"; fi
done
exit 0`

// thereState is what thereSh said of one path: its kind (d, u, s or g) and
// the folder it names, for u and s.
type thereState struct {
	kind byte
	at   string
}

func (t thereState) gone() bool   { return t.kind == 'g' }
func (t thereState) unread() bool { return t.kind == 'u' || t.kind == 's' }

// parseThere reads thereSh's answer for n paths: the account and each
// path's state; ok false where it is not that.
func parseThere(out string, n int) (account string, states []thereState, ok bool) {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != n+1 {
		return "", nil, false
	}
	for _, l := range lines[1:] {
		kind, at, _ := strings.Cut(l, "\t")
		if len(kind) != 1 || !strings.Contains("dusg", kind) || (at == "") != (kind == "d" || kind == "g") {
			return "", nil, false
		}
		states = append(states, thereState{kind[0], at})
	}
	return strings.TrimSpace(lines[0]), states, true
}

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
	q := r.URL.Query()
	fresh := q.Get("fresh") != ""
	try := map[string]bool{}
	for _, id := range strings.Split(q.Get("try"), ",") {
		try[id] = id != ""
	}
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
	vals := make([][]any, len(order))
	var wg sync.WaitGroup
	for n, k := range order {
		a := by[k]
		tried := false
		for _, d := range a.defs {
			tried = tried || try[d.ID]
		}
		reached, refused := m.searchesHeard(owner, a.defs)
		// Only an ask for a library whose Check was pressed or whose
		// search went through is the person's act.
		var act time.Time
		if at, ok := remote.ActOf(r.Context()); ok && tried {
			act = at
		}
		run, val, failed := m.thereFor(owner+"|"+k, fresh, tried, act, reached, refused, a.site, a.key, a.defs)
		if run == nil {
			vals[n] = m.thereSaid(a.site, a.key, a.defs, val, failed)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-run.done:
			case <-r.Context().Done():
				return
			}
			vals[n] = m.thereSaid(a.site, a.key, a.defs, run.val, run.failed)
		}()
	}
	wg.Wait()
	gone := []any{}
	for _, v := range vals {
		gone = append(gone, v...)
	}
	return jsonv.NewObject("gone", gone), nil
}

// searchesHeard are the last searches noted of defs, one person's
// libraries on one system: one that went through (a folder left out or
// not), or a Check that passed, reached it; one that failed to reach it
// tried to sign in there. Zero where none was.
func (m *Module) searchesHeard(owner string, defs []libraries.UserDef) (reached, refused time.Time) {
	if m.eng == nil || m.eng.Reg == nil {
		return
	}
	for _, d := range defs {
		at, said, ok := m.eng.Reg.SearchHeard(libraries.RemoteRootOf(owner, d.ID))
		switch {
		case !ok:
		case said == nil || said.Partial:
			reached = later(reached, at)
		case libraries.Unreached(said.Reason):
			refused = later(refused, at)
		}
	}
	return
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// thereSlots holds the asks of systems under way, thereAtOnce at most.
var thereSlots = make(chan struct{}, thereAtOnce)

// thereFor is what is said of the system at hk (owner|site|key id) now:
// its last answer, why it could not be asked where nothing says to try it
// again (failed), or the ask of it under way (run), started here where
// none was. fresh asks again where it was asked; tried, a library of it
// whose Check was pressed or whose search went through, tries a system
// that could not be asked, as the person's act begun at act (zero for
// none). reached and refused are the last searches of its libraries that
// reached it and that failed to sign in there.
func (m *Module) thereFor(hk string, fresh, tried bool, act, reached, refused time.Time, site, key string, defs []libraries.UserDef) (*thereRun, []any, error) {
	thereMu.Lock()
	defer thereMu.Unlock()
	h := thereHosts[hk]
	if h == nil {
		h = &thereHost{}
		thereHosts[hk] = h
	}
	if h.run != nil {
		return h.run, nil, nil
	}
	// A search that failed to sign in since the last ask was a try.
	if refused.After(h.at) {
		why, _ := m.Pool.Unreached(site, key)
		if why == nil {
			why = errNotReached
		}
		h.fail(refused, why, false)
	}
	if h.failed != nil {
		if !tried && !reached.After(h.at) {
			return nil, nil, h.failed
		}
	} else if !fresh && !h.at.IsZero() && time.Since(h.at) < thereKept {
		return nil, h.val, nil
	}
	run := &thereRun{done: make(chan struct{})}
	h.run = run
	// The ask goes on if the request that started it ends: another may
	// be waiting for it, and its answer is kept. It reads only its own
	// copies of site, key and defs, and the pool, which outlives it.
	ctx := context.Background()
	if !act.IsZero() {
		ctx = remote.Act(ctx, act)
	}
	go func() {
		thereSlots <- struct{}{}
		val, read, failed := m.goneOn(ctx, site, key, defs)
		<-thereSlots
		thereMu.Lock()
		run.val, run.failed = val, failed
		h.run = nil
		changed := h.told(m.Pool, site, key, defs, val, read, failed)
		thereMu.Unlock()
		if changed {
			m.tellKnown()
		}
		close(run.done)
	}()
	return run, nil, nil
}

// told keeps what an ask of defs just came to (goneOn), under thereMu, and
// says whether that is another thing than the last one did.
func (h *thereHost) told(pool *remote.Pool, site, key string, defs []libraries.UserDef, val []any, read bool, failed error) (changed bool) {
	was := h.sum()
	defer func() { changed = h.sum() != was }()
	if failed != nil {
		_, unreached := pool.Unreached(site, key)
		h.fail(time.Now(), failed, !unreached)
		return changed
	}
	h.at, h.val, h.failed, h.own = time.Now(), val, nil, false
	of := map[string]bool{}
	for id := range h.of {
		of[id] = true
	}
	for _, d := range defs {
		of[d.ID] = read
	}
	h.of = of
	return changed
}

// sum is what the answer comes to, to compare.
func (h *thereHost) sum() string {
	val, _ := json.Marshal(h.val)
	return fmt.Sprint(string(val), h.of, h.failed)
}

// fail keeps why the system could not be asked, since at. What was found
// well before stays looked at; what was gone is looked for again.
func (h *thereHost) fail(at time.Time, why error, own bool) {
	of := map[string]bool{}
	for id, looked := range h.of {
		of[id] = looked
	}
	for _, v := range h.val {
		if o, ok := v.(*jsonv.Object); ok {
			if id, _ := o.Get("id"); id != nil {
				delete(of, fmt.Sprint(id))
			}
		}
	}
	h.at, h.of, h.val, h.failed, h.own = at, of, nil, why, own
}

// lookOnce looks at owner's libraries on site, reached with key, as there
// does, where nothing has since the server started, or where the last ask
// failed and the system is reached again: what was recorded of them before
// says nothing of an index deleted meanwhile. It is one short
// command for all of them, run after a warm-up, over the connection that
// one found open or opened, so it adds no try to sign in. A system that
// could not be reached is left alone for as long as the pool says so, and
// an ask that failed though the system was reached is made again only once
// a search there has gone through since, as the cards' own is. The ask it
// started, or found under way, is returned, nil for none.
func (m *Module) lookOnce(w who, owner, site, key string) *thereRun {
	var defs []libraries.UserDef
	for _, d := range m.load(owner) {
		if !checked(&d) {
			continue
		}
		if s, k, err := m.sessionOf(w, owner, &d); err == nil && s == site && remote.KeyID(k) == remote.KeyID(key) {
			defs = append(defs, d)
		}
	}
	if _, unreached := m.Pool.Unreached(site, key); unreached || len(defs) == 0 {
		return nil
	}
	reached, _ := m.searchesHeard(owner, defs)
	hk := owner + "|" + site + "|" + remote.KeyID(key)
	thereMu.Lock()
	h := thereHosts[hk]
	again := h != nil && h.run == nil && h.failed != nil && (!h.own || reached.After(h.at))
	asked := h != nil && (h.run != nil || !h.at.IsZero()) && !again
	thereMu.Unlock()
	if asked {
		return nil
	}
	// tried, with no act: the ask stays the Studio's own to the pool.
	run, _, _ := m.thereFor(hk, false, again, time.Time{}, time.Time{}, time.Time{}, site, key, defs)
	return run
}

// errNotReached is why a system could not be asked where nothing more is
// known.
var errNotReached = errors.New("it could not be reached")

// thereSaid is what the cards of defs, all on site with key, are told:
// val, what the system said, or each one out of reach, where it could not
// be asked (failed).
func (m *Module) thereSaid(site, key string, defs []libraries.UserDef, val []any, failed error) []any {
	if failed == nil {
		return val
	}
	out := make([]any, 0, len(defs))
	for _, d := range defs {
		machine := remote.ShortName(d.Site)
		if d.IsSSH() {
			machine = deref(d.Destination)
		}
		kind, line := unreachedLine(machine, site, failed)
		out = append(out, jsonv.NewObject("id", d.ID, "folderGone", false, "indexGone", false, "unreached", kind, "line", line))
	}
	return out
}

// unreachedLine is a card's kind ("sign-in" or "answer") and line for a
// system that could not be asked, with why.
func unreachedLine(machine, site string, why error) (kind, line string) {
	said := strings.TrimSpace(why.Error())
	if libraries.SignInRefused(said) {
		return "sign-in", machine + " refused the sign-in over ssh (" + strings.TrimSuffix(said, ".") + "). The Studio does not sign in there again by itself: press Check once the sign-in works, or run " + strings.Join(remote.ShellFor(site), " ") + " in a terminal to see why."
	}
	return "answer", machine + " could not be reached (" + strings.TrimSuffix(said, ".") + "). Press Check once it is up."
}

// goneOn asks site, over a session of key's, for the folders of defs, and
// says of each library that lost one which, in one line; failed is why
// the system could not be asked (the sign-in refused, no answer, the time
// limit), nil for one that answered, whatever it said; read is whether its
// answer could be read.
func (m *Module) goneOn(ctx context.Context, site, key string, defs []libraries.UserDef) (gone []any, read bool, failed error) {
	args := []string{"sh", "-c", thereSh, "_"}
	for _, d := range defs {
		f, i := libFolders(&d)
		args = append(args, orRoot(f), orRoot(i))
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	res, err := m.Pool.Run(ctx, site, key, args, 30*time.Second)
	if err != nil {
		return nil, false, err
	}
	if res.Code != 0 {
		why := lastLine(res.Stderr)
		if why == "" {
			why = fmt.Sprintf("the check ended with code %d", res.Code)
		}
		return nil, false, errors.New(why)
	}
	account, seen, ok := parseThere(res.Stdout, 2*len(defs))
	if !ok {
		return nil, false, nil
	}
	var where *cloudhome.Where
	out := []any{}
	for n, d := range defs {
		folder, index := libFolders(&d)
		var f, i thereState
		if folder != "" {
			f = seen[2*n]
		}
		if index != "" {
			i = seen[2*n+1]
		}
		if !f.gone() && !i.gone() && !f.unread() && !i.unread() {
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
		out = append(out, jsonv.NewObject("id", d.ID, "folderGone", f.gone(), "indexGone", i.gone(),
			"folderUnread", f.unread(), "indexUnread", i.unread(),
			"line", thereLine(&d, machine, account, folder, index, f, i, where)))
	}
	return out, true, nil
}

// thereLine is a library card's line for its folder (f) and its index (i)
// where one is gone or cannot be read now: what cannot be read, as whom
// and why, then what is gone (goneLine). Rebuild is not offered for an
// index whose folder cannot be read.
func thereLine(d *libraries.UserDef, machine, account, folder, index string, f, i thereState, w *cloudhome.Where) string {
	var parts []string
	switch {
	case f.unread() && i.unread() && f == i:
		parts = append(parts, unreadLine("Its folder "+folder+" and its index "+index, machine, account, f))
	default:
		if f.unread() {
			parts = append(parts, unreadLine("Its folder "+folder, machine, account, f))
		}
		if i.unread() {
			parts = append(parts, unreadLine("Its index "+index, machine, account, i))
		}
	}
	switch {
	case i.gone() && f.unread():
		parts = append(parts, "Its index "+index+" on "+machine+" is gone; once the folder can be read, Rebuild makes it again.")
	case f.gone() || i.gone():
		parts = append(parts, goneLine(d, machine, folder, index, f.gone(), i.gone(), w))
	}
	return strings.Join(parts, " ")
}

// unreadLine says what cannot be read (what, on machine) and why: as
// account, the folder the state names does not let it in, or is listed
// but does not open.
func unreadLine(what, machine, account string, t thereState) string {
	as := ""
	if account != "" && account != "?" {
		as = " as " + account
	}
	if t.kind == 's' {
		return what + " on " + machine + " cannot be opened" + as + ": " + t.at + " is listed in the folder above it but does not open, as a network mount that went stale or a link to nothing does. It is not gone; press Check once it opens again."
	}
	return what + " on " + machine + " cannot be read" + as + ": " + t.at + " does not let that account in. It is not gone; give the account access again, then press Check."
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
