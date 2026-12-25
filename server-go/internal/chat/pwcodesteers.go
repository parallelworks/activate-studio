package chat

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A steer is what the person gives a running turn as direction (POST
// /direction). piko answers {"delivered":true,"id":"note-N"} and keeps it
// by that note id until it lands in the turn, where its history keeps it
// as a message of the person's under a message id of its own; only the
// user_note frame names both. A daemon that ends before it lands loses
// it, with no word. So the Studio keeps each steer piko took in a list
// beside the chat's messages (conversations/pikosteers.go) until it sees
// what became of it:
//
//   - its frame: user_note (landed: the session's history has it, and the
//     chat's fill brings it in as it does today) or user_note_withdrawn
//     (taken back), in the turn the Studio follows, drops it;
//   - a take-back through the Studio (POST /direction/withdraw) drops the
//     ids piko says it took back;
//   - else a read of the session, at the end of a turn the Studio
//     followed and as the chat is opened, settles it (settleSteers): still
//     waiting in the running turn, kept; taken back, dropped; in the
//     history, dropped; otherwise lost, and it goes into the chat as a
//     message not sent, after its turn, where the session's view offers
//     it with Retry.
//
// piko's note ids start again at note-1 with each daemon, in the same
// session too, so a steer is known by its session, note id and turn; a
// frame drops only a steer of its own turn, and one whose turn the Studio
// did not know is left to the read.

// steerLandedFor is how long a frame that a steer landed is kept for the
// steer's answer, which may come after it (Send now, or a steer given as
// the turn ends).
const steerLandedFor = 2 * time.Minute

func steerKey(session, note, turn string) string {
	return session + "\x00" + note + "\x00" + turn
}

// runningTurn is the turn the Studio follows in the chat that runs now
// (not waiting behind another, not withdrawn), by piko's id for it ("" where
// piko has not named it yet), with the chat's message for it ("" for no
// such turn).
func (m *Module) runningTurn(convID string) (turn, after string) {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	for _, t := range m.pw.turns[convID] {
		if !t.waits && !t.dropped {
			turn = t.id
			if turn == "" {
				turn = t.heardTurn
			}
			if t.parent != nil {
				after = *t.parent
			}
			return turn, after
		}
	}
	return "", ""
}

// lastAsked is the chat's last message of the person's, "" for none: the
// turn a steer was given to where the Studio follows none.
func lastAsked(c *conversations.Conversation) string {
	if c == nil {
		return ""
	}
	for i := len(c.Messages) - 1; i >= 0; i-- {
		if u := c.Messages[i]; u.Role == "user" && !strings.HasPrefix(u.ID, "note-") && !u.Unsent {
			return u.ID
		}
	}
	return ""
}

// lastNamed is the chat's message before msgID: where a message that
// waited for its turn may be in the session's history after.
func lastNamed(c *conversations.Conversation, msgID string) string {
	i := slices.IndexFunc(c.Messages, func(u conversations.Message) bool { return u.ID == msgID })
	for i--; i >= 0; i-- {
		if u := c.Messages[i]; u.Role == "user" && !strings.HasPrefix(u.ID, "note-") {
			return u.ID
		}
	}
	return ""
}

// noteSteer keeps a steer piko took (POST /direction answered with
// delivered and an id), unless its frame came first. The same words
// waiting in the chat's own queue of steers (POST /api/chat/steer, which
// the session's view passed on) leave it, so one steer is kept once.
func (m *Module) noteSteer(r *http.Request, c *conversations.Conversation, body, answer any) {
	if c == nil || c.ID == "" || c.PWCode == nil || !jsonv.Truthy(jsonv.Path(answer, "delivered")) {
		return
	}
	note := jsonv.String(jsonv.Path(answer, "id"))
	text := jsonv.String(jsonv.Path(body, "text"))
	if note == "" || strings.TrimSpace(text) == "" {
		return
	}
	session := c.PWCode.Session
	m.Conv.WithdrawSteerText(c.ID, text)
	m.dropQueuedText(c.ID, text)
	turn, after := m.runningTurn(c.ID)
	if after == "" {
		after = lastAsked(m.Conv.Get(c.ID))
	}
	m.pw.mu.Lock()
	_, landed := m.pw.steerLanded[steerKey(session, note, turn)]
	m.pw.mu.Unlock()
	if landed && turn != "" {
		return
	}
	owner := ""
	if u := user(r); u != nil {
		owner = u.Username
	}
	m.Conv.AddPikoSteer(c.ID, conversations.PikoSteer{Session: session, Note: note, Turn: turn, After: after, At: m.Conv.Now(),
		Text: text, Pictures: len(jsonv.Arr(jsonv.Path(body, "images"))), Owner: owner})
}

// steerWithdrawn drops the steers piko says it took back (POST
// /direction/withdraw answered {"withdrawn":[ids]}), of the turn that runs.
func (m *Module) steerWithdrawn(c *conversations.Conversation, answer any) {
	if c == nil || c.PWCode == nil {
		return
	}
	turn, _ := m.runningTurn(c.ID)
	for _, x := range jsonv.Arr(jsonv.Path(answer, "withdrawn")) {
		m.steerSeen(c.ID, c.PWCode.Session, jsonv.String(x), turn)
	}
}

// steerSeen is a frame that a steer landed in the turn, or was taken back:
// its entry, of that turn, goes, and the frame is kept a moment for an
// answer that comes after it.
func (m *Module) steerSeen(convID, session, note, turn string) {
	if note == "" || turn == "" {
		return
	}
	now := time.Now()
	m.pw.mu.Lock()
	if m.pw.steerLanded == nil {
		m.pw.steerLanded = map[string]time.Time{}
	}
	for k, at := range m.pw.steerLanded {
		if now.Sub(at) > steerLandedFor {
			delete(m.pw.steerLanded, k)
		}
	}
	m.pw.steerLanded[steerKey(session, note, turn)] = now
	m.pw.mu.Unlock()
	m.Conv.DropPikoSteers(convID, func(p conversations.PikoSteer) bool {
		return p.Session == session && p.Note == note && p.Turn == turn
	})
}

// dropQueuedText takes a steer kept from the chat's queue with these words
// off the list (the first): the page passed it on to piko after all.
func (m *Module) dropQueuedText(convID, text string) {
	if !m.Conv.HasPikoSteers(convID) {
		return
	}
	done := false
	m.Conv.DropPikoSteers(convID, func(p conversations.PikoSteer) bool {
		if done || !queuedSteer(p) || strings.TrimSpace(p.Text) != strings.TrimSpace(text) {
			return false
		}
		done = true
		return true
	})
}

// dropWaiting takes a message that waited for its turn off the list: the
// turn began, or the message was taken back.
func (m *Module) dropWaiting(convID, msgID string) {
	if !m.Conv.HasPikoSteers(convID) {
		return
	}
	m.Conv.DropPikoSteers(convID, func(p conversations.PikoSteer) bool { return p.Message == msgID })
}

// queuedNote begins the note of a steer that waited in the chat's own
// queue (POST /api/chat/steer), which only the Studio's assistant takes in:
// in a piko chat the page hands it to the session's view as it opens, or
// sends it after the reply. A page that left before either, or a reply
// that failed, leaves it there, and it goes with the reply's request. So
// the Studio keeps each as the request ends (keepQueued) until the chat's
// record says the page sent it, or else as a message not sent, after its
// turn (settleQueued). piko never had it, so no read of the session
// settles it.
const queuedNote = "queue-"

func queuedSteer(p conversations.PikoSteer) bool { return strings.HasPrefix(p.Note, queuedNote) }

// queueGraceDefault is how long a steer left in the chat's queue waits for
// the page to send it after the reply, before it is kept as not sent.
const queueGraceDefault = 3 * time.Second

func (m *Module) queueGrace() time.Duration {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if m.pw.queueGrace > 0 {
		return m.pw.queueGrace
	}
	return queueGraceDefault
}

// noSession is the session of a steer kept in a chat that has none.
const noSession = "none"

// keepQueued keeps what the chat's queue of steers holds as a piko chat's
// request for msgID ends, its last (the queue goes with the last answer):
// each after the turn that runs, else after msgID. A moment later what the
// page did not send is settled.
func (m *Module) keepQueued(r *http.Request, convID, msgID string) {
	left := m.Conv.TakeLeftSteers(convID)
	if len(left) == 0 {
		return
	}
	c := m.Conv.Get(convID)
	if c == nil {
		return
	}
	session := noSession
	if c.PWCode != nil && c.PWCode.Session != "" {
		session = c.PWCode.Session
	}
	turn, after := m.runningTurn(convID)
	if after == "" {
		after = msgID
	}
	owner := ""
	if u := user(r); u != nil {
		owner = u.Username
	}
	for _, q := range left {
		if strings.TrimSpace(q.Text) == "" {
			continue
		}
		m.Conv.AddPikoSteer(convID, conversations.PikoSteer{Session: session, Note: queuedNote + q.ID, Turn: turn, After: after,
			At: m.Conv.Now(), Text: q.Text, Owner: owner})
	}
	grace := m.queueGrace()
	m.pw.mu.Lock()
	if m.pw.queuedAt == nil {
		m.pw.queuedAt = map[string]time.Time{}
	}
	m.pw.queuedAt[convID] = time.Now()
	m.pw.mu.Unlock()
	m.pw.bg.Go(func() {
		time.Sleep(grace)
		m.settleQueued(convID)
	})
}

// settleQueued settles the steers kept from the chat's queue, once no
// request answers in the chat, the Studio follows no turn of it, and the
// page has had its moment: one the page sent after the reply (the record
// has a message of the person's after its turn with its words) goes; the
// rest go into the chat as messages not sent, after their turn.
func (m *Module) settleQueued(convID string) {
	if convID == "" || !m.Conv.HasPikoSteers(convID) || m.Conv.Answering(convID) || m.following(convID) {
		return
	}
	c := m.Conv.Get(convID)
	if c == nil {
		return
	}
	grace := m.queueGrace()
	m.pw.mu.Lock()
	kept, ok := m.pw.queuedAt[convID]
	if ok && time.Since(kept) >= grace {
		delete(m.pw.queuedAt, convID)
	}
	m.pw.mu.Unlock()
	if ok && time.Since(kept) < grace {
		return
	}
	var settled, lost []conversations.PikoSteer
	for _, p := range m.Conv.PikoSteers(convID) {
		if !queuedSteer(p) {
			continue
		}
		settled = append(settled, p)
		if !sentLater(c, p) {
			lost = append(lost, p)
		}
	}
	if len(settled) == 0 {
		return
	}
	gone := m.Conv.DropPikoSteers(convID, func(p conversations.PikoSteer) bool { return slices.ContainsFunc(settled, p.Same) })
	for _, p := range lost {
		if !slices.ContainsFunc(gone, p.Same) {
			continue
		}
		id := m.Conv.SteerUnsent(convID, p)
		m.A.Log.Info("piko chat: a message that waited in the chat's queue, which never went, is kept as not sent", "conversation", convID, "message", id)
	}
}

// sentLater is whether the chat has a message of the person's after the
// steer's turn with the steer's words: the page sent it from its queue,
// alone or with others a blank line apart.
func sentLater(c *conversations.Conversation, p conversations.PikoSteer) bool {
	want := strings.TrimSpace(p.Text)
	i := slices.IndexFunc(c.Messages, func(u conversations.Message) bool { return u.ID == p.After })
	for i++; i < len(c.Messages); i++ {
		u := c.Messages[i]
		if u.Role != "user" || u.Content == nil {
			continue
		}
		said := strings.TrimSpace(*u.Content)
		if said == want || slices.ContainsFunc(strings.Split(said, "\n\n"), func(x string) bool { return strings.TrimSpace(x) == want }) {
			return true
		}
	}
	return false
}

// steersAfter settles the chat's steers when a turn the Studio followed
// ends, by one read of the session; none is read where the chat has none
// waiting, or where the Studio follows another turn of it, whose own end
// settles them.
func (m *Module) steersAfter(t *pwTurn) {
	if t.convID == "" || t.link == nil || !m.Conv.HasPikoSteers(t.convID) {
		return
	}
	client := t.client
	if client == nil {
		client = t.reads
	}
	if client == nil {
		return
	}
	m.pw.bg.Go(func() {
		// A chat's first reply is still answered until its request has
		// ended, a moment after the turn.
		for i := 0; i < 50 && m.Conv.Answering(t.convID); i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if m.following(t.convID) {
			return
		}
		m.settleQueued(t.convID)
		if !slices.ContainsFunc(m.Conv.PikoSteers(t.convID), func(p conversations.PikoSteer) bool { return !queuedSteer(p) }) {
			return
		}
		readAt := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		d, err := pwcode.GetSession(ctx, client, t.link.Session)
		if err != nil {
			return
		}
		m.settleSteers(t.convID, d, readAt)
	})
}

// settleSteers settles the chat's steers by a read of its session d (its
// detail, with the history or its tail) that began at readAt: each still
// waiting in the turn that runs is kept; each taken back in its own turn
// is dropped; each found in the history is dropped; the rest piko lost,
// and each goes into the chat as a message not sent, after its turn. A
// steer given after the read began, or while the Studio follows a turn of
// the chat (whose frames say), is left; so are all where the session is
// open elsewhere.
func (m *Module) settleSteers(convID string, d any, readAt time.Time) {
	if convID == "" || d == nil || !m.Conv.HasPikoSteers(convID) {
		return
	}
	if m.Conv.Answering(convID) || m.following(convID) {
		return
	}
	m.settleQueued(convID)
	c := m.Conv.Get(convID)
	if c == nil || c.PWCode == nil {
		return
	}
	status := jsonv.String(jsonv.Path(d, "status"))
	if status == "live_elsewhere" || status == "" {
		return
	}
	running := status == "running" || status == "awaiting_approval"
	current := jsonv.String(jsonv.Path(d, "turnId"))
	waiting := map[string]bool{}
	for _, x := range jsonv.Arr(jsonv.Path(d, "steered")) {
		waiting[jsonv.String(jsonv.Path(x, "noteId"))] = true
	}
	queued := map[string]bool{}
	for _, x := range jsonv.Arr(jsonv.Path(d, "queued")) {
		queued[jsonv.String(jsonv.Path(x, "turnId"))] = true
	}
	withdrawn := map[string]bool{}
	for _, x := range jsonv.Arr(jsonv.Path(d, "withdrawnNoteIds")) {
		withdrawn[jsonv.String(x)] = true
	}
	history := jsonv.Arr(jsonv.Path(d, "history"))
	// What the history's messages of the person's are: by piko's id, those
	// the chat holds are taken.
	taken := map[int]bool{}
	held := map[string]bool{}
	for _, u := range c.Messages {
		if u.PikoMessage != "" {
			held[u.PikoMessage] = true
		}
	}
	at := map[string]int{}
	for i, x := range history {
		if jsonv.String(jsonv.Path(x, "kind")) != "user" {
			continue
		}
		id := jsonv.String(jsonv.Path(x, "messageId"))
		if held[id] {
			taken[i] = true
		}
		if id != "" {
			at[id] = i
		}
	}
	// from is where a steer of the chat's message after may be in the
	// history: after that turn's own message there, or after the last of
	// the chat's messages before it that piko named; the whole history
	// where none is in it.
	from := func(after string) int {
		i := slices.IndexFunc(c.Messages, func(u conversations.Message) bool { return u.ID == after })
		for ; i >= 0; i-- {
			if u := c.Messages[i]; u.Role == "user" && u.PikoMessage != "" {
				if k, ok := at[u.PikoMessage]; ok {
					return k + 1
				}
				return 0
			}
		}
		return 0
	}
	steers := m.Conv.PikoSteers(convID)
	settled := map[int]bool{}
	var lost []conversations.PikoSteer
	for k, p := range steers {
		if queuedSteer(p) {
			// piko never had it (settleQueued).
			continue
		}
		if p.Session != c.PWCode.Session {
			// Of a session the chat left: nothing reads it any more.
			settled[k] = true
			continue
		}
		if given, err := time.Parse(time.RFC3339Nano, p.At); err == nil && given.After(readAt) {
			continue
		}
		if p.Message != "" {
			// A message that waits for its own turn: still in piko's queue,
			// or its turn runs.
			if !slices.ContainsFunc(c.Messages, func(u conversations.Message) bool { return u.ID == p.Message && !u.Unsent }) {
				settled[k] = true
				continue
			}
			if queued[p.Turn] || (running && p.Turn == current) {
				continue
			}
		}
		ownTurn := p.Turn != "" && p.Turn == current
		mayBeOwn := p.Message == "" && (ownTurn || p.Turn == "")
		if running && mayBeOwn && waiting[p.Note] {
			continue
		}
		if p.Message == "" && ownTurn && withdrawn[p.Note] {
			settled[k] = true
			continue
		}
		found := -1
		start := from(p.After)
		if p.Message != "" {
			start = from(lastNamed(c, p.Message))
		}
		for i := start; i < len(history); i++ {
			x := history[i]
			said := strings.TrimSpace(jsonv.String(jsonv.Path(x, "text")))
			// A message the Studio sent may have gone with words of its own
			// before the person's (the turns the session missed, its
			// instructions); a steer goes as it was given.
			same := said == strings.TrimSpace(p.Text) || (p.Message != "" && strings.HasSuffix(said, strings.TrimSpace(p.Text)))
			if !taken[i] && jsonv.String(jsonv.Path(x, "kind")) == "user" && same {
				found = i
				break
			}
		}
		if found >= 0 {
			taken[found] = true
			settled[k] = true
			continue
		}
		if running && mayBeOwn {
			// Not in the turn's list nor in its history while it runs: left
			// for its end.
			continue
		}
		settled[k] = true
		lost = append(lost, p)
	}
	if len(settled) == 0 {
		return
	}
	gone := m.Conv.DropPikoSteers(convID, func(p conversations.PikoSteer) bool {
		for k := range settled {
			if steers[k].Same(p) {
				return true
			}
		}
		return false
	})
	for _, p := range lost {
		if !slices.ContainsFunc(gone, p.Same) {
			// Settled by another read meanwhile.
			continue
		}
		if p.Message != "" {
			m.Conv.MarkUnsent(convID, p.Message)
			m.A.Log.Info("piko chat: a message that waited for its turn, which piko lost, is kept as not sent", "conversation", convID, "session", p.Session, "message", p.Message)
			continue
		}
		id := m.Conv.SteerUnsent(convID, p)
		m.A.Log.Info("piko chat: a steer piko lost is kept as not sent", "conversation", convID, "session", p.Session, "message", id)
	}
}
