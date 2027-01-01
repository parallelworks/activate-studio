package chat

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// The Studio's copy of a piko chat is what its list, search, export and
// Save to the library read, what the Studio's engine is given when the chat
// goes on there, and all that is left of the chat when its session is gone.
// A turn may take more than the message it began with: one typed into its
// running reply (steered, read at its next step) or handed to it at once
// (Send now). Those reach the session by routes of their own, and the
// session's history has each. So the copy is filled from that history, in
// one place: when a turn of the chat's ends, and when the chat is opened.
//
// piko's history names no turn on a message of the person's or on a reply:
// each message has piko's id for it (messageId), and a turn's end is an
// item of its own (turn_end), or the error or the mark of a stop that ended
// it, which name the turn. So a turn is found there by piko's id for the
// message it began with, which its user_message event named and the chat
// keeps (PikoMessage), and it runs to its end. One whose end the history
// does not show (still running, or ended with no record of it) takes
// nothing: what follows may be another turn's.
//
// Only the turns the chat has are filled: a turn begun in a terminal or in
// piko on the web is not the chat's, as before. A message steered into one
// of the chat's turns from there is part of that turn, since the history
// does not say where it was typed.

// pikoTurn is a stretch of a session's history between two turns' ends:
// the person's messages in it, its last reply, and whether its end is
// there. A turn of the chat's begins at one of its messages (one steered
// into a turn that was stopped before its model read anything is kept by
// piko at the head of the next turn's).
type pikoTurn struct {
	// id is piko's id for the turn, where an item names it ("" mostly).
	id    string
	users []pikoSaid
	reply string
	ended bool
}

// pikoSaid is a message of the person's in a turn: the id the chat keeps it
// under, piko's id for it, and its text as the person wrote it.
type pikoSaid struct{ id, piko, text string }

// pikoTurns is a session's history by turn, in order. live is the turn the
// session is running ("" for none): the reply it is writing names it and
// does not end it. history is read without the Studio's words
// (Module.cutToldOf).
func pikoTurns(session string, history []any, live string) []pikoTurn {
	var out []pikoTurn
	var cur *pikoTurn
	at := 0
	end := func(ended bool) {
		if cur != nil {
			cur.ended = ended
			for n := range cur.users {
				cur.users[n].id = pikoMessageID(session, cur.id, at, n, cur.users[n].piko)
			}
			out = append(out, *cur)
			cur = nil
		}
	}
	for i, x := range history {
		o := jsonv.Obj(x)
		if o == nil {
			continue
		}
		str := func(k string) string { return jsonv.String(jsonv.Path(o, k)) }
		tid := str("turnId")
		switch str("kind") {
		case "user":
			// A prompt a running turn has announced and not yet recorded
			// names its turn, which begins there.
			if tid != "" && cur != nil && cur.id != tid {
				end(false)
			}
			if cur == nil {
				cur, at = &pikoTurn{id: tid}, i
			}
			typed := typedOf(str("text"))
			cur.users = append(cur.users, pikoSaid{piko: str("messageId"), text: typed})
		case "assistant":
			if tid != "" && tid != live {
				// The mark of a stop, which ends the turn it names.
				if cur != nil && cur.id == "" {
					cur.id = tid
				}
				end(true)
			} else if s := strings.TrimSpace(str("text")); s != "" && cur != nil {
				cur.reply = s
			}
		case "error":
			if tid != "" {
				if cur != nil && cur.id == "" {
					cur.id = tid
				}
				end(true)
			}
		case "turn_end":
			end(true)
		}
	}
	end(false)
	return out
}

// pikoMessageID is the id the chat keeps a message of a session's history
// under: by piko's own id for it, or where piko gives none, by its place
// (its turn, or where no item names that, the place in the history the
// stretch it is in begins, and its place there). The same message read
// again is the same message, and two that say the same are two.
func pikoMessageID(session, turn string, at, n int, piko string) string {
	if pwcode.IsRouteID(piko) {
		return "pwm-" + piko
	}
	if turn == "" {
		turn = fmt.Sprintf("@%d", at)
	}
	b := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", session, turn, n))
	return fmt.Sprintf("pwm-%x", b[:12])
}

