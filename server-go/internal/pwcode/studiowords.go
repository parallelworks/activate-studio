package pwcode

import (
	"crypto/subtle"
	"strings"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// The Studio adds words of its own to what it sends a session, for the
// session only: at the end of a message (a new chat's Scope, a change of
// it, the instructions to a relayed session), and at the start of a
// Studio tool's answer (a change of Scope the session was not told of).
// They run from StudioHead to an end that carries a short keyed sum of
// them (Sum). piko keeps them and hands them back, in a session's messages
// and tool answers, and in its preview with the spaces run together and
// cut short. The people who read a session never get them. Only the
// Studio's own words are left out of what the page shows: in a message,
// only at its end; in a Studio tool's answer, only at its start, and only
// where the sum is right. Before the end was added (up to v1.240) the
// words ran to the end of a message, and such a message's words count
// only at its end, where they open as the Studio's did. What a Studio
// tool answers of its own that holds the head reaches the session marked
// as quoted (QuotedStudioWords).

// StudioHead opens the Studio's words.
const StudioHead = "From ACTIVATE Studio, for this session (the person did not type this):"

// StudioMark is text every string with the Studio's words has, but for a
// preview cut short inside it.
const StudioMark = "From ACTIVATE Studio, for this session"

// messageHead is StudioHead after what the person typed.
const messageHead = "\n\n" + StudioHead + "\n\n"

// answerHead is StudioHead at the start of a tool's answer.
const answerHead = StudioHead + "\n\n"

// StudioEndOpen and studioEndClose are around the sum in the end.
const (
	StudioEndOpen  = "\n\n(End of what ACTIVATE Studio added for this session. "
	studioEndClose = ")"
)

// SumChars is how long a sum in an end is.
const SumChars = 16

// Sum is the Studio's keyed sum of words of kind, SumChars hexadecimal
// digits.
type Sum func(kind, words string) string

// The kinds of words a Sum is made for.
const (
	MessageKind = "message"
	AnswerKind  = "answer"
)

// studioEnd closes words of kind.
func studioEnd(sum Sum, kind, words string) string {
	return StudioEndOpen + sum(kind, words) + studioEndClose
}

// MessageWords is words as they go at the end of a message.
func MessageWords(sum Sum, words string) string {
	return messageHead + words + studioEnd(sum, MessageKind, words)
}

// AnswerWords is a Studio tool's answer with words at its start; answer
// is as QuotedStudioWords made it.
func AnswerWords(sum Sum, words, answer string) string {
	return answerHead + words + studioEnd(sum, AnswerKind, words) + "\n\n" + answer
}

// quotedMark marks where a Studio tool's answer of its own has the
// Studio's head or end, so it does not read as the Studio's words.
const quotedMark = "[quoted] "

// quotedPhrases are the head and end, as a Studio tool's answer may hold
// them.
var quotedPhrases = []string{StudioMark, "End of what ACTIVATE Studio added for this session"}

// QuotedStudioWords is a Studio tool's answer with each head or end of
// the Studio's words it holds marked as quoted; the same string where it
// holds none.
func QuotedStudioWords(answer string) string {
	if !strings.Contains(answer, "ACTIVATE Studio") {
		return answer
	}
	for _, p := range quotedPhrases {
		answer = strings.ReplaceAll(answer, p, quotedMark+p)
	}
	return answer
}

// StudioStart is the least of the Studio's words a preview cut short may
// have: a shorter piece, "From ACTIVATE", may be a person's.
const StudioStart = "From ACTIVATE S"

// HasStudioWords is whether s may have the Studio's words, for a quick
// look before any is left out.
func HasStudioWords(s string) bool {
	return strings.Contains(s, StudioStart)
}

// sumIs is whether got is sum's for words of kind.
func sumIs(sum Sum, kind, words, got string) bool {
	if sum == nil || len(got) != SumChars {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sum(kind, words)), []byte(got)) == 1
}

// WithoutMessageWords is a message the Studio sent a session, without the
// Studio's words at its end: those closed by an end with the right sum,
// or from before the end was added, those that run to the end of it and
// open as the Studio's did.
func WithoutMessageWords(sum Sum, s string) string {
	if !HasStudioWords(s) {
		return s
	}
	if strings.HasSuffix(s, studioEndClose) {
		if e := strings.LastIndex(s, StudioEndOpen); e >= 0 {
			if h := strings.LastIndex(s[:e], messageHead); h >= 0 && sumIs(sum, MessageKind, s[h+len(messageHead):e], s[e+len(StudioEndOpen):len(s)-len(studioEndClose)]) {
				return s[:h]
			}
		}
	}
	if h := strings.LastIndex(s, messageHead); h >= 0 && !strings.Contains(s[h:], StudioEndOpen) && opensAsStudio(s[h+len(messageHead):], false) {
		return s[:h]
	}
	return s
}

