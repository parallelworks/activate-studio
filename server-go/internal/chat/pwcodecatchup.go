package chat

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A piko turn whose end the Studio did not follow (its window closed as
// piko wrote, or the server stopped) is finished by piko in its own
// session, and only the Studio's following of a turn keeps its reply
// (pwTurn.finish). A later read of the session keeps the replies the chat
// lacks: as the chat is opened, as a turn of it ends, and as the server
// starts. Each is found by piko's ids alone (the id of the message it
// answers, as piko's history names it on the reply and on that message),
// never by words; a session that cannot be read keeps nothing.

// pikoEnded is a turn of a session's history that ended, with what it
// gave: the person's messages in it by piko's id, in order; its last reply
// and the piko message that reply answers; its tool calls; the error it
// ended on, or whether it was stopped; and whether it is the history's
// last turn.
type pikoEnded struct {
	users   []string
	reply   string
	replyTo string
	tools   []conversations.Part
	toolsTo []string
	failed  string
	failTo  string
	stopped bool
	// endTo is the piko message the item that ended the turn names.
	endTo string
	last  bool
}

// pikoEndedTurns is a session's history by the turns that ended, in order,
// as pikoTurns divides it. live is the turn the session runs ("" for
// none), which has not ended. history is read without the Studio's
// words (Module.cutToldOf).
func pikoEndedTurns(history []any, live string) []pikoEnded {
	var out []pikoEnded
	var cur *pikoEnded
	curID := ""
	end := func(ended bool, to string) {
		if cur != nil && ended {
			cur.endTo = to
			out = append(out, *cur)
		}
		cur, curID = nil, ""
	}
	open := func(tid string) {
		if cur == nil {
			cur, curID = &pikoEnded{}, tid
		}
	}
	for _, x := range history {
		o := jsonv.Obj(x)
		if o == nil {
			continue
		}
		str := func(k string) string { return jsonv.String(jsonv.Path(o, k)) }
		tid, to := str("turnId"), str("replyId")
		switch str("kind") {
		case "user":
			if tid != "" && cur != nil && curID != tid {
				end(false, "")
			}
			open(tid)
			cur.users = append(cur.users, str("messageId"))
		case "assistant":
			if tid != "" && tid != live {
				// The mark of a stop, which ends the turn it names.
				if cur != nil {
					cur.stopped = true
				}
				end(true, to)
			} else if s := strings.TrimSpace(str("text")); s != "" && cur != nil {
				cur.reply, cur.replyTo = s, to
			}
		case "tool_call":
			if cur != nil {
				// Its result is a tool_result item of its own; a call
				// with none when the turn ended is not ok, as a call the
				// Studio's own end of a turn finds running.
				name, _ := studioTool(str("toolName"))
				cur.tools = append(cur.tools, conversations.Part{Kind: "tool_call", ID: str("callId"), Name: name, Args: str("toolArgs"), Status: "error"})
				cur.toolsTo = append(cur.toolsTo, to)
			}
		case "tool_result":
			// Paired with its call by callId, since a result can come
			// before an earlier call's. History has no isError: a failed
			// call is known by its words (stepfailed.go), as while it
			// streams.
			if cur != nil {
				id, result := str("callId"), str("text")
				for i := range cur.tools {
					if p := &cur.tools[i]; p.Result == nil && p.ID == id {
						r := keptResult(p.Name, result)
						p.Result, p.Status = &r, "ok"
						if stepFailed(p.Name, result) {
							p.Status = "error"
						}
						break
					}
				}
			}
		case "error":
			if tid != "" {
				if cur != nil {
					cur.failed, cur.failTo = firstNonEmpty(str("text"), str("content"), "piko reported an error"), to
				}
				end(true, to)
			}
		case "turn_end":
			end(true, to)
		}
	}
	running := cur != nil
	end(false, "")
	if n := len(out); n > 0 && !running && live == "" && lastIsEnd(history) {
		out[n-1].last = true
	}
	return out
}

// lastIsEnd: nothing of the person's follows the history's last turn's end.
func lastIsEnd(history []any) bool {
	for i := len(history) - 1; i >= 0; i-- {
		switch jsonv.String(jsonv.Path(jsonv.Obj(history[i]), "kind")) {
		case "user":
			return false
		case "turn_end", "error", "assistant":
			return true
		}
	}
	return false
}

// answers is the piko message the turn's reply answers: the turn's last
// message of the person's, where every reply, tool call and error of the
// turn names one of the turn's own messages and the last of them names
// that one; "" otherwise. A reply that names a message this history does
// not hold (a turn piko compacted, a session continued from another)
// answers nothing here.
func (t pikoEnded) answers() string {
	if len(t.users) == 0 {
		return ""
	}
	last := t.users[len(t.users)-1]
	if last == "" {
		return ""
	}
	own := map[string]bool{}
	for _, u := range t.users {
		if u != "" {
			own[u] = true
		}
	}
	for _, to := range append(append([]string{t.replyTo, t.endTo}, t.toolsTo...), t.failTo) {
		if to == "" {
			continue
		}
		if !own[to] {
			return ""
		}
	}
	// The last word of the turn names the message it answers.
	named := ""
	switch {
	case t.endTo != "":
		named = t.endTo
	case t.failed != "":
		named = t.failTo
	case t.reply != "":
		named = t.replyTo
	case len(t.toolsTo) > 0:
		named = t.toolsTo[len(t.toolsTo)-1]
	}
	if named != last {
		return ""
	}
	return last
}

// recoveredID is the id the chat keeps the reply of session's turn under
// that answered piko's message piko: the same turn read again is the same
// reply.
func recoveredID(session, piko string) string {
	b := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s", session, piko))
	return fmt.Sprintf("%s%x", conversations.RecoveredPrefix, b[:12])
}

// replyAfter is a moment after the message a reply answers, when the
// session's own time does not say when the reply was written.
const replyAfter = time.Second

// recoveredAt is when a reply kept from a session's history was written:
// the session's last activity where its turn is the session's last, else a
// moment after the message it answers; never before that message, and
// never later than now.
func recoveredAt(t pikoEnded, asked, sessionAt string, now time.Time) string {
	from, _ := parseISO(asked)
	at := time.Time{}
	if t.last {
		at, _ = parseISO(sessionAt)
	}
	from, at = from.UTC(), at.UTC()
	if at.IsZero() && !from.IsZero() {
		at = from.Add(replyAfter)
	}
	if at.IsZero() || at.Before(from) {
		at = from
	}
	if at.IsZero() || at.After(now) {
		at = now
	}
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

// pikoRecovered is the reply the chat keeps for turn t, which answered
// the chat's message asked, as the Studio keeps one it followed
// (pwTurn.finish): its words, or for a turn that ended on an error,
// piko's error; ok false where the turn gave nothing to keep.
func pikoRecovered(t pikoEnded, model string) (conversations.Message, bool) {
	content, reasoning, finish := t.reply, "", "stop"
	if n := len(t.tools); n > 0 {
		s := "s"
		if n == 1 {
			s = ""
		}
		reasoning = fmt.Sprintf("piko ran %d tool call%s.", n, s)
	}
	switch {
	case t.failed != "" && content == "":
		content, finish = PikoUnfinished+t.failed, UnfinishedReason
	case t.failed != "":
		finish = UnfinishedReason
		if reasoning != "" {
			reasoning += "\n\n"
		}
		reasoning += PikoUnfinished + t.failed
	case t.stopped && content == "":
		content = "Stopped."
	}
	if strings.TrimSpace(content) == "" && len(t.tools) == 0 {
		return conversations.Message{}, false
	}
	shown := "piko"
	if model != "" {
		shown += " · " + model
	}
	parts := make([]conversations.Part, len(t.tools))
	copy(parts, t.tools)
	return conversations.Message{Content: sp(content), Model: sp(shown), HasModel: true, Reasoning: reasoning, Parts: parts, FinishReason: finish}, true
}

// catchUp keeps in the chat the replies of session's ended turns that it
// lacks, from d, the session as a read found it (its history, the turn it
// runs, its last activity and model). own is the turn of the chat's that
// is ending, whose reply its end keeps (nil for none), and follow the
// message that reply follows. It answers how many it kept. A read that
// found every turn ended and kept nothing for a message that still lacks
// a reply marks the chat read for it (MarkRepliesRead).
func (m *Module) catchUp(convID, session string, d any, own *ownTurn, follow string) int {
	c := m.Conv.Get(convID)
	if c == nil || c.PWCode == nil || c.PWCode.Session != session {
		return 0
	}
	history, live := jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d)
	sessionAt := jsonv.String(jsonv.Path(d, "updatedAt"))
	model := firstNonEmpty(c.PWCode.Model, jsonv.String(jsonv.Path(d, "model")))
	byPiko := map[string]int{}
	for i, x := range c.Messages {
		if x.Role != "user" {
			continue
		}
		if x.PikoMessage != "" {
			byPiko[x.PikoMessage] = i
		} else if p, ok := strings.CutPrefix(x.ID, "pwm-"); ok {
			if _, has := byPiko[p]; !has {
				byPiko[p] = i
			}
		}
	}
	now := time.Now()
	var keep []conversations.PikoKept
	// Read without the Studio's words, as the page reads them (toldcut.go).
	for _, t := range pikoEndedTurns(jsonv.Arr(m.cutToldOf(history)), live) {
		piko := t.answers()
		if piko == "" {
			continue
		}
		if own != nil && own.piko != "" && contains(t.users, own.piko) {
			continue
		}
		i, ok := byPiko[piko]
		if !ok {
			continue
		}
		asked := c.Messages[i]
		if own != nil && (asked.ID == own.first || asked.ID == follow) {
			continue
		}
		reply, ok := pikoRecovered(t, model)
		if !ok {
			continue
		}
		reply.ID = recoveredID(session, piko)
		reply.Timestamp = recoveredAt(t, asked.Timestamp, sessionAt, now)
		keep = append(keep, conversations.PikoKept{To: asked.ID, Piko: piko, Reply: reply})
	}
	kept := 0
	if len(keep) > 0 {
		kept = m.Conv.KeepPikoReplies(convID, session, keep)
	}
	if kept > 0 {
		m.A.Log.Info("piko chat: kept the replies the chat lacked from its session", "conversation", convID, "session", session, "kept", kept)
	}
	if own == nil && allEnded(pikoTurns(session, history, live), live) {
		if c := m.Conv.Get(convID); c.LacksPikoReply() {
			m.Conv.MarkRepliesRead(convID, session)
		}
	}
	return kept
}

// catchUpOpen is catchUp as a chat is opened: not while the Studio follows
// a turn of it or answers it, whose end keeps what it lacks.
func (m *Module) catchUpOpen(convID, session string, d any) {
	if m.following(convID) || m.Conv.Answering(convID) {
		return
	}
	m.catchUp(convID, session, d, nil, "")
}

// catchUpAtStart reads, as the server starts, the session of each chat
// that lacks a reply (LacksPikoReply), one after another, and keeps what
// it lacks: only on a Studio without sign-in, whose piko is this
// computer's and is reached without a person. With sign-in, piko runs as
// each person, and a chat catches up as it is next opened or sent to. A
// daemon that gave no answer to one read (not reached, or not in time) is
// not asked for its other chats: they catch up as they are opened.
func (m *Module) catchUpAtStart(ctx context.Context) {
	if m.A.Cfg.AuthEnabled() || pwSites() == nil {
		return
	}
	silent := map[string]bool{}
	for _, c := range m.Conv.List() {
		if ctx.Err() != nil {
			return
		}
		if c.PWCode == nil || c.PWCode.Relay || c.PWCode.Gone != "" || !c.LacksPikoReply() {
			continue
		}
		daemon := c.PWCode.Site + "\x00" + c.PWCode.Endpoint
		if silent[daemon] {
			continue
		}
		if !m.catchUpChat(ctx, c) {
			silent[daemon] = true
		}
	}
}

// startRead is how long the server's start waits for a chat's session.
var startRead = historyRead

// catchUpChat reads chat c's session as the server starts and keeps the
// replies it lacks. A session that is not reached, or not read, keeps
// nothing: the chat is read again as it is opened. It answers false where
// the daemon gave no answer to the read (unanswered).
func (m *Module) catchUpChat(ctx context.Context, c *conversations.Conversation) bool {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return true
	}
	t, err := m.pwcodeTarget(ctx, r, c.PWCode)
	if err != nil || t == nil || t.client == nil || t.site != c.PWCode.Site {
		return true
	}
	convID, session := c.ID, c.PWCode.Session
	done, ok := m.startFill(convID, session)
	if !ok {
		return true
	}
	rctx, cancel := context.WithTimeout(ctx, startRead)
	defer cancel()
	d, err := readSession(rctx, t.client, session)
	if err != nil {
		done(false)
		m.A.Log.Info("piko chat: the session was not read for the replies the chat lacks", "conversation", convID, "session", session, "err", err)
		return !unanswered(err)
	}
	defer done(true)
	m.fillFromHistory(convID, session, jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d), nil)
	m.catchUpOpen(convID, session, d)
	return true
}

// unanswered: a read got no answer (the daemon not reached, or not in
// time), as against an answer that is an error.
func unanswered(err error) bool {
	var de *pwcode.DaemonError
	if errors.As(err, &de) {
		return de.Unreached
	}
	return true
}