// ownTurn is a turn of the chat's that is ending: piko's id for it, the
// chat's message it began with, and piko's id for that message ("" where
// its user_message event was not heard).
type ownTurn struct{ id, first, piko string }

// fillFromHistory keeps in the chat what its turns took that it lacks, from
// the session's history. live is the turn the session is running ("" for
// none). own is a turn of the chat's that is ending (nil for none), which
// the chat may not know by piko's id yet; the answer is the last of that
// turn's messages, for its reply to follow ("" where there is none to
// follow, or the history does not show the turn's end).
//
// A turn is found by piko's id for the message it began with. A chat
// written before that id was kept (v1.236 and before) has its turns found
// in order, each only where the message it began with is in what piko was
// sent, as one message of the stretch and no other, and its reply is the
// one piko gave; one that cannot be found so is left as it is.
func (m *Module) fillFromHistory(convID, session string, history []any, live string, own *ownTurn) string {
	from := 0
	// Read without the Studio's words, as the page reads them (toldcut.go).
	turns := pikoTurns(session, jsonv.Arr(m.cutToldOf(history)), live)
	lastEnded := -1
	for k, tn := range turns {
		if tn.ended {
			lastEnded = k
		}
	}
	// The chat as it is before the read: each turn is found in it, and
	// all are kept with one write. What a turn adds is not where another
	// turn begins (pikoBegun and beganTurn pass it by).
	c := m.Conv.Get(convID)
	if c == nil {
		return ""
	}
	var fills []conversations.PikoFill
	mine := -1
	for k, tn := range turns {
		if !tn.ended || len(tn.users) == 0 {
			continue
		}
		start, at := -1, -1
		first := ""
		for n, u := range tn.users {
			if u.piko == "" {
				continue
			}
			if i := pikoBegun(c, u.piko); i >= 0 {
				start, first, at = n, c.Messages[i].ID, i
				break
			}
			if own != nil && own.piko == u.piko {
				start, first, at = n, own.first, indexOfMessage(c, own.first)
				break
			}
		}
		// The turn ending, its first message's id not heard: the last turn
		// that ended, where that message is one of its own and no other.
		if start < 0 && own != nil && own.piko == "" && k == lastEnded && (tn.id == "" || tn.id == own.id) {
			if i := indexOfMessage(c, own.first); i >= 0 {
				if n := onlyOne(tn, c.Messages[i].Text()); n >= 0 {
					start, first, at = n, own.first, i
				}
			}
		}
		if start < 0 {
			at, start = beganTurn(c, tn, from)
			if at < 0 {
				continue
			}
			first = c.Messages[at].ID
		}
		if at >= 0 {
			from = at + 1
		}
		var add []conversations.Message
		for _, u := range tn.users[start+1:] {
			add = append(add, conversations.Message{ID: u.id, Content: sp(u.text)})
		}
		mark := conversations.PikoMark{Turn: tn.id, Message: tn.users[start].piko}
		if own != nil && first == own.first {
			if own.id != "" {
				mark.Turn = own.id
			}
			mine = len(fills)
		}
		fills = append(fills, conversations.PikoFill{First: first, Mark: mark, Add: add})
	}
	// A read as the chat is opened that found every turn ended marks the
	// chat filled; a turn's end marks it with its reply (fillOwnTurn).
	marks := ""
	if own == nil && allEnded(turns, live) {
		marks = session
	}
	filled := m.Conv.FillPikoChat(convID, marks, fills)
	if mine < 0 || !filled[mine].OK {
		return ""
	}
	return filled[mine].Last
}

