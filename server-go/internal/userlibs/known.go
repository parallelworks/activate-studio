package userlibs

import (
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// GET /api/user-libraries/known says what there says of a person's
// libraries on remote systems, from what the Studio already knows: the
// last answer of each system, what the last try to sign in there was
// told, and what the last search of each library came to. It asks no
// system and opens no session, so the status panel may read it as often
// as it likes. "unasked" names the libraries of the systems nothing has
// reached or tried since the server started: whether they can be read is
// not known.

// systemKnown is whether a session with a system was seen open since the
// server started, by thereHosts' key, under thereMu: the session closes
// when idle, and what it said still holds.
var systemKnown = map[string]bool{}

func (m *Module) known(_ *http.Request, w who, _ *jsonv.Object) (any, error) {
	gone, unasked := []any{}, []any{}
	owner := w.owner()
	if owner == "" {
		return jsonv.NewObject("gone", gone, "unasked", unasked), nil
	}
	type system struct {
		site, key string
		defs      []libraries.UserDef
	}
	by := map[string]*system{}
	var order []string
	for _, d := range m.load(owner) {
		if !checked(&d) {
			continue
		}
		site, key, err := m.sessionOf(w, owner, &d)
		if err != nil {
			continue
		}
		k := owner + "|" + site + "|" + remote.KeyID(key)
		if by[k] == nil {
			by[k] = &system{site: site, key: key}
			order = append(order, k)
		}
		by[k].defs = append(by[k].defs, d)
	}
	for _, k := range order {
		s := by[k]
		reached, refused := m.searchesHeard(owner, s.defs)
		live := m.Pool.Live(s.site, s.key)
		thereMu.Lock()
		var h thereHost
		if p := thereHosts[k]; p != nil {
			h.at, h.val, h.failed = p.at, p.val, p.failed
		}
		if live {
			systemKnown[k] = true
		}
		was := systemKnown[k]
		thereMu.Unlock()
		failed := h.failed
		if failed != nil && reached.After(h.at) {
			failed = nil
		}
		if refused.After(h.at) && !reached.After(refused) {
			failed = errNotReached
		}
		// What the pool was last told is newer than either, and says why.
		if why, ok := m.Pool.Unreached(s.site, s.key); ok {
			failed = why
		} else if live {
			failed = nil
		}
		if failed != nil {
			gone = append(gone, m.thereSaid(s.site, s.key, s.defs, nil, failed)...)
			continue
		}
		said := map[string]any{}
		for _, v := range h.val {
			if o, ok := v.(*jsonv.Object); ok {
				id, _ := o.Get("id")
				if id, ok := id.(string); ok {
					said[id] = v
				}
			}
		}
		for _, d := range s.defs {
			at, last, heard := m.searchHeard(owner, d.ID)
			v := said[d.ID]
			if heard && at.After(h.at) {
				switch {
				case last == nil || last.Partial:
					// It read the index: only a folder can still be gone.
					if o, ok := v.(*jsonv.Object); ok && !isTrue(o, "folderGone") && !isTrue(o, "folderUnread") {
						v = nil
					}
				case v == nil && strings.HasPrefix(last.Reason, libraries.IndexNotThere):
					_, index := libFolders(&d)
					v = jsonv.NewObject("id", d.ID, "folderGone", false, "indexGone", true, "folderUnread", false, "indexUnread", false,
						"line", goneLine(&d, machineOf(&d), "", index, false, true, nil))
				}
			}
			switch {
			case v != nil:
				gone = append(gone, v)
			case h.at.IsZero() && reached.IsZero() && !heard && !was:
				unasked = append(unasked, d.ID)
			}
		}
	}
	return jsonv.NewObject("gone", gone, "unasked", unasked), nil
}

// searchHeard is the last search noted of the person's library id.
func (m *Module) searchHeard(owner, id string) (time.Time, *libraries.LastSearch, bool) {
	if m.eng == nil || m.eng.Reg == nil {
		return time.Time{}, nil, false
	}
	return m.eng.Reg.SearchHeard(libraries.RemoteRootOf(owner, id))
}

func isTrue(o *jsonv.Object, key string) bool {
	v, _ := o.Get(key)
	b, _ := v.(bool)
	return b
}
