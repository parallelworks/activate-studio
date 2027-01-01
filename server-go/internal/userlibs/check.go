package userlibs

import (
	"context"
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// check is POST /api/user-libraries/{id}/check, a Check on the card of a
// library on another computer: its computer asked again, as the person's
// act, and nothing changed. A library connected as it is is tested again,
// as refresh does. For the others the computer is asked whether the
// folders and indexes of the person's libraries there are there and can
// be read. One that answers clears what the last search of each library
// there was told where the computer was the cause (the sign-in refused,
// no answer), and this library's own where its folders are there; one
// that does not answers 502 with its card's line.
func (m *Module) check(r *http.Request, w who, _ *jsonv.Object) (any, error) {
	owner := w.owner()
	var d *libraries.UserDef
	if owner != "" {
		d = find(m.load(owner), r.PathValue("id"))
	}
	if d == nil {
		return nil, apierr.New(404, "no such library")
	}
	if d.Build == nil && (d.IsSSH() || (d.Existing != nil && *d.Existing)) {
		next, err := m.recheckExisting(r.Context(), w, owner, d)
		if err != nil {
			return nil, err
		}
		return m.public(owner, next, 0), nil
	}
	site, key, err := m.sessionOf(w, owner, d)
	if err != nil {
		return nil, err
	}
	return onItsOwn(r.Context(), func(ctx context.Context) (any, error) {
		return m.checkThere(ctx, w, owner, d, site, key)
	})
}

// onItsOwn runs ask, which a person's request asks of a computer, on a
// context of its own that tries as the request would (remote.Carry): it
// goes on where the page is reloaded or closed meanwhile, as others wait
// for it and what it finds is kept, and "context canceled" says nothing of
// the computer. Each command it runs has its own time limit. The request
// waits for it until it is cut off itself.
func onItsOwn[T any](req context.Context, ask func(ctx context.Context) (T, error)) (T, error) {
	type said struct {
		val T
		err error
	}
	done := make(chan said, 1)
	go func() {
		val, err := ask(remote.Carry(context.Background(), req))
		done <- said{val, err}
	}()
	select {
	case s := <-done:
		return s.val, s.err
	case <-req.Done():
		var none T
		return none, req.Err()
	}
}

// checkThere is check for a library built on site, reached with key.
func (m *Module) checkThere(ctx context.Context, w who, owner string, d *libraries.UserDef, site, key string) (any, error) {
	defer m.checkBegins(owner, d.ID)()
	defs := m.onSameComputer(w, owner, d, site, key)
	val, failed := m.askThere(ctx, owner+"|"+site+"|"+remote.KeyID(key), site, key, defs)
	if failed != nil {
		_, line := unreachedLine(machineOf(d), site, failed)
		return nil, apierr.New(502, "%s", line)
	}
	m.computerWorks(owner, defs)
	mine := false
	for _, g := range val {
		if o, ok := g.(*jsonv.Object); ok {
			if id, _ := o.Get("id"); id == d.ID {
				mine = true
			}
		}
	}
	if !mine {
		m.searchWorks(owner, d.ID)
	}
	return jsonv.NewObject("id", d.ID, "gone", val), nil
}

// onSameComputer is d and the person's other libraries reached at site
// with key: the same computer and account.
func (m *Module) onSameComputer(w who, owner string, d *libraries.UserDef, site, key string) []libraries.UserDef {
	defs := []libraries.UserDef{*d}
	for _, x := range m.load(owner) {
		if x.ID == d.ID || !checked(&x) {
			continue
		}
		s, k, err := m.sessionOf(w, owner, &x)
		if err == nil && s == site && remote.KeyID(k) == remote.KeyID(key) {
			defs = append(defs, x)
		}
	}
	return defs
}

// computerWorks clears what the last search of each of defs was told
// where the computer was the cause: it answers now. It says whether any
// was.
func (m *Module) computerWorks(owner string, defs []libraries.UserDef) (cleared bool) {
	if m.eng == nil || m.eng.Reg == nil {
		return false
	}
	for _, d := range defs {
		root := libraries.RemoteRootOf(owner, d.ID)
		if _, said, ok := m.eng.Reg.SearchHeard(root); ok && said != nil && libraries.Unreached(said.Reason) {
			m.eng.Reg.ComputerWorks(root)
			cleared = true
		}
	}
	return cleared
}

// askThere is goneOn for a Check, kept for the next look at the cards. It is
// the ask under way there while it runs, unless one is: what else would look
// (reachedAgain, as this one signs in) takes its answer.
func (m *Module) askThere(ctx context.Context, hk, site, key string, defs []libraries.UserDef) ([]any, error) {
	run := &thereRun{done: make(chan struct{})}
	thereMu.Lock()
	h := thereHosts[hk]
	if h == nil {
		h = &thereHost{}
		thereHosts[hk] = h
	}
	if h.run == nil {
		h.run = run
	}
	thereMu.Unlock()
	val, read, failed := m.goneOn(ctx, site, key, defs)
	changed := false
	thereMu.Lock()
	if h.run == run {
		run.val, run.failed = val, failed
		h.run = nil
		changed = h.told(m.Pool, site, key, defs, val, read, failed)
	}
	thereMu.Unlock()
	if changed {
		m.tellKnown()
	}
	close(run.done)
	return val, failed
}

// checksNow counts the Checks under way of each library, by its root as the
// registry has it, under thereMu.
var checksNow = map[string]int{}

// checkBegins notes a Check of the person's library id as under way, which
// known says, and tells those who show it; what it returns ends it.
func (m *Module) checkBegins(owner, id string) (ends func()) {
	root := libraries.RemoteRootOf(owner, id)
	add := func(n int) {
		thereMu.Lock()
		if checksNow[root] += n; checksNow[root] <= 0 {
			delete(checksNow, root)
		}
		thereMu.Unlock()
		m.tellKnown()
	}
	add(1)
	return func() { add(-1) }
}

// checkRuns is whether a Check of the person's library id is under way.
func checkRuns(owner, id string) bool {
	thereMu.Lock()
	defer thereMu.Unlock()
	return checksNow[libraries.RemoteRootOf(owner, id)] > 0
}

// machineOf is the computer a card names for d.
func machineOf(d *libraries.UserDef) string {
	if d.IsSSH() {
		return deref(d.Destination)
	}
	return remote.ShortName(d.Site)
}