// pikoBegun is where the chat has the message of the person's a turn began
// with, by piko's id for it; -1 where it has none.
func pikoBegun(c *conversations.Conversation, piko string) int {
	for i := range c.Messages {
		if c.Messages[i].Role == "user" && c.Messages[i].PikoMessage == piko {
			return i
		}
	}
	return -1
}

func indexOfMessage(c *conversations.Conversation, id string) int {
	for i := range c.Messages {
		if c.Messages[i].ID == id {
			return i
		}
	}
	return -1
}

// onlyOne is the place in tn of the one message of the person's that has
// said in it (what piko was sent may have more before or after the
// person's words); -1 where none or more than one has.
func onlyOne(tn pikoTurn, said string) int {
	said = strings.TrimSpace(said)
	if said == "" {
		return -1
	}
	found := -1
	for n, u := range tn.users {
		if strings.Contains(u.text, said) {
			if found >= 0 {
				return -1
			}
			found = n
		}
	}
	return found
}

// beganTurn is where, from from on, the chat has the message turn tn began
// with, among those not known by piko's id: one whose words are in what
// piko was sent, as one message of tn and no other, and whose reply ends
// as the turn's last reply does. It answers that message's place in the
// chat and in tn, -1 and -1 where it has none.
func beganTurn(c *conversations.Conversation, tn pikoTurn, from int) (int, int) {
	if tn.reply == "" {
		return -1, -1
	}
	for i := from; i < len(c.Messages); i++ {
		msg := c.Messages[i]
		if msg.Role != "user" || msg.PikoMessage != "" || msg.Unsent || strings.HasPrefix(msg.ID, "note-") || strings.HasPrefix(msg.ID, "pwm-") {
			continue
		}
		n := onlyOne(tn, msg.Text())
		if n < 0 {
			continue
		}
		for _, r := range c.Messages {
			if r.Role == "assistant" && r.ParentID != nil && *r.ParentID == msg.ID && strings.HasSuffix(strings.TrimSpace(r.Text()), tn.reply) {
				return i, n
			}
		}
	}
	return -1, -1
}

// fillOwnTurn fills the chat with what turn t took, from its session's
// history, as the turn ends: the message its reply follows, nil to follow
// the one the turn began with; done where the read found the turn and
// every other ended, so the chat lacks nothing once its reply is kept.
func (m *Module) fillOwnTurn(t *pwTurn) (follow *string, done bool) {
	client := t.client
	if client == nil {
		client = t.reads
	}
	if t.id == "" || t.parent == nil || client == nil || t.convID == "" || t.link == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyRead)
	defer cancel()
	own := &ownTurn{id: t.id, first: *t.parent, piko: t.pikoMsg}
	// The turn's end is in its history as it ends; read once more where it
	// is not yet.
	for try := 0; ; try++ {
		d, err := readSession(ctx, client, t.link.Session)
		if err != nil {
			m.A.Log.Info("piko chat: the session's history was not read for the turn's messages", "conversation", t.convID, "session", t.link.Session, "err", err)
			return nil, false
		}
		history, live := jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d)
		if last := m.fillFromHistory(t.convID, t.link.Session, history, live, own); last != "" {
			m.catchUp(t.convID, t.link.Session, d, own, last)
			return &last, allEnded(pikoTurns(t.link.Session, history, live), live)
		}
		if try > 0 || own.piko == "" || endShown(t.link.Session, d, own.piko) {
			m.catchUp(t.convID, t.link.Session, d, own, "")
			return nil, false
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(historyAgain):
		}
	}
}

// readSession is a session as a fill reads it: its pictures by reference
// (previews=refs, as the page reads its transcript), not their data, which
// a fill does not use. Every piko the Studio reaches takes it.
func readSession(ctx context.Context, c pwcode.Client, id string) (any, error) {
	return c.Call(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(id)+"?previews=refs", nil, 0)
}

