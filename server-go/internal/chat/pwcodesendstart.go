package chat

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A message, steer or picture sent to this computer's piko while its
// daemon is not running (its connection refused, or no socket) starts the
// daemon and waits for it, as a chat on an endpoint does, on a Studio of
// one only: the daemon is the local account's, which the Studio already
// starts for a new chat. pwcode's EnsureDaemon decides whether one may run
// (Stop using the pw CLI, a daemon on another platform, the Studio's own
// beside it) and starts one for every caller at once.
//
//   - A message, or a picture, is sent once more, as it was (its body,
//     sendId and pictures), once the daemon answers. Only where nothing
//     went out: a reset or a timeout after the connection was made keeps
//     its words.
//   - A steer is not sent again as a steer: the turn it was for ended with
//     the daemon. It is refused with notRunningCode and words that say so;
//     piko's view, given a refused steer, sends the same text as its next
//     message, to the daemon now running (a client of the route alone sees
//     the refusal).
//   - The wait has a bound (sendStartWait); the page asks whether piko is
//     starting for the session (GET /api/chat/pwcode/starting) and says so
//     meanwhile, with
//     Do not send (POST /api/chat/pwcode/starting/end), which ends every
//     wait of the session; the sends are not sent. A steer among them is
//     held (holdSteer): piko's view sends a refused steer on as a message
//     with the same text, which is refused once. Anything else waits for
//     piko as usual. Stop on the session ends them too.
//   - A page that goes away meanwhile ends its wait: nothing is sent, and
//     the chat keeps the message as not sent, with Retry.
//   - A daemon that starts and stops at once is started once for a
//     message, and the message is sent once more at most.

// sendStartWait bounds how long a message waits for the daemon it starts.
var sendStartWait = 45 * time.Second

// notRunningCode is the code of a message or steer not sent as piko was not
// running: with a code, piko's view says the words it has, and never that
// the message may have reached the agent (which it says of a bare 502).
const notRunningCode = "piko_not_running"

// startWait is a send waiting for the daemon: Stop on its session ends it.
type startWait struct {
	cancel  context.CancelFunc
	stopped atomic.Bool
}

// startsForSend is whether a send to t that found no daemon starts one:
// this computer's piko for a Studio of one (no sign-in), never a session
// on another machine or an endpoint's daemon.
func (m *Module) startsForSend(t *pwTarget) bool {
	s := pwSites()
	if s == nil || t == nil || m.A.Cfg.AuthEnabled() || t.relay || t.endpoint != "" || t.client != s.Daemon.Local() {
		return false
	}
	// pw is on this computer: with none, nothing can start, and its
	// absence is said as before.
	f, _ := s.P.FindCLI()
	return f != ""
}

// sendsWork is whether key sends the person's words to the session: a
// message, a steer (the main turn's or a subagent's), or a picture for one.
func sendsWork(key string) bool {
	switch key {
	case "POST /messages", "POST /direction", "POST /subagents/{sub}/messages", "POST /subagents/{sub}/direction", "POST /images":
		return true
	}
	return false
}

// startForSend starts this computer's daemon for a send to session and
// waits for it: why is the words for a send not sent as piko did not start
// ("" where it did); gone, a page that went away meanwhile.
func (m *Module) startForSend(ctx context.Context, session string) (why string, gone bool) {
	// A message sent is a person's own: piko is asked, kept as not
	// answering or not (pwcode.Asked).
	wctx, cancel := context.WithTimeout(pwcode.Asked(ctx), sendStartWait)
	defer cancel()
	w := &startWait{cancel: cancel}
	m.pw.startsMu.Lock()
	if m.pw.sendStarts == nil {
		m.pw.sendStarts = map[string][]*startWait{}
	}
	m.pw.sendStarts[session] = append(m.pw.sendStarts[session], w)
	m.pw.startsMu.Unlock()
	defer func() {
		m.pw.startsMu.Lock()
		left := slices.DeleteFunc(m.pw.sendStarts[session], func(o *startWait) bool { return o == w })
		if len(left) == 0 {
			delete(m.pw.sendStarts, session)
		} else {
			m.pw.sendStarts[session] = left
		}
		m.pw.startsMu.Unlock()
	}()
	_, err := pwSites().Daemon.EnsureDaemon(wctx)
	switch {
	case w.stopped.Load():
		return waitEndedWhy, false
	case ctx.Err() != nil:
		return "The page went away before piko started, so this was not sent.", true
	case err == nil:
		return "", false
	case wctx.Err() != nil:
		return "piko did not start within " + sendStartWait.String() + ", so this was not sent. Send it again to try once more.", false
	}
	m.A.Log.Warn("piko chat: piko did not start for a message, which was not sent", "err", err.Error())
	if _, ok := unreached(err); ok || apiMessage(err) == pwcode.UnusableReason(nil) {
		// pw ran and its daemon did not start, or did not answer.
		if why := m.notStartedHere(); why != "" && !m.A.Cfg.AuthEnabled() {
			return "This was not sent. " + why, false
		}
		return pikoNotStartedForSend, false
	}
	// One that may not run here: the setting, or another platform.
	return "This was not sent. " + apiMessage(err), false
}