// WithoutAnswerWords is a Studio tool's answer without the Studio's words
// at its start, where the sum in their end is right.
func WithoutAnswerWords(sum Sum, s string) string {
	words, ok := strings.CutPrefix(s, answerHead)
	if !ok {
		return s
	}
	e := strings.Index(words, StudioEndOpen)
	if e < 0 {
		return s
	}
	after := words[e+len(StudioEndOpen):]
	if len(after) < SumChars+len(studioEndClose) || after[SumChars:SumChars+len(studioEndClose)] != studioEndClose || !sumIs(sum, AnswerKind, words[:e], after[:SumChars]) {
		return s
	}
	return strings.TrimPrefix(after[SumChars+len(studioEndClose):], "\n\n")
}

// studioOpenings are how the Studio's words open: the Scope's words, a
// change or a rename of it, and the instructions to a relayed session.
// The list is whole for the releases before the end was added.
var studioOpenings = []string{
	"The person changed this chat's Scope",
	"This chat's Scope does not limit",
	"Libraries in this chat's Scope have new names",
	"The user has scoped this conversation to",
	"The person has scoped this conversation to",
	"No library is open in this conversation",
	"The shared library follows",
	"You are answering in ",
}

// studioRenamed is in the line that said one library renamed, which
// opened "The library ".
const studioRenamed = " in this chat's Scope is now named "

// previewMark is how the head begins in a preview, its spaces run
// together: long enough to be the Studio's, short enough to be there in a
// preview cut short inside the head.
const previewMark = " " + StudioMark

// previewEnd is how the end begins in a preview.
var previewEnd = strings.Join(strings.Fields(StudioEndOpen), " ")

// WithoutPreviewWords is a session's preview (its first message, spaces
// run together and maybe cut short with "...") without the Studio's words
// at its end: from the head to the end of the preview, where it is cut
// short inside the head, or the words after it open as the Studio's do or
// hold their end. A head cut short before previewMark ends counts where
// piko cut the preview, at pikoPreview, right after it.
func WithoutPreviewWords(s string) string {
	for at := 0; ; {
		i := strings.Index(s[at:], previewMark)
		if i < 0 {
			return withoutHeadStart(s)
		}
		i += at
		rest := s[i+1:]
		short := strings.TrimSuffix(strings.TrimSuffix(rest, "..."), "…")
		cutShort := short != rest
		words, whole := strings.CutPrefix(rest, StudioHead)
		switch {
		case cutShort && strings.HasPrefix(StudioHead, short),
			whole && opensAsStudio(strings.TrimPrefix(words, " "), cutShort),
			whole && strings.Contains(words, previewEnd):
			return strings.TrimRight(s[:i], " ")
		}
		at = i + len(previewMark)
	}
}

// pikoPreview is how many bytes of a message piko's preview has before its
// "..." where it cuts one; less, up to 3, where the last character was cut
// through.
const pikoPreview = 80

// headLeast is the least of the head a preview piko cut may end in that
// is taken off: " F". The line was cut there anyway, so a few letters of
// the person's that end so are no loss.
const headLeast = 2

// withoutHeadStart is a preview piko cut inside the head, without what is
// there of it, from headLeast on, and without the "...": nothing the
// person typed was cut. A preview piko did not cut stays as it is.
func withoutHeadStart(s string) string {
	short, cut := strings.CutSuffix(s, "...")
	if !cut || len(short) <= pikoPreview-utf8.UTFMax {
		return s
	}
	for n := len(previewMark); n >= headLeast; n-- {
		if typed, ok := strings.CutSuffix(short, previewMark[:n]); ok {
			return strings.TrimRight(typed, " ")
		}
	}
	return s
}

// MayHavePreviewWords is whether a preview may have the Studio's words, or
// a piece of their head where piko cut it, for a quick look.
func MayHavePreviewWords(p string) bool {
	return HasStudioWords(p) || strings.HasSuffix(p, "...")
}

// CutPreview leaves the Studio's words out of the preview of session, a
// session as a list gives it, and says whether it had any.
func CutPreview(session *jsonv.Object) bool {
	p := jsonv.String(jsonv.Path(session, "preview"))
	if !MayHavePreviewWords(p) {
		return false
	}
	cut := WithoutPreviewWords(p)
	if cut == p {
		return false
	}
	session.Set("preview", cut)
	return true
}

// opensAsStudio is whether words open as the Studio's do; cutShort: words
// may end, with "...", inside such an opening.
func opensAsStudio(words string, cutShort bool) bool {
	short := strings.TrimSuffix(strings.TrimSuffix(words, "..."), "…")
	for _, p := range studioOpenings {
		if strings.HasPrefix(words, p) || (cutShort && short != "" && strings.HasPrefix(p, short)) {
			return true
		}
	}
	// A library's name is short: the line is in the first few hundred.
	rest, ok := strings.CutPrefix(words, "The library ")
	return ok && strings.Contains(rest[:min(len(rest), 600)], studioRenamed)
}