// allEnded: a read of a session (its turns, the one it runs) found it
// running no turn, and every turn in its history ended.
func allEnded(turns []pikoTurn, live string) bool {
	if live != "" || len(turns) == 0 {
		return false
	}
	for _, tn := range turns {
		if !tn.ended {
			return false
		}
	}
	return true
}

// historyAgain is how long a turn's end waits to read its session's
// history again, where the turn's end was not in it yet.
const historyAgain = 500 * time.Millisecond

// runningTurn is the turn a session (as GetSession reads it) is running, ""
// for none.
func runningTurn(d any) string {
	if jsonv.String(jsonv.Path(d, "status")) != "running" {
		return ""
	}
	return jsonv.String(jsonv.Path(d, "turnId"))
}

// endShown: the session's history shows the end of the turn that began
// with piko's message piko, or does not have that message at all.
func endShown(session string, d any, piko string) bool {
	for _, tn := range pikoTurns(session, jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d)) {
		for _, u := range tn.users {
			if u.piko == piko {
				return tn.ended
			}
		}
	}
	return true
}

// historyRead is how long a turn's end waits for its session's history.
const historyRead = 10 * time.Second

// filledAgain is how soon a chat opened again is filled again.
const filledAgain = time.Minute

// fillOnOpen fills a chat from its session as the chat is opened (detail
// is the session as its view reads it), past the request, at most once a
// minute for each chat and session.
func (m *Module) fillOnOpen(c *conversations.Conversation, detail any) {
	if c == nil || c.ID == "" || c.PWCode == nil || c.PWCode.Session == "" {
		return
	}
	history := jsonv.Arr(jsonv.Path(detail, "history"))
	if len(history) == 0 {
		return
	}
	convID, session := c.ID, c.PWCode.Session
	done, ok := m.startFill(convID, session)
	if !ok {
		return
	}
	live := runningTurn(detail)
	// The fill reads a copy: the caller goes on to add to detail, for the
	// answer it writes from it.
	read := jsonv.Obj(detail).Clone()
	m.pw.bg.Go(func() {
		defer done(true)
		m.fillFromHistory(convID, session, history, live, nil)
		m.catchUpOpen(convID, session, read)
	})
}

// fillOnTranscript fills a chat from its session as its view reads the
// transcript, which is how the page opens a chat: the session is read past
// the request (historyRead at most), at most once a minute for each chat
// and session. A read that fails fills nothing and does not count: the
// next opening tries again.
func (m *Module) fillOnTranscript(c *conversations.Conversation, client pwcode.Client) {
	// A chat marked filled since its last message lacks nothing, but for a
	// reply it was marked filled without: not read.
	if c == nil || c.ID == "" || c.PWCode == nil || c.PWCode.Session == "" || client == nil || (c.PikoFilled() && !c.LacksPikoReply()) {
		return
	}
	convID, session := c.ID, c.PWCode.Session
	done, ok := m.startFill(convID, session)
	if !ok {
		return
	}
	m.pw.bg.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), historyRead)
		defer cancel()
		d, err := readSession(ctx, client, session)
		if err != nil {
			done(false)
			m.A.Log.Info("piko chat: the session was not read to fill the chat as it was opened", "conversation", convID, "session", session, "err", err)
			return
		}
		defer done(true)
		if at := lastTurnEnd(d); !at.IsZero() {
			m.pikoTurnAt(convID, session, at)
		}
		m.fillFromHistory(convID, session, jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d), nil)
		m.catchUpOpen(convID, session, d)
	})
}

