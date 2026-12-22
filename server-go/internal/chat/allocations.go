package chat

import (
	"net/http"
	"os"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// allocationsTimeout bounds the platform's answer.
const allocationsTimeout = 15 * time.Second

// allocations is GET /api/chat/allocations: the person's allocations as
// the platform lists them, asked with the credential their model calls
// use, for the composer's allocation picker. A turn on an organization's
// shared model (org:) bills the one picked; the gateway refuses it with
// none. The deployment's PW_ALLOCATION comes first, so it stays the one
// a chat bills unless the person picks another. None, and no error, where
// the models are not the platform's or it cannot be asked.
func (m *Module) allocations(w http.ResponseWriter, r *http.Request) error {
	none := func() error { return reqbody.OK(w, reqbody.O("allocations", []any{})) }
	if !m.known() || !m.eff().AiEnabled || m.pf == nil {
		return none()
	}
	key := m.deploymentModelsKey()
	if cred := m.cred(r); cred != nil {
		if cred.Base() != "" {
			return none()
		}
		key = cred.Key
	}
	if key == "" {
		return none()
	}
	res := m.pf.APIFetch(r.Context(), "/api/allocations", key, allocationsTimeout)
	list, _ := func() ([]any, bool) {
		if res == nil || !res.OK {
			return nil, false
		}
		l, ok := res.Body.([]any)
		return l, ok
	}()
	if list == nil {
		status := 0
		if res != nil {
			status = res.Status
		}
		m.A.Log.Warn("the platform did not list the allocations", "status", status)
		return none()
	}
	if first := os.Getenv("PW_ALLOCATION"); first != "" {
		named := func(a any) bool {
			o := jsonv.Obj(a)
			if o == nil {
				return false
			}
			n, _ := o.Get("name")
			return n == first
		}
		ordered := make([]any, 0, len(list))
		for _, a := range list {
			if named(a) {
				ordered = append(ordered, a)
			}
		}
		for _, a := range list {
			if !named(a) {
				ordered = append(ordered, a)
			}
		}
		list = ordered
	}
	return reqbody.OK(w, reqbody.O("allocations", list))
}
