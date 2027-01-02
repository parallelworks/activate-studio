package chat

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// The words the Studio adds for a session only (pwcode/studiowords.go):
// at the end of a message (its instructions to a relayed session, a
// change of Scope, a new chat's Scope), and at the start of a Studio
// tool's answer (a change of Scope the session was not told of,
// tooltold.go), closed by an end with a keyed sum of them. piko keeps
// them and hands them back: in the feed's user_message and tool_end, in
// the session's history, its queued messages and its preview. The page
// never gets them: what the Studio passes on from a session leaves them
// out (cutToldOf), in the feed, the session's detail, its transcript and
// what a request answers, in what the Studio keeps of a turn, and in the
// session lists (ListSessions). Only the Studio's own words are left out
// of what the page shows: the text of a message, at its end, and of a
// Studio tool's answer, at its start. An assistant's text and the
// answers of piko's own tools are as piko gave them. piko's package
// matches its own copy of a message sent to the echo by its words until
// the send's answer names its turn: a message with the Studio's words
// would be drawn twice. The turns carried in front of the person's words
// stay; the page draws them (carried.ts). The Studio's own readers of a
// session read it whole, as before.

// toldSum is the Studio's keyed sum of its words (pwcode.Sum): from the
// server secret, so a session read after a restart still checks; where
// that cannot be read, from a key this process made.
func (m *Module) toldSum() pwcode.Sum {
	return func(kind, words string) string {
		b, err := m.pwSealer().Sum("studio words, "+kind, []byte(words))
		if err != nil {
			h := hmac.New(sha256.New, processKey())
			h.Write([]byte(kind + "\x00" + words))
			b = h.Sum(nil)
		}
		return hex.EncodeToString(b[:pwcode.SumChars/2])
	}
}

// processKey is the key toldSum falls back on.
var processKey = sync.OnceValue(func() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
})

// studioWords is words as the Studio adds them at the end of a message.
func (m *Module) studioWords(words string) string {
	return pwcode.MessageWords(m.toldSum(), words)
}

// studioWordsAbove is a Studio tool's answer (as pwcode.QuotedStudioWords
// made it) with words at its start.
func (m *Module) studioWordsAbove(words, answer string) string {
	return pwcode.AnswerWords(m.toldSum(), words, answer)
}

// cutMessage is a message without the Studio's words at its end.
func (m *Module) cutMessage(s string) string {
	return pwcode.WithoutMessageWords(m.toldSum(), s)
}

// cutAnswer is a Studio tool's answer without the Studio's words at its
// start.
func (m *Module) cutAnswer(s string) string {
	return pwcode.WithoutAnswerWords(m.toldSum(), s)
}

// relayInstructionsHead opens the Studio's words at the end of a
// message.
const relayInstructionsHead = "\n\n" + pwcode.StudioHead + "\n\n"

// toldEndOpen begins the end of the Studio's words.
const toldEndOpen = pwcode.StudioEndOpen

// toldMark is in every string with the Studio's words, for a quick look
// before anything is cut.
const toldMark = pwcode.StudioStart

// previewKey is in a session's JSON with a preview, which piko may have cut
// with less of the Studio's words than toldMark (pwcode.MayHavePreviewWords).
const previewKey = `"preview"`

// cutToldOf is v (a decoded JSON value: what a session's daemon answers,
// a feed frame) without the Studio's words where they are put: the text
// of a message (a history item of kind "user", a frame of type
// "user_message", or an object with neither, as a queued message is), the
// text of a Studio tool's answer (kind "tool_result", whose call, where
// the history has it, is a Studio tool's; type "tool_end" of a Studio
// tool), the person's earlier messages named beside the end of a
// transcript ("prompt", "prompts"), and a session's preview. A tool's
// answer whose call is not in v (a page of a history begins after it) is
// taken as a Studio tool's: only words with the Studio's keyed sum are left
// out of it. v is not changed: what is cut is a
// copy, one level deep along the way to each string cut, and v itself
// when nothing is, as the Studio's readers of a session may still hold
// parts of it (fillOnOpen reads its history past the request).
func (m *Module) cutToldOf(v any) any {
	c, _ := m.toldWalk().copy(v)
	return c
}

// toldWalk walks values for cutToldOf.
func (m *Module) toldWalk() *toldWalk {
	return &toldWalk{m: m, piko: map[string]bool{}}
}

// toldWalk is a walk of cutToldOf: piko is the calls of piko's own tools
// it has passed, by id, whose answers are as they were.
type toldWalk struct {
	m    *Module
	piko map[string]bool
}

// noteCall notes o where it is a call of one of piko's own tools.
func (w *toldWalk) noteCall(o *jsonv.Object) {
	if jsonv.String(jsonv.Path(o, "kind")) != "tool_call" {
		return
	}
	if _, studios := studioTool(jsonv.String(jsonv.Path(o, "toolName"))); !studios {
		w.piko[jsonv.String(jsonv.Path(o, "callId"))] = true
	}
}

