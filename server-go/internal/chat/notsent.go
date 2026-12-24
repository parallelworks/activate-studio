package chat

import (
	"encoding/json"
	"strings"
)

// withoutUnsent is the messages a turn's request brings, for the model,
// without the person's messages that were not sent: one the model failed
// on stays in the chat as history, and it goes to the model only once, as
// the message its Retry sends. The turn's own message (the last of the
// person's) always goes.
//
// The page sends each message of the chat's history with the chat's id for
// it (history_id), and what is left out goes by that id: a message not
// sent, and the turn's own message sent again as history. A request
// without those ids (a page loaded before them) is matched by words, in
// order, and has no more of any words left out than the request holds
// beyond the chat's sent messages with those words: a message sent is not
// taken for an unsent one with its words.
func (m *Module) withoutUnsent(convID, ownID string, msgs []json.RawMessage) []json.RawMessage {
	c := m.Conv.Get(convID)
	if c == nil {
		return msgs
	}
	type said struct {
		id, text string
		drop     bool
	}
	var theirs []said
	out := map[string]bool{}
	sent := map[string]int{}
	for _, cm := range c.Messages {
		if cm.Role != "user" || strings.HasPrefix(cm.ID, "note-") {
			continue
		}
		drop := cm.Unsent || cm.ID == ownID
		theirs = append(theirs, said{cm.ID, cm.Text(), drop})
		if drop {
			out[cm.ID] = true
		} else {
			sent[cm.Text()]++
		}
	}
	type asked struct {
		role, id, text string
		isText         bool
	}
	read := func(b json.RawMessage) (a asked) {
		var mm struct {
			Role    string `json:"role"`
			ID      string `json:"history_id"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(b, &mm) == nil {
			a.role, a.id = mm.Role, mm.ID
			a.text, a.isText = mm.Content.(string)
		}
		return a
	}
	last := -1
	byID := false
	for i := len(msgs) - 1; i >= 0; i-- {
		if a := read(msgs[i]); a.role == "user" {
			if last < 0 {
				last = i
			} else if a.id != "" {
				byID = true
			}
		}
	}
	keep := make([]json.RawMessage, 0, len(msgs))
	if byID {
		for i, b := range msgs {
			if a := read(b); i < last && a.role == "user" && out[a.id] {
				continue
			}
			keep = append(keep, b)
		}
		return keep
	}
	// By words: those beyond the chat's sent ones may be left out.
	spare := map[string]int{}
	for i, b := range msgs {
		if a := read(b); i < last && a.role == "user" && a.isText {
			spare[a.text]++
		}
	}
	for w, n := range sent {
		spare[w] -= n
	}
	j := 0
	for i, b := range msgs {
		if a := read(b); i < last && a.role == "user" && a.isText {
			found := -1
			for k := j; k < len(theirs); k++ {
				if theirs[k].text == a.text {
					found = k
					break
				}
			}
			if found >= 0 {
				j = found + 1
				if theirs[found].drop && spare[a.text] > 0 {
					spare[a.text]--
					continue
				}
			}
		}
		keep = append(keep, b)
	}
	return keep
}