// pikoNotStartedForSend is pikoNotStartedHere for a message it was not
// sent for.
const pikoNotStartedForSend = "piko did not start on this computer, so this was not sent. Check that pw runs in a terminal, then try again; the Studio's log has what pw said."

// waitEndedWhy is a send whose wait for piko was ended (Do not send, or
// Stop on the session) before piko started.
const waitEndedWhy = "Not sent: the wait for piko to start was ended."

// stopWaitingSend ends every send to session waiting for the daemon (two
// windows can each have one): true where one was.
func (m *Module) stopWaitingSend(session string) bool {
	m.pw.startsMu.Lock()
	ws := slices.Clone(m.pw.sendStarts[session])
	m.pw.startsMu.Unlock()
	for _, w := range ws {
		w.stopped.Store(true)
		w.cancel()
	}
	return len(ws) > 0
}

// endSendWait is the page's Do not send: it ends every send to the session
// (machine and session in the body) that waits for piko to start, which is
// then not sent. Nothing else: a turn that runs is not stopped.
func (m *Module) endSendWait(w http.ResponseWriter, r *http.Request) error {
	rb, err := reqbody.ReadUpTo(r, reqbody.Limit)
	if err != nil {
		return writeProblem(w, http.StatusBadRequest, apiMessage(err))
	}
	body, _ := jsonv.Decode(rb.Raw)
	machine, session := jsonv.Str(jsonv.Path(body, "machine")), jsonv.Str(jsonv.Path(body, "session"))
	if machine == "" || session == "" {
		return writeProblem(w, http.StatusBadRequest, "Name the machine and the session.")
	}
	return reqbody.OK(w, reqbody.O("ended", m.stopWaitingSend(machine+"/"+session)))
}

// steerHoldFor is how long a steer whose wait was ended is held for the
// message piko's view sends it on as, which comes at once.
var steerHoldFor = 5 * time.Second

// heldSteer is the text of a steer whose wait was ended, and until when.
type heldSteer struct {
	text  string
	until time.Time
}

// holdSteer holds the text of a steer to the session at (machine and id)
// whose wait was ended: piko's view, refused a steer, sends the same text
// on as a message, which tookHeldSteer refuses once.
func (m *Module) holdSteer(at, text string) {
	if text == "" {
		return
	}
	m.pw.startsMu.Lock()
	defer m.pw.startsMu.Unlock()
	if m.pw.heldSteers == nil {
		m.pw.heldSteers = map[string][]heldSteer{}
	}
	m.pw.heldSteers[at] = append(m.pw.heldSteers[at], heldSteer{text: text, until: time.Now().Add(steerHoldFor)})
}

// tookHeldSteer is whether a message of text to the session at is a steer
// held by holdSteer: then it is forgotten, so the same text sent again
// later waits for piko as any message does. Held texts past their time
// are forgotten too.
func (m *Module) tookHeldSteer(at, text string) bool {
	m.pw.startsMu.Lock()
	defer m.pw.startsMu.Unlock()
	now, took := time.Now(), false
	left := m.pw.heldSteers[at][:0]
	for _, h := range m.pw.heldSteers[at] {
		switch {
		case now.After(h.until):
		case !took && h.text == text:
			took = true
		default:
			left = append(left, h)
		}
	}
	if len(left) == 0 {
		delete(m.pw.heldSteers, at)
	} else {
		m.pw.heldSteers[at] = left
	}
	return took
}

