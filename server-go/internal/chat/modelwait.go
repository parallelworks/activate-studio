package chat

import (
	"encoding/json"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// What a page may say of a reply that shows nothing for a while. The
// stream's "model" event tells it what the Studio waits for:
//
//	asked   a request went to the model, and nothing of its answer has come
//	thinks  reasoning came last
//	writes  text or a tool call came last, also where the page is not shown
//	        it: a call being written, or text held until it is whole
//	again   the endpoint was too busy, and the Studio waits to ask again
//
// A page that opens the chat while the reply runs reads the same from
// GET .../generating.

// sendsEvery is how often a model that goes on sending is said to.
const sendsEvery = time.Second

// modelSends says that the model is asked now, and returns what to call as
// each piece of its answer comes, which says so as what comes changes, and
// every sendsEvery.
func modelSends(res *sseWriter) func(reasoning bool) {
	res.event("model", reqbody.O("phase", "asked"))
	var said time.Time
	was := ""
	return func(reasoning bool) {
		phase := "writes"
		if reasoning {
			phase = "thinks"
		}
		if now := time.Now(); phase != was || now.Sub(said) >= sendsEvery {
			was, said = phase, now
			res.event("model", reqbody.O("phase", phase))
		}
	}
}

// recordPhase keeps a "model" event.
func (t *liveTurn) recordPhase(data []byte) {
	var v struct {
		Phase string `json:"phase"`
	}
	if json.Unmarshal(data, &v) != nil {
		return
	}
	t.mu.Lock()
	t.phase, t.heard = v.Phase, time.Now()
	t.spoke = t.spoke || v.Phase == "thinks" || v.Phase == "writes"
	t.mu.Unlock()
}

// modelNow is what .../generating says of the reply's model: its phase (""
// where none was told), whether it has sent anything for this reply, and
// how long ago, in milliseconds, the reply began and the model was last
// asked or heard. Ages, not times: the page's clock is its own. t.mu is
// held.
func (t *liveTurn) modelNow() any {
	heard := t.heard
	if heard.IsZero() {
		heard = t.began
	}
	return reqbody.O("phase", t.phase, "spoke", t.spoke, "beganMs", time.Since(t.began).Milliseconds(), "heardMs", time.Since(heard).Milliseconds())
}
