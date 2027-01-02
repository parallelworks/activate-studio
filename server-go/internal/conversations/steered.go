package conversations

import "slices"

// maxSteered is how many steers' words a chat keeps; the oldest go first
// past it, long since in the chat as messages.
const maxSteered = 100

// KeepSteered keeps the words of a steer of the person's that piko took
// into a turn, as the person sent them, once each.
func (s *Store) KeepSteered(conversationID, text string) {
	if text == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || slices.Contains(c.Steered, text) {
		return
	}
	c.Steered = append(slices.Clone(c.Steered), text)
	if len(c.Steered) > maxSteered {
		c.Steered = c.Steered[len(c.Steered)-maxSteered:]
	}
	s.persist()
}