// startFill claims the fill of a chat as it is opened: false where it was
// filled from that session less than a minute ago, or a fill is on its
// way. done ends the fill; counted false, the minute is not counted.
func (m *Module) startFill(convID, session string) (done func(counted bool), ok bool) {
	key := convID + "\x00" + session
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if at, ok := m.pw.filled[key]; ok && time.Since(at) < filledAgain {
		return nil, false
	}
	if _, on := m.pw.filling[convID]; on {
		return nil, false
	}
	if m.pw.filled == nil {
		m.pw.filled = map[string]time.Time{}
	}
	if m.pw.filling == nil {
		m.pw.filling = map[string]chan struct{}{}
	}
	m.pw.filled[key] = time.Now()
	ch := make(chan struct{})
	m.pw.filling[convID] = ch
	return func(counted bool) {
		m.pw.mu.Lock()
		defer m.pw.mu.Unlock()
		if !counted {
			delete(m.pw.filled, key)
		}
		delete(m.pw.filling, convID)
		close(ch)
	}, true
}

// fillWait is how long a save of a chat waits for its fill on its way.
const fillWait = 5 * time.Second

// awaitFill waits for a fill of the chat on its way, fillWait at most: a
// chat saved as soon as it is opened is saved with what it lacked.
func (m *Module) awaitFill(convID string) {
	m.pw.mu.Lock()
	ch := m.pw.filling[convID]
	m.pw.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-time.After(fillWait):
	}
}

// PikoUnfinished begins the reply a chat keeps for a piko turn that ended
// without one: piko's error, or its events ending before its reply did.
const PikoUnfinished = "piko did not finish this reply: "

// UnfinishedReason is the finish reason the chat keeps on the reply of a
// piko turn that did not finish: also where the reply is piko's first
// words, whose details then end with the chat's words for why.
const UnfinishedReason = "unfinished"

// pikoUnfinishedReply: mm is the chat's reply for a piko turn that did not
// finish.
func pikoUnfinishedReply(mm conversations.Message) bool {
	return mm.Model != nil && conversations.PikoReply(*mm.Model) && (mm.FinishReason == UnfinishedReason || strings.HasPrefix(mm.Text(), PikoUnfinished))
}

// lostFrom is how long before its session's link a turn's message may have
// been sent and still be of that session: a chat's first message is sent
// as its session is made.
const lostFrom = time.Minute

// lostRun is the run of turns at the end of the chat, in the chat's piko
// session, that the chat says did not finish: each a message of the
// person's with piko's id for it, whose reply is an unfinished one
// (pikoUnfinishedReply) or which has none, or a message already kept as
// not sent. A turn the person stopped before piko's first word (its reply
// "Stopped.") is part of the run too, never lost itself: piko may or may
// not have it. run holds the turns in order; prev is piko's id for the
// person's message before the run ("" for none). ok is false where no
// turn of the run is still to be found lost: the last turn the Studio's
// assistant answered, one that finished, a chat kept before piko's ids, a
// message sent before the session. A message not sent without piko's id
// (never sent to piko) is passed over.
func lostRun(c *conversations.Conversation) (run []runTurn, prev string, ok bool) {
	if c == nil || c.PWCode == nil || c.PWCode.Session == "" {
		return nil, "", false
	}
	made, madeErr := time.Parse(time.RFC3339Nano, c.PWCode.CreatedAt)
	i := len(c.Messages) - 1
	for ; i >= 0; i-- {
		u := c.Messages[i]
		if u.Role != "user" || strings.HasPrefix(u.ID, "note-") {
			continue
		}
		if u.Unsent && u.PikoMessage == "" {
			continue
		}
		if u.PikoMessage == "" {
			break
		}
		stopped := !u.Unsent && stoppedBeforeWords(c, i)
		if !u.Unsent && !stopped && !endedUnfinished(c, i) {
			break
		}
		if madeErr == nil {
			if sent, err := time.Parse(time.RFC3339Nano, u.Timestamp); err != nil || sent.Before(made.Add(-lostFrom)) {
				break
			}
		}
		run = append([]runTurn{{at: i, stopped: stopped}}, run...)
		if !u.Unsent && !stopped {
			ok = true
		}
	}
	for ; i >= 0; i-- {
		if u := c.Messages[i]; u.Role == "user" && u.PikoMessage != "" {
			prev = u.PikoMessage
			break
		}
	}
	return run, prev, ok
}

