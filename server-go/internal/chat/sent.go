package chat

import (
	"encoding/json"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// sentMessage is a message of the person's as a turn's request brings it.
type sentMessage struct {
	id        string
	parent    *string
	hasParent bool
	// content is "" for content that is not text.
	content  string
	attached []string
	// retryOf is the failed message whose Retry, held while a reply was
	// written, this is (conversations.RetriedAs).
	retryOf string
}

// sentWith reads the person's messages a turn brings: its own (the last
// of theirs), and those just before it, after the last message that is
// not theirs. Those are the ones sent while a new chat was made or a reply
// was written, which the page holds and sends together after the reply.
// afterReply is that such a message comes before them.
func sentWith(msgs []json.RawMessage) (before []sentMessage, own sentMessage, afterReply bool) {
	read := func(b json.RawMessage) (sentMessage, string) {
		var mm struct {
			Role          string          `json:"role"`
			Content       any             `json:"content"`
			AttachmentIDs []string        `json:"attachment_ids"`
			ID            string          `json:"id"`
			ParentID      json.RawMessage `json:"parent_id"`
			RetryOf       string          `json:"retry_of"`
		}
		if json.Unmarshal(b, &mm) != nil {
			return sentMessage{}, ""
		}
		s := sentMessage{id: mm.ID, attached: mm.AttachmentIDs, hasParent: len(mm.ParentID) > 0, retryOf: mm.RetryOf}
		s.content, _ = mm.Content.(string)
		if s.hasParent {
			var p *string
			_ = json.Unmarshal(mm.ParentID, &p)
			s.parent = p
		}
		return s, mm.Role
	}
	last := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if s, role := read(msgs[i]); role == "user" {
			own, last = s, i
			break
		}
	}
	for i := last - 1; i >= 0; i-- {
		s, role := read(msgs[i])
		if role != "user" {
			afterReply = true
			break
		}
		before = append([]sentMessage{s}, before...)
	}
	return before, own, afterReply
}

// recordTurn keeps the person's messages a turn brings, each once, in the
// order sent and with their attachments: those before its own (see
// conversations.RecordSent), then its own. It answers its own message and
// the ids of those kept before it.
func (m *Module) recordTurn(r *http.Request, convID string, body *streamBody, owner string) (sentMessage, []string) {
	before, own, afterReply := sentWith(body.Messages)
	sent := make([]conversations.Sent, len(before))
	for i, s := range before {
		sent[i] = conversations.Sent{ID: s.id, ParentID: s.parent, HasParent: s.hasParent, Content: s.content, Attachments: m.attachmentRefs(r, s.attached)}
	}
	ownID := deref(body.UserMessageID)
	kept, parent := m.Conv.RecordSent(convID, ownID, own.content, body.ParentMessageID, sent, afterReply, owner)
	m.Conv.RecordUserTurnWith(convID, ownID, own.content, parent, owner, m.attachmentRefs(r, own.attached))
	if again := deref(body.RetryOf); again != "" && ownID != "" && again != ownID {
		m.Conv.RetriedAs(convID, again, ownID)
	}
	for _, s := range before {
		if s.retryOf != "" && s.id != "" && s.retryOf != s.id {
			m.Conv.RetriedAs(convID, s.retryOf, s.id)
		}
	}
	return own, kept
}

// keepRefused keeps the person's messages a turn brings, as recordTurn
// does, each as not sent, where the Studio refuses the turn before it is
// kept (piko or a harness cannot answer, sign-in is needed): the chat
// then has them, with Retry, after the person leaves it or closes the
// window. The chat's engine is left as it was. why is what the page is
// told, which the turn's own message says again when the chat is read
// (install: the way on is Install piko, not installed here or gone). A
// resumed approval brings no message, and the request was refused already
// where the chat is not the person's (stream).
func (m *Module) keepRefused(r *http.Request, convID string, body *streamBody, why string, install bool) {
	ownID := deref(body.UserMessageID)
	if _, isResume := body.Resume.(map[string]any); isResume || convID == "" || ownID == "" {
		return
	}
	owner := ""
	if u := user(r); u != nil {
		owner = u.Username
	}
	_, kept := m.recordTurn(r, convID, body, owner)
	m.markRefused(convID, ownID, kept, why, install)
}

// markRefused keeps a turn's messages (kept, then its own, ownID) as not
// sent, in that turn, and why the turn was refused on its own ("" for
// nothing to say again; install: the way on is Install piko).
func (m *Module) markRefused(convID, ownID string, kept []string, why string, install bool) {
	for _, id := range append(slices.Clone(kept), ownID) {
		if id != "" {
			m.Conv.MarkUnsentIn(convID, id, ownID)
		}
	}
	m.Conv.MarkRefused(convID, ownID, why, install)
}

// together is the text and attachments of the person's messages that go
// to an engine sent one message a turn (piko, an outside harness): those
// that go with its own message (conversations.GoesWith), oldest first,
// then its own, the texts a blank line apart; and the ids of those that
// went with it.
func (m *Module) together(convID, ownID string, own sentMessage, kept []string) (string, []string, []string) {
	with := m.Conv.GoesWith(convID, ownID, kept)
	if len(with) == 0 {
		return own.content, own.attached, nil
	}
	var texts, attached, ids []string
	for _, w := range with {
		if t := strings.TrimSpace(w.Text()); t != "" {
			texts = append(texts, w.Text())
		}
		attached = append(attached, attachmentIDsOf(w.Attachments)...)
		ids = append(ids, w.ID)
	}
	if strings.TrimSpace(own.content) != "" {
		texts = append(texts, own.content)
	}
	return strings.Join(texts, "\n\n"), append(attached, own.attached...), ids
}

// attachmentIDsOf is the ids of a stored message's attachments.
func attachmentIDsOf(b json.RawMessage) []string {
	var refs []struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(b, &refs)
	var out []string
	for _, a := range refs {
		if a.ID != "" {
			out = append(out, a.ID)
		}
	}
	return out
}

// attachmentRefs is the attachments ids name, as the page shows them on a
// message, for the chat to keep: nil for none.
func (m *Module) attachmentRefs(r *http.Request, ids []string) json.RawMessage {
	if len(ids) == 0 {
		return nil
	}
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		lib, rel, err := decodeAttachID(id)
		if err != nil {
			continue
		}
		// The size and time only of a file the chat's attachments folder
		// holds itself.
		var ref *attachRef
		if lib == "" && path.Dir(path.Clean(rel)) == attachDir {
			ref = m.refFor(rel)
		}
		if ref != nil {
			out = append(out, ref.obj)
			continue
		}
		out = append(out, reqbody.O("id", id, "filename", path.Base(rel), "contentType", kb.MimeFor(rel), "size", 0))
	}
	if len(out) == 0 {
		return nil
	}
	b, _ := json.Marshal(out)
	return b
}
