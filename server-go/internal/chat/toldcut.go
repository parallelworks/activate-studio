package chat

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// The words the Studio adds after what the person typed, behind
// relayInstructionsHead (its instructions to a relayed session, a change
// of Scope, a new chat's Scope), are for the session only. piko keeps the
// message whole, and hands it back whole: in the feed's user_message, in
// the session's history and its queued messages. The page never gets
// them: each string the Studio passes on from a session that has the
// head is cut there, in the feed, the session's detail, its transcript
// and what a request answers. piko's package matches its own copy of a
// message sent to the echo by its words until the send's answer names
// its turn: a message with words behind the head would be drawn twice.
// The turns carried in front of the person's words stay; the page draws
// them (carried.ts). The Studio's own readers of a session read it
// whole, as before.

// toldEscaped is relayInstructionsHead as it is inside a JSON string.
var toldEscaped = func() []byte {
	b, _ := json.Marshal(relayInstructionsHead)
	return b[1 : len(b)-1]
}()

// toldMark is the part of the head that reads the same in JSON, for a
// quick look before anything is cut.
var toldMark = strings.TrimSpace(relayInstructionsHead)

// cutTold is s without the Studio's words after what the person typed.
func cutTold(s string) string {
	typed, _, _ := strings.Cut(s, relayInstructionsHead)
	return typed
}

// cutToldOf is v (a decoded JSON value) with each string that has the head
// cut there. v is not changed: what is cut is a copy, one level deep
// along the way to each string cut, and v itself when nothing is, as the
// Studio's readers of a session may still hold parts of it (fillOnOpen
// reads its history past the request).
func cutToldOf(v any) any {
	c, _ := cutToldCopy(v)
	return c
}

// cutToldCopy is cutToldOf, and whether anything was cut.
func cutToldCopy(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		if strings.Contains(x, relayInstructionsHead) {
			return cutTold(x), true
		}
	case *jsonv.Object:
		var c *jsonv.Object
		for _, k := range x.Keys() {
			e, _ := x.Get(k)
			if n, cut := cutToldCopy(e); cut {
				if c == nil {
					c = x.Clone()
				}
				c.Set(k, n)
			}
		}
		if c != nil {
			return c, true
		}
	case []any:
		var c []any
		for i, e := range x {
			if n, cut := cutToldCopy(e); cut {
				if c == nil {
					c = append([]any(nil), x...)
				}
				c[i] = n
			}
		}
		if c != nil {
			return c, true
		}
	}
	return v, false
}

// cutToldFrame is a feed frame (JSON text) with each string that has the
// head cut there; a frame without it is the same string.
func cutToldFrame(s string) string {
	if !strings.Contains(s, toldMark) {
		return s
	}
	var b bytes.Buffer
	w := &toldCutter{out: &b}
	w.Write([]byte(s))
	w.Flush()
	return b.String()
}

// toldCutter passes JSON text on to out with each string that has the head
// (as JSON writes it, toldEscaped) cut there: the head and what follows it
// up to the string's closing quote are left out. What holds no head is
// passed on as it is, held back only as long as it may be the start of
// one; Flush passes that on.
type toldCutter struct {
	out io.Writer
	// held: the end of what was written that may begin the head.
	held []byte
	// cutting: inside a string after the head, up to its closing quote;
	// escaped: the byte before was a backslash there.
	cutting, escaped bool
}

func (c *toldCutter) Write(p []byte) (int, error) {
	data := p
	if len(c.held) > 0 {
		data = append(c.held, p...)
		c.held = nil
	}
	for len(data) > 0 {
		if c.cutting {
			end := -1
			for i, b := range data {
				switch {
				case c.escaped:
					c.escaped = false
				case b == '\\':
					c.escaped = true
				case b == '"':
					end = i
				}
				if end >= 0 {
					break
				}
			}
			if end < 0 {
				return len(p), nil
			}
			c.cutting, data = false, data[end:]
			continue
		}
		if i := bytes.Index(data, toldEscaped); i >= 0 {
			if _, err := c.out.Write(data[:i]); err != nil {
				return 0, err
			}
			c.cutting, data = true, data[i+len(toldEscaped):]
			continue
		}
		keep := heldFor(data)
		if _, err := c.out.Write(data[:len(data)-keep]); err != nil {
			return 0, err
		}
		c.held = append([]byte(nil), data[len(data)-keep:]...)
		break
	}
	return len(p), nil
}

// Flush passes on what was held back.
func (c *toldCutter) Flush() error {
	if len(c.held) == 0 {
		return nil
	}
	_, err := c.out.Write(c.held)
	c.held = nil
	return err
}

// heldFor is how much of the end of data may be the start of the head.
func heldFor(data []byte) int {
	for n := min(len(data), len(toldEscaped)-1); n > 0; n-- {
		if bytes.HasPrefix(toldEscaped, data[len(data)-n:]) {
			return n
		}
	}
	return 0
}