// notRunningProblem answers a message or steer not sent as piko was not
// running.
func notRunningProblem(w http.ResponseWriter, why string) error {
	return writeProblemWith(w, http.StatusServiceUnavailable, why, "code", notRunningCode)
}

// steerNotSentWhy is a steer's words once the daemon it found stopped is
// running again: the turn it was for ended with it. piko's view sends the
// text on as a message; these are the words a client of the route sees.
const steerNotSentWhy = "piko had stopped, and the reply this was for ended with it, so this was not sent. piko is running again: send it as a new message."

// startedAndStoppedWhy is a message whose daemon was started and did not
// take it either.
const startedAndStoppedWhy = "piko started and stopped again before it took this message, so it was not sent."

// keepNotSent keeps what a page that went away sent, while piko was not
// running, as a message of the chat not sent, after its last message, with
// Retry where the chat is opened again.
func (m *Module) keepNotSent(c *conversations.Conversation, session, sendID string, body any) {
	if c == nil || c.ID == "" {
		return
	}
	text := jsonv.String(jsonv.Path(body, "text"))
	if text == "" {
		return
	}
	after := ""
	if cc := m.Conv.Get(c.ID); cc != nil && len(cc.Messages) > 0 {
		after = cc.Messages[len(cc.Messages)-1].ID
	}
	note := conversations.NotRunningNote + sendID
	if sendID == "" {
		note = conversations.NotRunningNote + m.Conv.Now()
	}
	id := m.Conv.SteerUnsent(c.ID, conversations.PikoSteer{Session: session, Note: note, After: after, At: m.Conv.Now(), Text: text,
		Pictures: len(jsonv.Arr(jsonv.Path(body, "images")))})
	m.A.Log.Info("piko chat: a message sent while piko was not running, whose page went away, is kept as not sent", "conversation", c.ID, "message", id)
}

// pikoStarting answers whether a send to the session (machine and session
// in the query) is waiting for this computer's piko to start (the page
// says so while it lasts).
func (m *Module) pikoStarting(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	machine, session := q.Get("machine"), q.Get("session")
	if machine == "" || session == "" {
		return writeProblem(w, http.StatusBadRequest, "Name the machine and the session.")
	}
	m.pw.startsMu.Lock()
	n := len(m.pw.sendStarts[machine+"/"+session])
	m.pw.startsMu.Unlock()
	return reqbody.OK(w, reqbody.O("starting", n > 0))
}

// daemonTakes is whether t's daemon takes a connection now: false only
// where it was refused, or there is no socket (anything else is said by
// the send itself, as before).
func (m *Module) daemonTakes(ctx context.Context, t *pwTarget) bool {
	_, err := t.client.Call(ctx, http.MethodGet, "/v1/status", nil, 5*time.Second)
	return !pwcode.NotSent(err)
}

// startedForSend starts the daemon for a send of key to the session at
// waitAt (its machine and id) and waits:
// done where the send ends here, answered (werr), else it goes on to the
// daemon, now running. A steer ends here: the turn it was for ended with
// the daemon.
func (m *Module) startedForSend(ctx context.Context, w http.ResponseWriter, c *conversations.Conversation, key, waitAt, sendID string, body any) (done bool, werr error) {
	why, gone := m.startForSend(ctx, waitAt)
	switch {
	case gone:
		m.keepNotSent(c, c.PWCode.Session, sendID, body)
		return true, nil
	case why != "":
		if why == waitEndedWhy && key == "POST /direction" {
			m.holdSteer(waitAt, jsonv.Str(jsonv.Path(body, "text")))
		}
		return true, notRunningProblem(w, why)
	case key != "POST /messages" && key != "POST /images":
		// A steer, or a subagent's message: what it was for ended with
		// the daemon.
		return true, notRunningProblem(w, steerNotSentWhy)
	}
	return false, nil
}
