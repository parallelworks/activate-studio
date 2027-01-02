package userlibs

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// The threads a library's computer runs queries and builds with
// (remote.Pool.Threads), shown on the library's card and set there for
// the computer, so every library on it takes the count. Where people sign
// in, only administrators set it: a count on a cluster acts on everyone
// who reads there.

// threadsTarget is the site and key a library's queries run with.
func (m *Module) threadsTarget(w who, owner, id string) (*libraries.UserDef, string, string, error) {
	d := find(m.load(owner), id)
	if d == nil {
		return nil, "", "", apierr.New(404, "no such library")
	}
	if site := sshSiteOf(d); site != "" {
		return d, site, "", nil
	}
	if d.IsSSH() || d.Site == "" {
		return nil, "", "", apierr.New(400, "this library is not on another computer")
	}
	return d, homeSite(d.Site), m.keyOf(w, owner), nil
}

// threadsJSON is the count in use, where it comes from, and whether the
// person may change it.
func (m *Module) threadsJSON(r *http.Request, w who, id string) (any, error) {
	_, site, key, err := m.threadsTarget(w, w.owner(), id)
	if err != nil {
		return nil, err
	}
	c := m.Pool.ThreadsKnown(site, key)
	may, why := m.mayChangeComputer(r)
	o := jsonv.NewObject("threads", float64(c.N), "from", c.From, "most", float64(remote.ThreadsMost), "own", float64(remote.ThreadsOwn), "mayChange", may)
	if c.CPUs > 0 {
		o.Set("processors", float64(c.CPUs))
	}
	if !may && why != "" {
		o.Set("why", why)
	}
	return o, nil
}

// setThreads keeps the count the body names for the library's computer,
// or takes it back where it is empty.
func (m *Module) setThreads(r *http.Request, w who, b *jsonv.Object) (any, error) {
	if may, why := m.mayChangeComputer(r); !may {
		return nil, apierr.New(403, "%s", why)
	}
	n, err := threadsOf(field(b, "threads"))
	if err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	_, site, key, err := m.threadsTarget(w, w.owner(), id)
	if err != nil {
		return nil, err
	}
	if err := m.Pool.SetThreads(context.WithoutCancel(r.Context()), site, key, n); err != nil {
		if err == remote.ErrThreads {
			return nil, apierr.New(400, "%s", err.Error())
		}
		var said *apierr.Error
		if errors.As(err, &said) {
			return nil, said // the counts kept cannot be read (internal/unread)
		}
		return nil, apierr.New(502, "%s", err.Error())
	}
	return m.threadsJSON(r, w, id)
}

// threadsOf is the count a body gives: 0 for empty (take it back), else a
// whole number from 1 to remote.ThreadsMost.
func threadsOf(v any) (int, error) {
	var f float64
	switch x := v.(type) {
	case nil:
		return 0, nil
	case float64:
		f = x
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, nil
		}
		var err error
		if f, err = strconv.ParseFloat(s, 64); err != nil {
			return 0, apierr.New(400, "%s", remote.ErrThreads.Error())
		}
	default:
		return 0, apierr.New(400, "%s", remote.ErrThreads.Error())
	}
	if f != math.Trunc(f) || f < 1 || f > remote.ThreadsMost {
		return 0, apierr.New(400, "%s", remote.ErrThreads.Error())
	}
	return int(f), nil
}

// mayChangeComputer: anyone where nobody signs in, else administrators.
func (m *Module) mayChangeComputer(r *http.Request) (bool, string) {
	if m.Admin == nil {
		return true, ""
	}
	if ok, _ := m.Admin(r); ok {
		return true, ""
	}
	return false, "Only administrators change the threads of a computer: the count acts on everyone who reads there."
}
