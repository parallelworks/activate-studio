package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// replyLimit is how long a Studio assistant reply may run once the page
// that asked for it has gone.
const replyLimit = 2 * time.Hour

// liveTurn is a Studio assistant reply running in a conversation. It runs
// on past the request that asked for it, so a closed tab or a reload does
// not end it; a page that opens the conversation follows what it has
// written so far (GET .../generating), and Stop ends it (POST .../stop).
type liveTurn struct {
	id     string
	convID string
	// msg is the message of the person's it answers ("" for a resumed
	// approval's).
	msg string
	// who started it: only they stop it ("" when the Studio has no sign-in).
	who    string
	cancel context.CancelFunc
	// cut ends the reply with a cause: the server's stop (stopreplies.go).
	cut  func(cause error)
	done chan struct{}

	mu        sync.Mutex
	content   strings.Builder
	reasoning strings.Builder
	// began is when the reply began; phase and heard are what is known of
	// its model (modelwait.go): whether it was asked or has sent something,
	// and when that was last so.
	began time.Time
	phase string
	spoke bool
	heard time.Time
	// stopper asks what writes the reply to stop it (an outside harness's
	// turn), before the Studio stops following it: nil when ending the
	// request stops it. Its error is what the harness said.
	stopper func(context.Context) error
	// stopping: a Stop is ending the reply, and a reply to the same message
	// waits for its end rather than being refused (begin).
	stopping bool
}

// setStopping is whether a Stop is ending t.
func (t *liveTurn) setStopping(v bool) {
	t.mu.Lock()
	t.stopping = v
	t.mu.Unlock()
}

func (t *liveTurn) isStopping() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopping
}

// stopWait is how long a Stop waits for the reply it stops to end, and a
// reply to the same message sent meanwhile (Retry, regenerate) for it.
const stopWait = 10 * time.Second

// setStopper is setStopper on t.
func (t *liveTurn) setStopper(f func(context.Context) error) {
	t.mu.Lock()
	t.stopper = f
	t.mu.Unlock()
}

// stopFailed opens what a Stop that did not stop a reply says: the reply
// runs on, and a second Stop may end it. What refused follows.
const stopFailed = "The reply was not stopped and may still be running. Press Stop again."

// record keeps what the reply has shown, from its stream's events.
func (t *liveTurn) record(name string, data []byte) {
	if name == "model" {
		t.recordPhase(data)
		return
	}
	if name != "content" && name != "reasoning" {
		return
	}
	var v struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(data, &v) != nil || v.Text == "" {
		return
	}
	t.mu.Lock()
	if name == "content" {
		t.content.WriteString(v.Text)
	} else {
		t.reasoning.WriteString(v.Text)
	}
	t.heard = time.Now()
	t.mu.Unlock()
}

// generating is the reply so far, as the chat package watches it.
func (t *liveTurn) generating() any {
	t.mu.Lock()
	defer t.mu.Unlock()
	return reqbody.O("messageId", t.id, "content", t.content.String(), "reasoning", t.reasoning.String(), "model", t.modelNow())
}

type liveTurns struct {
	mu    sync.Mutex
	turns map[string]*liveTurn
	// stop is the replies' part in the server's stop (stopreplies.go).
	stop replyStop
}

// begin keeps a new reply to msg as the conversation's; false, and none,
// where msg is the message the reply running there answers already. Where
// that reply is being stopped, it waits for its end, as long as the Stop
// itself does, and then begins: a Retry or regenerate pressed right after
// Stop is answered once the stopped reply has ended. ctx ends the wait.
func (l *liveTurns) begin(ctx context.Context, convID, msg, who string, cancel context.CancelFunc, cut func(error)) (*liveTurn, bool) {
	t := &liveTurn{id: "live-" + strconv.FormatInt(time.Now().UnixNano(), 36), convID: convID, msg: msg, who: who, cancel: cancel, cut: cut, done: make(chan struct{}), began: time.Now()}
	until := time.NewTimer(stopWait)
	defer until.Stop()
	for {
		l.mu.Lock()
		if l.turns == nil {
			l.turns = map[string]*liveTurn{}
		}
		old := l.turns[convID]
		if old == nil || msg == "" || old.msg != msg {
			l.turns[convID] = t
			ended := l.stop.cause
			l.mu.Unlock()
			if ended != nil {
				// Begun after the stop ended the replies: ended at once.
				cut(ended)
			}
			return t, true
		}
		l.mu.Unlock()
		if !old.isStopping() {
			return nil, false
		}
		select {
		case <-old.done:
		case <-until.C:
			return nil, false
		case <-ctx.Done():
			return nil, false
		}
	}
}

// answeringAlready is what a message gets that the conversation's running
// reply answers already (a Retry of it while that reply runs on): the page
// that sent it follows that reply by opening the chat again.
const answeringAlready = "The Studio is still writing the reply to this message. Open this chat again to follow it."

func (l *liveTurns) end(t *liveTurn) {
	l.mu.Lock()
	if l.turns[t.convID] == t {
		delete(l.turns, t.convID)
	}
	l.mu.Unlock()
}

func (l *liveTurns) get(convID string) *liveTurn {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.turns[convID]
}

