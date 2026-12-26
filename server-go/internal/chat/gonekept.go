package chat

import (
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A message sent, with sign-in, to a chat the Studio does not have (deleted
// in another tab, say, or one of someone else's) is kept in a new chat of
// the sender's, under an id the Studio makes, as not sent with Retry. The
// new chat holds only that message, with the files the person may still
// read: none of the page's earlier messages, which the Studio cannot vouch
// for and which may be what the person deleted.

// goneKeptSaid is the answer to such a message, which the page shows.
const goneKeptSaid = "This chat is no longer on the Studio. Your message is kept in a new chat, without the earlier messages."

// goneHeldSaid is that answer while the Studio cannot save its chats (the
// chats file could not be read or moved aside): the new chat lasts only
// until the Studio stops.
const goneHeldSaid = "This chat is no longer on the Studio. Your message is in a new chat, without the earlier messages, but the Studio cannot save its chats just now, so that chat is kept only until the Studio stops."

// goneKeptWhy is what the kept message says in the new chat.
const goneKeptWhy = "Not sent: the chat this was written in is no longer on the Studio, so it is kept here, without the earlier messages."

// maxGoneKept is how many chats no longer there the Studio remembers the
// new chat of, so a page that sends to one again does not make another.
const maxGoneKept = 256

// goneKey is a chat no longer there as one person sent to it.
type goneKey struct{ who, gone string }

// goneKept is the new chat each chat no longer there was kept in, for the
// person who sent to it; mu also makes the sends to one chat one at a time.
type goneKept struct {
	mu    sync.Mutex
	in    map[goneKey]string
	order []goneKey
}

func (g *goneKept) put(k goneKey, id string) {
	if g.in == nil {
		g.in = map[goneKey]string{}
	}
	if _, ok := g.in[k]; !ok {
		g.order = append(g.order, k)
	}
	g.in[k] = id
	for len(g.order) > maxGoneKept {
		delete(g.in, g.order[0])
		g.order = g.order[1:]
	}
}

// keepGone answers a send to chat id, which ownChat did not find (err), by
// keeping its message in a new chat (or in the one a send to id made
// before), and says whether it did. A refusal that is not "not found", a
// visitor, a resumed approval and a send with no message of the person's
// are left to their own answer.
func (m *Module) keepGone(w http.ResponseWriter, r *http.Request, id string, body *streamBody, err error) bool {
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound || !m.Convs.AuthEnabled() {
		return false
	}
	u := user(r)
	if u == nil || u.Username == "" {
		return false
	}
	if _, isResume := body.Resume.(map[string]any); isResume {
		return false
	}
	_, own, _ := sentWith(body.Messages)
	if strings.TrimSpace(own.content) == "" && len(own.attached) == 0 {
		return false
	}
	ownID := deref(body.UserMessageID)
	if ownID == "" {
		ownID = conversations.UUID()
	}
	files, missing := m.readableAttachments(r, own.attached)
	said, why := goneKeptSaid, goneKeptWhy
	if len(missing) > 0 {
		gone := "The file " + missing[0] + " is not there."
		if len(missing) > 1 {
			gone = "The files " + strings.Join(missing, ", ") + " are not there."
		}
		said, why = said+" "+gone, why+" "+gone
	}

	m.gone.mu.Lock()
	defer m.gone.mu.Unlock()
	key := goneKey{u.Username, id}
	var c *conversations.Conversation
	if was := m.gone.in[key]; was != "" {
		// The person's still, and not deleted since.
		c, _ = m.ownChat(r, was)
	}
	if c == nil {
		c = m.Conv.Create(nil, u.Username)
		m.gone.put(key, c.ID)
	}
	retryOf := deref(body.RetryOf)
	// Sent again, or a Retry of a message kept there: it is there once.
	there := slices.ContainsFunc(c.Messages, func(x conversations.Message) bool {
		return x.ID == ownID || retryOf != "" && x.ID == retryOf
	})
	if !there {
		var parent *string
		if n := len(c.Messages); n > 0 {
			parent = &c.Messages[n-1].ID
		}
		m.Conv.RecordUserTurnWith(c.ID, ownID, own.content, parent, u.Username, m.attachmentRefs(r, files))
		m.markRefused(c.ID, ownID, nil, why, false)
	}
	if m.Conv.InMemoryOnly() {
		said = strings.Replace(said, goneKeptSaid, goneHeldSaid, 1)
	}
	_ = reqbody.JSON(w, http.StatusNotFound, reqbody.O("error", said, "keptIn", c.ID))
	return true
}

// readableAttachments splits the attachment ids a message came with into
// those the person in r may read now and the names of the others, which
// are not there for them (gone, or another person's).
func (m *Module) readableAttachments(r *http.Request, ids []string) (ok []string, missing []string) {
	for _, id := range ids {
		lib, rel, err := decodeAttachID(id)
		if err != nil {
			continue
		}
		if m.mayReadAttachment(r, lib, rel) {
			ok = append(ok, id)
		} else {
			missing = append(missing, path.Base(rel))
		}
	}
	return ok, missing
}

// mayReadAttachment says whether the attachment at rel, in the person's
// space lib or the main library (""), is a file they may read now.
func (m *Module) mayReadAttachment(r *http.Request, lib, rel string) bool {
	if lib != "" {
		l, err := spaceNamed(r, lib)
		if err != nil || kb.SpaceFiles == nil {
			return false
		}
		ents, err := kb.SpaceFiles.List(r, l, path.Dir(rel))
		if err != nil {
			return false
		}
		return slices.ContainsFunc(ents, func(e kb.Entry) bool { return e.Type == "file" && e.Name == path.Base(rel) })
	}
	abs, err := kb.ResolveShared(reqCtx(r), m.foldersOn(), rel, m.kbRoot())
	if err != nil {
		return false
	}
	st, err := reach.Stat(m.kbRoot(), abs)
	return err == nil && st.Mode().IsRegular()
}