// runTurn is a turn of lostRun's: the place of its message of the
// person's, and whether the person stopped it before piko's first word.
type runTurn struct {
	at      int
	stopped bool
}

// stoppedBeforeWords: the person's message at i has one reply, piko's
// "Stopped." of a turn stopped before piko's first word.
func stoppedBeforeWords(c *conversations.Conversation, i int) bool {
	id, n := c.Messages[i].ID, 0
	for _, mm := range c.Messages[i+1:] {
		if mm.Role != "assistant" || mm.ParentID == nil || *mm.ParentID != id {
			continue
		}
		if mm.Model == nil || !conversations.PikoReply(*mm.Model) || mm.Text() != "Stopped." || mm.FinishReason == UnfinishedReason {
			return false
		}
		n++
	}
	return n == 1
}

// endedUnfinished: the person's message at i has no reply, or only the
// Studio's line for an unfinished piko turn.
func endedUnfinished(c *conversations.Conversation, i int) bool {
	id := c.Messages[i].ID
	for _, mm := range c.Messages[i+1:] {
		if mm.Role != "assistant" || mm.ParentID == nil || *mm.ParentID != id {
			continue
		}
		if !pikoUnfinishedReply(mm) {
			return false
		}
	}
	return true
}

// settleLost keeps as not sent the turns at the end of the chat, in its
// session, that did not finish and that piko kept nothing of. piko keeps a
// message only once its model has taken it, so a turn cut before that
// (piko's daemon ended mid-reply, the computer restarted, or the model
// failed before it took the message) is not in the session at all, and
// its view, read again, shows nothing of it: the view's Not sent card
// shows it instead, with the chat's words for why, Retry and Dismiss. Its
// turn is not told to piko as one it missed (an Unsent message never is).
//
// d is the session as a read of it begun at readAt answers. It must be
// idle, the Studio following no turn of the chat's, and the last message
// sent before the read began. The run of unfinished turns at the chat's
// end (lostRun) is walked back to the last of them piko kept, or to the
// turn before the run: piko's history must end where that turn ended (for
// none, as the chat's first turns in the session: hold nothing at all),
// with nothing after it, and the turns of the run after it are marked. So
// a turn piko kept anything of (the message, its error, a stop) is left
// as it is, as is a history piko changed since (compacted after that turn;
// a rewind or a clear that took that turn away).
func (m *Module) settleLost(convID string, d any, readAt time.Time) {
	if convID == "" || d == nil || jsonv.String(jsonv.Path(d, "status")) != "idle" {
		return
	}
	if m.Conv.Answering(convID) || m.following(convID) {
		return
	}
	c := m.Conv.Get(convID)
	run, prev, ok := lostRun(c)
	if !ok {
		return
	}
	last := c.Messages[run[len(run)-1].at]
	if sent, err := time.Parse(time.RFC3339Nano, last.Timestamp); err != nil || sent.After(readAt) {
		return
	}
	whole := true
	if n, ok := jsonv.Num(jsonv.Path(d, "historyStart")); ok && n > 0 {
		whole = false
	}
	history := jsonv.Arr(jsonv.Path(d, "history"))
	// The history ends at the turn before the run, or at one of the run
	// piko kept (a stopped one too): those after it are lost, but for a
	// stopped one, which is never marked.
	ids := make([]string, len(run))
	for k, r := range run {
		ids[k] = c.Messages[r.at].PikoMessage
	}
	from := -1
	for k := len(run); k >= 0; k-- {
		anchor := prev
		if k > 0 {
			anchor = ids[k-1]
		}
		if endsAt(history, anchor, ids[k:], whole) {
			from = k
			break
		}
	}
	if from < 0 {
		return
	}
	for _, r := range run[from:] {
		if u := c.Messages[r.at]; !u.Unsent && !r.stopped {
			m.Conv.MarkUnsent(convID, u.ID)
			m.A.Log.Info("piko chat: a turn piko kept nothing of is kept as not sent", "conversation", convID, "session", c.PWCode.Session, "message", u.ID)
		}
	}
}

