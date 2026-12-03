package codesessions

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// One host can reach the platform's pw code listing twice: as a resource,
// whose daemon the platform reaches through the resource's pw agent, and as
// a computer, a daemon on that host that connected itself. The platform
// lists them once only when both daemons report the same machine id. When
// they do not, there are two pw code daemons for one person on one host, and
// with one home directory they share one session store: a session one of
// them has open is refused by the other ("open in another pw code"). So a
// resource whose host has a computer of its own in the listing is shown,
// started on and driven as that computer, the daemon already running there,
// under the resource's name. A resource with no such computer is listed as
// it was.

// HostOf is the field a merged computer carries: the id of the resource
// whose host it is.
const HostOf = "hostOf"

// SameHost reports whether a and b name one host: equal but for case and a
// trailing dot, or one is the short name of the other (its first label).
// Two full names in different domains are different hosts.
func SameHost(a, b string) bool {
	a = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(a)), ".")
	b = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(b)), ".")
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	short := func(full, s string) bool {
		return !strings.Contains(s, ".") && strings.HasPrefix(full, s+".")
	}
	return short(a, b) || short(b, a)
}

// resourceKinds are the kinds of machine the platform reaches through a
// resource's pw agent.
var resourceKinds = map[string]bool{"existing": true, "cloud": true, "instance": true}

// HostTwins maps each resource in ms whose host has a connected computer of
// its own in ms to that computer: same host name, short or full. A resource
// that reports no host name (its daemon did not answer), or whose host
// matches more than one connected computer, has none.
func HostTwins(ms []*jsonv.Object) map[string]*jsonv.Object {
	str := func(o *jsonv.Object, k string) string { return jsonv.String(jsonv.Path(o, k)) }
	out := map[string]*jsonv.Object{}
	for _, res := range ms {
		host := str(res, "hostname")
		if !resourceKinds[str(res, "kind")] || host == "" || str(res, "id") == "" {
			continue
		}
		var found *jsonv.Object
		n := 0
		for _, c := range ms {
			if str(c, "kind") == "local" && str(c, "status") == "connected" && str(c, "id") != "" && SameHost(str(c, "hostname"), host) {
				found = c
				n++
			}
		}
		if n == 1 {
			out[str(res, "id")] = found
		}
	}
	return out
}

// MergeTwins is ms with each resource that has a computer of its own
// (HostTwins) listed once, as that computer under the resource's name, kind,
// owner and icon, so pw ssh still names it as the resource and the person
// knows it by that name; the computer's id, host name and pw code facts are
// kept, so sessions go to the daemon there. alias maps each such resource's
// id to its computer's. The objects of ms are not changed.
func MergeTwins(ms []*jsonv.Object) (out []*jsonv.Object, alias map[string]string) {
	twins := HostTwins(ms)
	alias = map[string]string{}
	resOf := map[string]*jsonv.Object{}
	for _, res := range ms {
		id := jsonv.String(jsonv.Path(res, "id"))
		if c := twins[id]; c != nil {
			cid := jsonv.String(jsonv.Path(c, "id"))
			alias[id] = cid
			if resOf[cid] == nil {
				resOf[cid] = res
			}
		}
	}
	for _, o := range ms {
		id := jsonv.String(jsonv.Path(o, "id"))
		if alias[id] != "" {
			continue
		}
		if res := resOf[id]; res != nil {
			o = o.Clone()
			for _, k := range []string{"name", "kind", "owner", "imageUrl", "csp", "schedulerType"} {
				if v := jsonv.Path(res, k); v != nil {
					o.Set(k, v)
				}
			}
			o.Set(HostOf, jsonv.String(jsonv.Path(res, "id")))
		}
		out = append(out, o)
	}
	return out, alias
}

// twinListing is the platform's /api/code/sessions answer as the Code page
// is given it: each resource whose host runs a pw code daemon of its own
// listed once, as that daemon's machine, with its sessions (MergeTwins).
// An answer it cannot read goes on as it came.
func twinListing(raw []byte) []byte {
	v, err := jsonv.Decode(raw)
	o := jsonv.Obj(v)
	if err != nil || o == nil {
		return raw
	}
	var ms []*jsonv.Object
	for _, x := range jsonv.Arr(jsonv.Path(o, "machines")) {
		if m := jsonv.Obj(x); m != nil {
			ms = append(ms, m)
		}
	}
	merged, alias := MergeTwins(ms)
	if len(alias) == 0 {
		return raw
	}
	machines := make([]any, 0, len(merged))
	for _, m := range merged {
		machines = append(machines, m)
	}
	o.Set("machines", machines)
	for _, x := range jsonv.Arr(jsonv.Path(o, "sessions")) {
		if s := jsonv.Obj(x); s != nil {
			if to := alias[jsonv.String(jsonv.Path(s, "machineId"))]; to != "" {
				s.Set("machineId", to)
			}
		}
	}
	out, err := jsonv.Marshal(o)
	if err != nil {
		return raw
	}
	return out
}

// MachineSessions is one machine's sessions as the platform lists them for
// the viewer (/api/code/machines/{machine}/sessions), each with its status
// and, for one another pw code has open, liveHost.
func MachineSessions(r *http.Request, p *platform.Platform, machine string) ([]*jsonv.Object, error) {
	var body struct {
		Sessions []json.RawMessage `json:"sessions"`
	}
	if err := fetch(r, p, "/api/code/machines/"+platform.EncodeURIComponent(machine)+"/sessions", &body); err != nil {
		return nil, err
	}
	var out []*jsonv.Object
	for _, raw := range body.Sessions {
		if v, err := jsonv.Decode(raw); err == nil && jsonv.Obj(v) != nil {
			out = append(out, jsonv.Obj(v))
		}
	}
	return out, nil
}
