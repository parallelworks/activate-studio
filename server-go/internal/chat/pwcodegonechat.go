package chat

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A chat's piko session view sends its messages to the session's own route
// (POST .../sessions/{id}/messages), not the chat stream, so a chat deleted
// in another tab was answered by piko there and kept nowhere. The page
// names the chat each such request is for (chatHeader), and the request is
// held to the stream's rule before anything reaches piko:
//
//   - A message, or a steer (a message to a turn that runs), to a chat that
//     is not there for the person is kept in a new chat of theirs (keepTurn,
//     the same one a send by the stream to that chat makes), not sent, with
//     Retry, also while the chats file is not read. It never goes to piko.
//   - Approving a call and answering a question, or a command, a change of
//     the session's settings or anything else that has piko act, are
//     refused with chatGoneSaid where the chats file reads and the chat is
//     not in it; while it is not read they go on, as the turn already runs.
//   - Stop, a deny, withdrawing what waits, uploads and reads always go on.
//
// A request with no chat named (the Code page's own sessions, another
// machine's, older pages) goes on as before. Without sign-in a message to
// a chat deleted in another tab makes the chat again under its id, as the
// stream does, with its session, so the message and its answer are in a
// chat the person can open.

// chatHeader names the chat a request of a chat's session view is for.
const chatHeader = "X-Studio-Chat"

// chatGoneSaid is the answer for a chat that is not there for the person:
// deleted, or someone else's.
const chatGoneSaid = "This chat is no longer on the Studio."

// goneAct is what a request to the session of a chat that is not there does.
type goneAct int

const (
	goneGoesOn goneAct = iota
	goneKeptAs
	goneRefused
)

// goneActOf is what request key, with body, does for a chat not there.
func goneActOf(key string, body any) goneAct {
	switch key {
	case "POST /messages", "POST /direction":
		return goneKeptAs
	case "POST /stop", "POST /interrupt", "POST /direction/withdraw", "DELETE /queued/{turn}",
		"POST /subagents/{sub}/stop", "POST /subagents/stop-all", "POST /subagents/{sub}/dismiss",
		"POST /images", "POST /texts":
		return goneGoesOn
	case "POST /approvals/{approval}":
		// A deny stops the call; it goes on.
		if allowed, ok := jsonv.Path(body, "allowed").(bool); ok && !allowed {
			return goneGoesOn
		}
		return goneRefused
	}
	if strings.HasPrefix(key, "GET ") {
		return goneGoesOn
	}
	return goneRefused
}

// goneChatSession answers a request of key to a session whose chat, as the
// page names it, is not there for the person, and says whether it did; a
// request it leaves goes on, its body as it came.
func (m *Module) goneChatSession(w http.ResponseWriter, r *http.Request, key string) (bool, error) {
	id := strings.TrimSpace(r.Header.Get(chatHeader))
	if id == "" || !pwcode.IsRouteID(id) {
		return false, nil
	}
	_, err := m.ownChat(r, id)
	var ae *apierr.Error
	if err == nil || !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
		return false, nil
	}
	var body any
	if key == "POST /messages" || key == "POST /direction" || key == "POST /approvals/{approval}" {
		raw, rerr := io.ReadAll(io.LimitReader(r.Body, reqbody.Limit+1))
		if rerr != nil {
			return true, writeProblem(w, http.StatusBadRequest, "The body could not be read.")
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		body, _ = jsonv.Decode(raw)
	}
	switch goneActOf(key, body) {
	case goneRefused:
		if !m.Conv.AllRead() {
			return false, nil
		}
		return true, writeProblem(w, http.StatusNotFound, chatGoneSaid)
	case goneKeptAs:
	default:
		return false, nil
	}
	text := jsonv.Str(jsonv.Path(body, "text"))
	pictures := len(jsonv.Arr(jsonv.Path(body, "images"))) > 0
	if !m.Convs.AuthEnabled() {
		// A Studio of one: the chat is made again under its id, with this
		// session, and the message goes on in it, as the stream's would.
		m.makeChatAgain(r, id, text)
		return false, nil
	}
	u := user(r)
	if u == nil || u.Username == "" || strings.TrimSpace(text) == "" {
		return true, writeProblem(w, http.StatusNotFound, chatGoneSaid)
	}
	sent := jsonv.Str(jsonv.Path(body, "sendId"))
	if sent == "" || !pwcode.IsRouteID(sent) {
		sent = conversations.UUID()
	}
	more := ""
	if pictures {
		more = "Its pictures were not kept; attach them again."
	}
	// A new piko chat, as one begun with piko: one this person may not use
	// gives what a new chat of theirs starts with.
	engine := m.engineState(r, nil, enginePWCode).newChat
	keptIn, said := m.keepTurn(r, u.Username, id, []sentMessage{{id: sent, content: text}}, "", engine, more)
	return true, writeProblemWith(w, http.StatusNotFound, said, "error", said, "keptIn", keptIn)
}

// makeChatAgain makes chat id, not there, again under its id with the
// session the request names (as the Code page reaches it), titled from
// text, so a message the page sends there on a Studio without sign-in goes
// on in a chat the person can open.
func (m *Module) makeChatAgain(r *http.Request, id, text string) {
	pc, _, err := m.pageSession(r)
	if err != nil || pc == nil || pc.PWCode == nil {
		return
	}
	var title *string
	if t := chatTitleFrom(text); t != "" {
		title = &t
	}
	c := m.Conv.MakeAt(id, "", title, pc.PWCode)
	m.Conv.SetEngine(c.ID, enginePWCode)
}
