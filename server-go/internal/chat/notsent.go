package chat

import (
	"encoding/json"
	"strings"
)

// withoutUnsent is the messages a turn's request brings, for the model,
// without the person's messages that were not sent: one the model failed
// on stays in the chat as history, and it goes to the model only once, as
// the message its Retry sends. The request's messages carry no ids, so they
// are matched to the chat's in their order, by their words; the turn's own
// message (the last of the person's) always goes.
func (m *Module) withoutUnsent(convID, ownID string, msgs []json.RawMessage) []json.RawMessage {
	c := m.Conv.Get(convID)
	if c == nil {
		return msgs
	}
	type said struct {
		text string
		drop bool
	}
	var theirs []said
	for _, cm := range c.Messages {
		if cm.Role == "user" && !strings.HasPrefix(cm.ID, "note-") {
			theirs = append(theirs, said{cm.Text(), cm.Unsent || cm.ID == ownID})
		}
	}
	read := func(b json.RawMessage) (role string, text string, ok bool) {
		var mm struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(b, &mm) != nil {
			return "", "", false
		}
		text, ok = mm.Content.(string)
		return mm.Role, text, ok
	}
	last := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if role, _, _ := read(msgs[i]); role == "user" {
			last = i
			break
		}
	}
	var out []json.RawMessage
	j := 0
	for i, b := range msgs {
		if role, text, ok := read(b); i < last && role == "user" && ok {
			found := -1
			for k := j; k < len(theirs); k++ {
				if theirs[k].text == text {
					found = k
					break
				}
			}
			if found >= 0 {
				j = found + 1
				if theirs[found].drop {
					continue
				}
			}
		}
		out = append(out, b)
	}
	return out
}