// copy is v cut, and whether anything was.
func (w *toldWalk) copy(v any) (any, bool) {
	switch x := v.(type) {
	case *jsonv.Object:
		return w.object(x)
	case []any:
		for _, e := range x {
			if o := jsonv.Obj(e); o != nil {
				w.noteCall(o)
			}
		}
		var c []any
		for i, e := range x {
			if n, cut := w.copy(e); cut {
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

// object is copy of an object.
func (w *toldWalk) object(o *jsonv.Object) (any, bool) {
	rule := w.rule(o)
	var c *jsonv.Object
	for _, k := range o.Keys() {
		e, _ := o.Get(k)
		var n any
		var cut bool
		switch x := e.(type) {
		case string:
			if cutOf := rule(k); cutOf != nil && (pwcode.HasStudioWords(x) || k == "preview" && pwcode.MayHavePreviewWords(x)) {
				if s := cutOf(x); s != x {
					n, cut = s, true
				}
			}
		case *jsonv.Object, []any:
			if list, ok := x.([]any); ok && k == "prompts" && !isItem(o) && !o.Has("type") {
				n, cut = w.prompts(list)
			} else if lookedInto(o) {
				n, cut = w.copy(x)
			}
		}
		if cut {
			if c == nil {
				c = o.Clone()
			}
			c.Set(k, n)
		}
	}
	if c != nil {
		return c, true
	}
	return o, false
}

// prompts is a list of the person's messages, each without the Studio's
// words, and whether any had them.
func (w *toldWalk) prompts(in []any) (any, bool) {
	out, cut := append([]any(nil), in...), false
	for i, e := range in {
		if s, ok := e.(string); ok && pwcode.HasStudioWords(s) {
			if typed := w.m.cutMessage(s); typed != s {
				out[i], cut = typed, true
			}
		}
	}
	return out, cut
}

// isItem is whether o is a history item.
func isItem(o *jsonv.Object) bool {
	return o.Has("kind")
}

// closedFrames are the feed's frames whose parts are not looked into: an
// assistant's text, the tools' calls and answers, and what piko says.
var closedFrames = map[string]bool{"chunk": true, "reasoning": true, "tool_start": true, "tool_end": true, "user_message": true,
	"error": true, "notice": true, "warning": true, "approval_request": true, "approval_resolved": true, "done": true}

// lookedInto is whether the objects and arrays in o are looked into: not
// in a history item, or a closed frame.
func lookedInto(o *jsonv.Object) bool {
	return !isItem(o) && !closedFrames[jsonv.String(jsonv.Path(o, "type"))]
}

// rule is how each string of o leaves out the Studio's words, by its
// key: nil for none.
func (w *toldWalk) rule(o *jsonv.Object) func(key string) func(string) string {
	none := func(string) func(string) string { return nil }
	str := func(k string) string { return jsonv.String(jsonv.Path(o, k)) }
	if isItem(o) {
		switch str("kind") {
		case "user":
			return keyed(w.m.cutMessage, "text")
		case "tool_result":
			if !w.piko[str("callId")] {
				return keyed(w.m.cutAnswer, "text")
			}
		}
		return none
	}
	if o.Has("type") {
		switch str("type") {
		case "user_message":
			return keyed(w.m.cutMessage, "content", "text")
		case "tool_end":
			if _, studios := studioTool(str("name")); studios {
				return keyed(w.m.cutAnswer, "result")
			}
		}
		return none
	}
	return func(k string) func(string) string {
		switch k {
		case "preview":
			return pwcode.WithoutPreviewWords
		case "text", "content", "prompt":
			return w.m.cutMessage
		}
		return nil
	}
}

// keyed is cut for the strings at keys.
func keyed(cut func(string) string, keys ...string) func(string) func(string) string {
	return func(k string) func(string) string {
		for _, want := range keys {
			if k == want {
				return cut
			}
		}
		return nil
	}
}

// cutToldFrame is a feed frame (JSON text) without the Studio's words
// (cutToldOf); a frame without them is the same string.
func (m *Module) cutToldFrame(s string) string {
	if !strings.Contains(s, toldMark) && !strings.Contains(s, previewKey) {
		return s
	}
	v, err := jsonv.DecodeString(s)
	if err != nil {
		return s
	}
	c, cut := m.toldWalk().copy(v)
	if !cut {
		return s
	}
	b, err := jsonv.Marshal(c)
	if err != nil {
		return s
	}
	return string(b)
}

// json is a JSON value's text cut (cutToldOf): as it was where nothing
// is. A call of piko's own tool in it is noted.
func (w *toldWalk) json(raw []byte) []byte {
	if bytes.Contains(raw, []byte(`"tool_call"`)) {
		if v, err := jsonv.Decode(raw); err == nil {
			if o := jsonv.Obj(v); o != nil {
				w.noteCall(o)
			}
		}
	}
	if !bytes.Contains(raw, []byte(toldMark)) && !bytes.Contains(raw, []byte(previewKey)) {
		return raw
	}
	v, err := jsonv.Decode(raw)
	if err != nil {
		return raw
	}
	c, cut := w.copy(v)
	if !cut {
		return raw
	}
	b, err := jsonv.Marshal(c)
	if err != nil {
		return raw
	}
	return b
}

// toldStream passes a session's transcript (JSON text) on to out without
// the Studio's words, as it arrives: each item of an array, and each
// object below the answer and its parts, is held until it is whole and
// passed on as toldWalk.json leaves it; a string of the answer or its
// parts as toldWalk.object would. Flush passes on what is held.
type toldStream struct {
	m    *Module
	out  io.Writer
	walk *toldWalk
	// stack: the open objects ('{') and arrays ('[') passed on as they
	// come; key: in an object of it, expecting a key; keyName: the last.
	stack   []byte
	key     bool
	keyName string
	// held: a value being held, its depth of brackets, and where in a
	// string it is.
	held             []byte
	holding, inStr   bool
	escaped, isKey   bool
	depth            int
	scalarStr, fresh bool
}

// skeleton is how deep objects are passed on as they come: the answer,
// and its parts ("tail").
const skeletonObjects = 2

func (t *toldStream) Write(p []byte) (int, error) {
	if t.walk == nil {
		t.walk = t.m.toldWalk()
	}
	var out []byte
	for _, b := range p {
		if t.holding {
			t.held = append(t.held, b)
			if t.inStr {
				switch {
				case t.escaped:
					t.escaped = false
				case b == '\\':
					t.escaped = true
				case b == '"':
					t.inStr = false
					if t.depth == 0 {
						out = append(out, t.release()...)
					}
				}
				continue
			}
			switch b {
			case '"':
				t.inStr = true
			case '{', '[':
				t.depth++
			case '}', ']':
				t.depth--
				if t.depth == 0 {
					out = append(out, t.release()...)
				}
			}
			continue
		}
		top := byte(0)
		if len(t.stack) > 0 {
			top = t.stack[len(t.stack)-1]
		}
		switch {
		case b == '"':
			// A key, or a string value: held to its closing quote.
			t.holding, t.inStr, t.depth, t.held = true, true, 0, []byte{b}
			t.isKey = top == '{' && t.key
		case b == '{' && (top == '[' || len(t.stack) >= skeletonObjects):
			t.holding, t.depth, t.held, t.isKey = true, 1, []byte{b}, false
		case b == '{':
			t.stack, t.key = append(t.stack, b), true
			out = append(out, b)
		case b == '[' && top == '[':
			t.holding, t.depth, t.held, t.isKey = true, 1, []byte{b}, false
		case b == '[':
			t.stack = append(t.stack, b)
			out = append(out, b)
		case b == '}' || b == ']':
			if len(t.stack) > 0 {
				t.stack = t.stack[:len(t.stack)-1]
			}
			out = append(out, b)
		case b == ',' && top == '{':
			t.key = true
			out = append(out, b)
		case b == ':':
			t.key = false
			out = append(out, b)
		default:
			out = append(out, b)
		}
	}
	if len(out) > 0 {
		if _, err := t.out.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// release is the value held, passed on: a key as it is, a string as the
// object it is in leaves it, anything else as toldWalk.json does.
func (t *toldStream) release() []byte {
	held := t.held
	t.holding, t.held = false, nil
	if held[0] != '"' {
		return t.walk.json(held)
	}
	var s string
	if json.Unmarshal(held, &s) != nil {
		return held
	}
	if t.isKey {
		t.keyName = s
		return held
	}
	top := byte(0)
	if len(t.stack) > 0 {
		top = t.stack[len(t.stack)-1]
	}
	if top != '{' || !pwcode.HasStudioWords(s) {
		return held
	}
	// The answer and its parts are objects with no kind or type.
	o := jsonv.NewObject(t.keyName, s)
	c, cut := t.walk.object(o)
	if !cut {
		return held
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(jsonv.Path(c, t.keyName))
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// Flush passes on what was held: JSON that ended inside a value, as it
// was.
func (t *toldStream) Flush() error {
	if !t.holding || len(t.held) == 0 {
		return nil
	}
	held := t.held
	t.holding, t.held = false, nil
	_, err := t.out.Write(held)
	return err
}

// nonEmpty is the strings of in that are not "".
func nonEmpty(in ...string) []string {
	var out []string
	for _, s := range in {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
