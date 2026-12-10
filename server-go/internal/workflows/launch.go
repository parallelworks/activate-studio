package workflows

import (
	"net/http"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/workflows/runs"
)

// Launched is how a launch by another part of the Studio came out.
type Launched struct {
	// Slug is the run, or "" where it did not start, which Message says
	// why.
	Slug, Message string
	// NeedsTrust is whether the person has to approve the access the
	// workflow's repository asks for (Permissions) first.
	NeedsTrust  bool
	Permissions []string
}

// Launch runs the workflow entry as the person req is from. The workflow
// need not be in the Studio's collection: the caller chose it.
func (r *Routes) Launch(req *http.Request, entry string, inputs any, trust bool) (Launched, error) {
	r.p.EnsureFreshAccess(8 * time.Second)
	e := ParseEntry(entry)
	if e == nil {
		return Launched{}, platform.KbError(400, "invalid workflow: "+entry)
	}
	v, err := r.viewer(req)
	if err != nil {
		return Launched{}, err
	}
	if err := r.requireReachable(req.Context()); err != nil {
		return Launched{}, err
	}
	out, err := r.submit(req.Context(), v, e, inputs, false, trust)
	if err != nil {
		return Launched{}, err
	}
	l := Launched{Message: jsStr(at(out, "message")), NeedsTrust: at(out, "needsTrust") == true}
	if s, ok := at(out, "slug").(string); ok {
		l.Slug = s
	}
	if ps, ok := at(out, "permissions").([]any); ok {
		for _, p := range ps {
			l.Permissions = append(l.Permissions, jsStr(p))
		}
	}
	return l, nil
}

// CallAs runs the pw CLI as the person req is from.
func (r *Routes) CallAs(req *http.Request, args ...string) (string, error) {
	v, err := r.viewer(req)
	if err != nil {
		return "", err
	}
	return r.Call(req.Context(), args, v.key, 60*time.Second)
}

// RunInput is one of the values run slug was started with, as the person
// req is from sees it, or "".
func (r *Routes) RunInput(req *http.Request, slug string, path ...string) string {
	v, err := r.viewer(req)
	if err != nil {
		return ""
	}
	doc, err := r.cliJSON(req.Context(), []string{"workflows", "runs", "view", slug, "-o", "json"}, v.key, 30*time.Second)
	if err != nil {
		return ""
	}
	s, _ := at(at(doc, "inputs"), path...).(string)
	return s
}

// RunState is the state of a run the Studio started: "running" until it
// ends, "" for one it does not know.
func (r *Routes) RunState(slug string) string {
	if rec := r.Runs.Get(slug); rec != nil {
		return rec.State
	}
	return ""
}

// Ended is whether a run's state is one it ends in.
func Ended(state string) bool { return runs.IsTerminal(state) }