// endsAt: a session's history ends where the turn of piko's message prev
// ended: prev is the history's last message of the person's but for the
// turn's steers (messages of the person's before the turn's end, each
// answered under its own id), what follows it answers prev or one of its
// steers (its replyId, where it has one), and it closes with that turn's
// end (a turn end, or the error or the mark of a stop that names the
// turn), with nothing after that end but more of it. None of piko's
// messages lost is in it. For prev "", the history is the whole session
// (whole) and holds nothing.
func endsAt(history []any, prev string, lost []string, whole bool) bool {
	if prev == "" {
		return whole && len(history) == 0
	}
	began := -1
	for i, x := range history {
		o := jsonv.Obj(x)
		if jsonv.String(jsonv.Path(o, "kind")) != "user" {
			continue
		}
		if id := jsonv.String(jsonv.Path(o, "messageId")); slices.Contains(lost, id) {
			return false
		} else if id == prev {
			began = i
		}
	}
	if began < 0 {
		return false
	}
	ended := false
	ours := map[string]bool{prev: true}
	for _, x := range history[began+1:] {
		o := jsonv.Obj(x)
		kind := jsonv.String(jsonv.Path(o, "kind"))
		if kind == "user" {
			if ended {
				// A later turn's message.
				return false
			}
			// A steer of the turn.
			ours[jsonv.String(jsonv.Path(o, "messageId"))] = true
			continue
		}
		if r := jsonv.String(jsonv.Path(o, "replyId")); r != "" && !ours[r] {
			return false
		}
		named := jsonv.String(jsonv.Path(o, "turnId")) != ""
		switch {
		case kind == "turn_end" || (named && (kind == "assistant" || kind == "error")):
			ended = true
		case ended:
			// After the turn's end: a compaction, a note.
			return false
		}
	}
	return ended
}

// settleLostOnOpen is settleLost as the page opens the chat by its
// streamed transcript, which brings no read of the session the Studio can
// look at: where the chat's last turns may be lost (lostRun), the
// session is read first (feedFrom at most), so the mark is made before the
// page has the transcript and reads the chat's record again. A turn found
// so while the session was idle is not read for again.
func (m *Module) settleLostOnOpen(ctx context.Context, c *conversations.Conversation, client pwcode.Client) {
	if c == nil || client == nil {
		return
	}
	m.settleQueued(c.ID)
	now := m.Conv.Get(c.ID)
	if now == nil || now.PWCode == nil {
		return
	}
	run, _, ok := lostRun(now)
	key, seen := "", true
	if ok {
		key = c.ID + "\x00" + now.Messages[run[len(run)-1].at].ID
		m.pw.mu.Lock()
		seen = m.pw.lostRead[key]
		m.pw.mu.Unlock()
	}
	// Steers not seen landing are read for too, unless a turn the Studio
	// follows will say what became of them.
	steers := m.Conv.HasPikoSteers(c.ID) && !m.following(c.ID)
	if seen && !steers {
		return
	}
	readAt := time.Now()
	rctx, cancel := context.WithTimeout(ctx, feedFrom)
	defer cancel()
	d, err := pwcode.GetSession(rctx, client, now.PWCode.Session)
	if err != nil {
		return
	}
	m.settleLost(c.ID, d, readAt)
	m.settleSteers(c.ID, d, readAt)
	if key != "" && jsonv.String(jsonv.Path(d, "status")) == "idle" && !m.following(c.ID) {
		m.pw.mu.Lock()
		if m.pw.lostRead == nil || len(m.pw.lostRead) >= feedToldMax {
			m.pw.lostRead = map[string]bool{}
		}
		m.pw.lostRead[key] = true
		m.pw.mu.Unlock()
	}
}