// answerOnPast writes the Studio assistant's reply, or an outside
// harness's (harnesschat.go), in a conversation so that it runs to its end when the page that asked for it goes: the
// request writes the reply's events while it lasts, and what the reply
// shows is kept for a page that opens the conversation meanwhile. A
// reply outside a conversation has nowhere to be stored or followed, and
// ends with its request.
func (m *Module) answerOnPast(r *http.Request, res *sseWriter, convID, msg string, answer func(r *http.Request) error) error {
	if convID == "" {
		return answer(r)
	}
	// The server's stop ends it with a cause of its own (stopreplies.go);
	// a Stop, with cancel.
	base, cut := context.WithCancelCause(context.WithoutCancel(r.Context()))
	ctx, cancel := context.WithTimeout(base, replyLimit)
	t, ok := m.live.begin(r.Context(), convID, msg, userID(r), cancel, cut)
	if !ok {
		// A second reply to the same message would take the first's place
		// (its Stop and what a page follows), and both would be stored.
		cancel()
		cut(nil)
		res.event("error", reqbody.O("message", answeringAlready, "kind", "answering"))
		return nil
	}
	res.setTap(t.record)
	rr := r.WithContext(ctx)
	go func() {
		defer close(t.done)
		defer m.live.end(t)
		defer cut(nil)
		defer cancel()
		defer m.A.Stream()()
		// Steers kept as the reply ended are settled once it has, where the
		// page sent them meanwhile (keepRefusedSteers).
		defer m.settleQueued(convID)
		defer m.Conv.BeginAnswer(convID)()
		defer m.notes.begin(convID)()
		if err := answer(rr); err != nil {
			ref := shortID()
			m.A.Log.Error("chat stream failed", "err", err.Error(), "errorId", ref)
			res.event("error", reqbody.O("message", fmt.Sprintf("The reply failed with an internal error (ref %s).", ref), "kind", "error"))
		} else if !res.saidEnd() && ctx.Err() != nil {
			// Ended by its context with nothing said of it: stopped, or
			// ended by the server's stop.
			fr := "stopped"
			if s := stopOf(ctx); s != nil {
				fr = s.reason()
			}
			res.event("done", reqbody.O("finishReason", fr, "model", nil))
		}
	}()
	select {
	case <-t.done:
	case <-r.Context().Done():
		m.A.Log.Info("chat reply runs on without its page", "conversation", convID)
	}
	return nil
}

// errNotYourReply refuses a Stop of another person's reply.
var errNotYourReply = apierr.New(403, "only the person who asked for this reply can stop it")

// liveRoutes: the reply running in a conversation, and Stop.
func (m *Module) liveRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	h("GET /api/chat/conversations/{id}/generating", func(w http.ResponseWriter, r *http.Request) error {
		c, err := m.visibleChat(r, r.PathValue("id"))
		if err != nil {
			return err
		}
		if t := m.live.get(c.ID); t != nil {
			return reqbody.OK(w, t.generating())
		}
		return reqbody.OK(w, m.pikoAtWork(c.ID))
	})
	h("POST /api/chat/conversations/{id}/stop", func(w http.ResponseWriter, r *http.Request) error {
		c, err := m.ownChat(r, r.PathValue("id"))
		if err != nil {
			return err
		}
		t := m.live.get(c.ID)
		// A piko message on its way to its session: not sent, or its turn
		// stopped.
		if ok, err := m.stopStart(c.ID, userID(r)); ok {
			if errors.Is(err, errNotYourReply) {
				return err
			}
			if err != nil {
				// A message sent as it was stopped, whose turn piko did not
				// interrupt: as any Stop that failed.
				return apierr.New(502, "%s %s", stopFailed, err.Error())
			}
			return reqbody.OK(w, reqbody.O("stopped", true))
		}
		if t == nil {
			// A pw code turn is stopped by its interrupt, which the page
			// sends beside this; the page reads the chat again once this
			// answers, so it waits a little for the turn to be stored.
			m.pw.mu.Lock()
			pt := m.pw.running(c.ID)
			m.pw.mu.Unlock()
			if pt != nil {
				select {
				case <-pt.done:
				case <-time.After(10 * time.Second):
				}
			}
			return reqbody.OK(w, reqbody.O("stopped", false))
		}
		if t.who != "" && t.who != userID(r) {
			return errNotYourReply
		}
		t.setStopping(true)
		t.mu.Lock()
		stop := t.stopper
		t.mu.Unlock()
		if stop != nil {
			ctx, cancel := context.WithTimeout(r.Context(), stopWait)
			err := stop(ctx)
			cancel()
			if err != nil {
				// Not stopped: the reply runs on, and a second reply to its
				// message is refused again.
				t.setStopping(false)
				// The reply that had just ended needed no Stop.
				select {
				case <-t.done:
					return reqbody.OK(w, reqbody.O("stopped", false))
				case <-time.After(time.Second):
				}
				return apierr.New(502, "%s %s", stopFailed, err.Error())
			}
		}
		t.cancel()
		select {
		case <-t.done:
		case <-time.After(stopWait):
		}
		return reqbody.OK(w, reqbody.O("stopped", true))
	})
}
