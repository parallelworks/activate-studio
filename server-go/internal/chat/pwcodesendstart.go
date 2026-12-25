package chat

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A message or steer sent to this computer's piko while its daemon is not
// running (its connection refused, or no socket) starts the daemon and
// waits for it, as a chat on an endpoint does, on a Studio of one only: the
// daemon is the local account's, which the Studio already starts for a new
// chat. pwcode's EnsureDaemon decides whether one may run (Stop using the
// pw CLI, a daemon on another platform, the Studio's own beside it) and
// starts one for every caller at once.
//
//   - A message is sent once more, as it was (its body, sendId and
//     pictures), once the daemon answers. Only where nothing went out: a
//     reset or a timeout after the connection was made keeps its words.
//   - A steer is not sent again as a steer: the turn it was for ended with
//     the daemon. It is refused with notRunningCode and words that say so;
//     piko's view, given a refused steer, sends the same text as its next
//     message, to the daemon now running (a client of the route alone sees
//     the refusal).
//   - The wait has a bound (sendStartWait); the page asks whether piko is
//     starting (GET /api/chat/pwcode/starting) and says so meanwhile. Stop
//     on the session ends the wait, and the message is not sent.
//   - A page that goes away meanwhile ends the wait too: nothing is sent,
//     and the chat keeps the message as not sent, with Retry.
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
// message, or a steer (the main turn's or a subagent's).
func sendsWork(key string) bool {
	switch key {
	case "POST /messages", "POST /direction", "POST /subagents/{sub}/messages", "POST /subagents/{sub}/direction":
		return true
	}
	return false
}

// startForSend starts this computer's daemon for a send to session and
// waits for it: why is the words for a send not sent as piko did not start
// ("" where it did); gone, a page that went away meanwhile.
func (m *Module) startForSend(ctx context.Context, session string) (why string, gone bool) {
	wctx, cancel := context.WithTimeout(ctx, sendStartWait)
	defer cancel()
	w := &startWait{cancel: cancel}
	m.pw.sendStarts.Store(session, w)
	m.pw.starting.Add(1)
	defer func() {
		m.pw.starting.Add(-1)
		m.pw.sendStarts.CompareAndDelete(session, w)
	}()
	_, err := pwSites().Daemon.EnsureDaemon(wctx)
	switch {
	case w.stopped.Load():
		return "Stopped before piko started, so this was not sent.", false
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
		return pikoNotStartedForSend, false
	}
	// One that may not run here: the setting, or another platform.
	return "This was not sent. " + apiMessage(err), false
}

// pikoNotStartedForSend is pikoNotStartedHere for a message it was not
// sent for.
const pikoNotStartedForSend = "piko did not start on this computer, so this was not sent. Check that pw runs in a terminal, then try again; the Studio's log has what pw said."

// stopWaitingSend ends a send to session waiting for the daemon, as Stop on
// it does: true where one was.
func (m *Module) stopWaitingSend(session string) bool {
	v, ok := m.pw.sendStarts.Load(session)
	if !ok {
		return false
	}
	w := v.(*startWait)
	w.stopped.Store(true)
	w.cancel()
	return true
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
	note := "notrunning-" + sendID
	if sendID == "" {
		note = "notrunning-" + m.Conv.Now()
	}
	id := m.Conv.SteerUnsent(c.ID, conversations.PikoSteer{Session: session, Note: note, After: after, At: m.Conv.Now(), Text: text,
		Pictures: len(jsonv.Arr(jsonv.Path(body, "images")))})
	m.A.Log.Info("piko chat: a message sent while piko was not running, whose page went away, is kept as not sent", "conversation", c.ID, "message", id)
}

// pikoStarting answers whether a send is waiting for this computer's piko
// to start (the page says so while it lasts).
func (m *Module) pikoStarting(w http.ResponseWriter, r *http.Request) error {
	return reqbody.OK(w, reqbody.O("starting", m.pw.starting.Load() > 0))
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
		return true, notRunningProblem(w, why)
	case key != "POST /messages":
		return true, notRunningProblem(w, steerNotSentWhy)
	}
	return false, nil
}
