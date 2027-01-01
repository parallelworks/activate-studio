package conversations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// keptName is the file beside conversations.json that keeps, for each chat
// on an endpoint of piko's, what a version before v1.236.1 does not know
// and so drops from its link when it writes the chats (after a roll back
// to it): the session, the endpoint and its address. An older version
// neither reads nor writes this file, so a later start puts them back.
const keptName = "conversations-endpoints.json"

// keptEndpoint is one chat's entry in the kept file.
type keptEndpoint struct {
	Owner       string `json:"owner,omitempty"`
	Session     string `json:"session"`
	Endpoint    string `json:"endpoint"`
	EndpointURL string `json:"endpointUrl,omitempty"`
}

// keepable: a link the Studio made on an endpoint of piko's, which the
// kept file holds; a relayed or continued session is never one.
func keepable(l *PWCodeLink) bool {
	return l != nil && l.Endpoint != "" && l.Session != "" && !l.Relay && !l.Continued
}

func ownerOf(c *Conversation) string {
	if c.Owner == nil {
		return ""
	}
	return *c.Owner
}

// readKept is the kept file's entries by conversation id; a file missing
// is none. One there that cannot be read, or is not JSON, is none too, and
// keptErr says why (unread.Read, which logs it and tells administrators).
// Call with mu.
func (s *Store) readKept() map[string]keptEndpoint {
	b, err := unread.Read(filepath.Dir(s.kept), s.kept, false, isKept)
	if s.keptErr = err; err != nil || b == nil {
		return nil
	}
	var kept map[string]keptEndpoint
	_ = json.Unmarshal(b, &kept)
	return kept
}

// isKept is whether b is a kept file.
func isKept(b []byte) bool {
	var v map[string]keptEndpoint
	return json.Unmarshal(b, &v) == nil
}

// restoreKept puts back the endpoint of each link that has none where the
// kept file has an entry for its chat, of the same owner and the same
// session: an older version wrote the chats without it. A link with
// another session, or a relayed or continued one, gets nothing. Call with
// mu, before all is the store's.
func (s *Store) restoreKept(all []*Conversation) {
	restoreFrom(all, s.readKept())
}

func restoreFrom(all []*Conversation, kept map[string]keptEndpoint) {
	if len(kept) == 0 {
		return
	}
	for _, c := range all {
		l := c.PWCode
		if l == nil || l.Endpoint != "" || l.Session == "" || l.Relay || l.Continued {
			continue
		}
		e, ok := kept[c.ID]
		if !ok || e.Endpoint == "" || e.Session != l.Session || e.Owner != ownerOf(c) {
			continue
		}
		l.Endpoint, l.EndpointURL = e.Endpoint, e.EndpointURL
	}
}

// writeKept writes the kept file from the links, as conversations.json was
// just written or read: an entry goes with its chat, and with its link's
// endpoint (the person moved the chat to another model, or another
// session); while a chats file is not read, the entries of chats not in
// memory stay. It is written only where it changes, through a rename, with
// the chats' mode. Call with mu, then writeMu, as persist takes them.
//
// A kept file that could not be read is never written over: it is looked
// at again first, and once it reads its entries are put back as at a start
// (restoreKept). One not JSON is kept aside first (unread.MakeWay).
func (s *Store) writeKept() {
	if s.keptErr != nil {
		kept := s.readKept()
		switch {
		case s.keptErr == nil:
			restoreFrom(s.all, kept)
		case unread.Refuses(s.keptErr):
			return
		case unread.MakeWay(filepath.Dir(s.kept), s.kept, isKept, s.keptErr) != nil:
			return
		}
		s.keptErr, s.keptWritten = nil, nil
	}
	kept := map[string]keptEndpoint{}
	for _, c := range s.all {
		if keepable(c.PWCode) {
			l := c.PWCode
			kept[c.ID] = keptEndpoint{Owner: ownerOf(c), Session: l.Session, Endpoint: l.Endpoint, EndpointURL: l.EndpointURL}
		}
	}
	if s.keptWritten == nil {
		// The first write of this run: what is there now, if anything.
		s.keptWritten, _ = os.ReadFile(s.kept)
		if s.keptWritten == nil {
			s.keptWritten = []byte("{}")
		}
	}
	// The entries of chats in a file not read stay (unread.go).
	s.keptNotRead(kept)
	b, err := jsonobj.Marshal(kept)
	if err != nil {
		return
	}
	if string(b) == string(s.keptWritten) {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.kept, os.Getpid())
	os.Remove(tmp)
	if os.WriteFile(tmp, b, private) != nil {
		return
	}
	if os.Rename(tmp, s.kept) == nil {
		s.keptWritten = b
	} else {
		os.Remove(tmp)
	}
}
