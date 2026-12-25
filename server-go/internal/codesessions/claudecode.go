package codesessions

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// ClaudeCodeShown is a machine record as the person may use it: where
// Claude Code accounts are off for them (pwcode.ClaudeCode), the machine
// says it does not allow Claude Code, so @parallelworks/piko offers no
// Claude models, account chip or account panel for it.
//
// Nor does it say it takes a send's id (sendIds): @parallelworks/piko then
// sends again under the same id a message no answer came back for, which
// is right only once the chat's own record knows those ids too.
func ClaudeCodeShown(r *http.Request, mach *jsonv.Object) *jsonv.Object {
	if mach == nil {
		return mach
	}
	if pwcode.ClaudeCodeOff(r.Context()) != "" {
		mach.Set("claudeCodeAllowed", false)
	}
	mach.Delete("sendIds")
	return mach
}

// How many of a person's machines are asked for Claude Code accounts at
// once, and how long their answers are waited for.
const (
	accountLooks = 8
	accountWait  = 5 * time.Second
)

// lookElsewhere asks the person's own machines, as ACTIVATE lists them, for
// Claude Code accounts where the rule would turn them off for want of any
// (pwcode.ClaudeCode), and records the person when one has some. The pw
// code the Studio drives for them is asked by pwcode.LookForAccounts;
// without this, accounts only on another machine are never found.
func lookElsewhere(r *http.Request, p *platform.Platform, machines []*jsonv.Object) {
	viewer := pwcode.Viewer(r.Context())
	var ids []string
	for _, m := range machines {
		id := jsonv.String(jsonv.Path(m, "id"))
		if jsonv.Path(m, "claudeInstalled") == true && jsonv.Path(m, "claudeCodeAllowed") == true &&
			jsonv.String(jsonv.Path(m, "status")) == "connected" && pwcode.IsRouteID(id) && len(ids) < accountLooks {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || !pwcode.ClaudeCode.ShouldLookElsewhere(viewer) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), accountWait)
	defer cancel()
	var found atomic.Bool
	var wg sync.WaitGroup
	for _, id := range ids {
		// Each with its own copy of the request: finding who it is from
		// keeps the answer on it.
		ask := r.WithContext(ctx)
		wg.Go(func() {
			var list []json.RawMessage
			if fetch(ask, p, "/api/code/machines/"+platform.EncodeURIComponent(id)+"/claude-code/accounts?namesOnly=true", &list) == nil && len(list) > 0 {
				found.Store(true)
				cancel()
			}
		})
	}
	wg.Wait()
	if found.Load() {
		_ = pwcode.ClaudeCode.Record(viewer)
	}
}

// claudeCodeListing is the platform's /api/code/sessions answer with each
// machine as ClaudeCodeShown has it.
func claudeCodeListing(r *http.Request, raw []byte) []byte {
	off := pwcode.ClaudeCodeOff(r.Context()) != ""
	if !off && !bytes.Contains(raw, []byte(`"sendIds"`)) {
		return raw
	}
	var body map[string]json.RawMessage
	var machines []map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil || json.Unmarshal(body["machines"], &machines) != nil {
		return raw
	}
	for _, m := range machines {
		if off {
			m["claudeCodeAllowed"] = json.RawMessage("false")
		}
		delete(m, "sendIds")
	}
	b, err := json.Marshal(machines)
	if err != nil {
		return raw
	}
	body["machines"] = b
	out, err := json.Marshal(body)
	if err != nil {
		return raw
	}
	return out
}
