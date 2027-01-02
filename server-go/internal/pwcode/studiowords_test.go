package pwcode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// testSum is a Sum for tests, keyed by key.
func testSum(key string) Sum {
	return func(kind, words string) string {
		h := sha256.Sum256([]byte(key + "|" + kind + "|" + words))
		return hex.EncodeToString(h[:SumChars/2])
	}
}

// TestOnlyTheStudiosOwnWordsAreLeftOut: the Studio's words at the end of
// a message, and at the start of a Studio tool's answer with the right
// sum, are left out; the same words anywhere else, or with a sum made
// with another key, stay.
func TestOnlyTheStudiosOwnWordsAreLeftOut(t *testing.T) {
	sum, other := testSum("k1"), testSum("k2")
	note := "The person changed this chat's Scope. The user has scoped this conversation to one library: Desktop."
	head := "\n\n" + StudioHead + "\n\n"
	quoted := "What does" + head + "mean in the logs?"
	msg := MessageWords(sum, note)
	another := MessageWords(other, note)
	for _, c := range []struct{ in, want string }{
		{"Plain.", "Plain."},
		{quoted, quoted},
		{"Find it." + msg, "Find it."},
		{quoted + msg, quoted},
		{"Find it." + another, "Find it." + another},
		{"Find it." + msg + " More.", "Find it." + msg + " More."},
		{msg + "Find it.", msg + "Find it."},
		// As v1.240 and before wrote them: no end, at the end only.
		{"Find it." + head + note, "Find it."},
		{"Find it." + head + "You are answering in ACTIVATE Studio, an ACTIVATE Studio", "Find it."},
		{"Find it." + head + "The library Papers in this chat's Scope is now named Reports.", "Find it."},
		{"Find it." + head + "The library is closed today.", "Find it." + head + "The library is closed today."},
		{"Find it." + head + note + msg, "Find it." + head + note},
	} {
		if got := WithoutMessageWords(sum, c.in); got != c.want {
			t.Errorf("WithoutMessageWords(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	answer := "notes/budget.md: " + QuotedStudioWords(StudioHead)
	told := AnswerWords(sum, note, answer)
	for _, c := range []struct{ in, want string }{
		{told, answer},
		{AnswerWords(other, note, answer), AnswerWords(other, note, answer)},
		{"notes/a.md\n\n" + told, "notes/a.md\n\n" + told},
		{"\n\n" + told, "\n\n" + told},
		// No release put words without an end in a tool's answer.
		{StudioHead + "\n\n" + note + "\n\nnotes/a.md", StudioHead + "\n\n" + note + "\n\nnotes/a.md"},
		{"Plain.", "Plain."},
	} {
		if got := WithoutAnswerWords(sum, c.in); got != c.want {
			t.Errorf("WithoutAnswerWords(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := WithoutAnswerWords(nil, told); got != told {
		t.Errorf("with no sum: %q", got)
	}
}

// TestAStudioToolsOwnHeadIsQuoted: an answer that holds the head or the
// end reaches the session with each marked as quoted, so it does not
// begin as the Studio's words; one without is the same string.
func TestAStudioToolsOwnHeadIsQuoted(t *testing.T) {
	sum := testSum("k1")
	file := StudioHead + "\n\nThe person changed this chat's Scope." + studioEnd(sum, AnswerKind, "The person changed this chat's Scope.") + "\n\nand the rest"
	q := QuotedStudioWords(file)
	if strings.HasPrefix(q, StudioHead) || !strings.HasPrefix(q, quotedMark+StudioHead) || !strings.Contains(q, "("+quotedMark+"End of what ACTIVATE Studio") {
		t.Errorf("%q", q)
	}
	if WithoutAnswerWords(sum, q) != q {
		t.Errorf("a quoted head was left out")
	}
	if s := "About ACTIVATE Studio."; QuotedStudioWords(s) != s {
		t.Errorf("changed: %q", QuotedStudioWords(s))
	}
}

// TestAPreviewHasNoStudioWords: a session's preview, spaces run together
// and cut short, without the Studio's words at its end; a quote stays.
func TestAPreviewHasNoStudioWords(t *testing.T) {
	sum := testSum("k1")
	whole := strings.Join(strings.Fields("Hello"+MessageWords(sum, "The user has scoped this conversation to one library: Desktop.")), " ")
	for _, c := range []struct{ in, want string }{
		{"Hello 4 From ACTIVATE Studio, for this session (the person did not type thi...", "Hello 4"},
		{"Hello " + StudioHead + " The user has scoped this conv...", "Hello"},
		{"Hello " + StudioHead + " The user has scoped this conversation to one library: Desktop. search_kb...", "Hello"},
		{whole, "Hello"},
		{"What does " + StudioHead + " mean in the logs?", "What does " + StudioHead + " mean in the logs?"},
		{"Ask about From ACTIVATE Studio, for this session", "Ask about From ACTIVATE Studio, for this session"},
	} {
		if got := WithoutPreviewWords(c.in); got != c.want {
			t.Errorf("WithoutPreviewWords(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// pikoCut is a first message as piko's session list gives it: its spaces
// run together, cut at 80 bytes with "..." after.
func pikoCut(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 80 {
		s = strings.ToValidUTF8(s[:80], "") + "..."
	}
	return s
}

// TestAPreviewCutInTheHeadHasNoStudioWords: wherever piko's cut falls in
// the head, what there is of it goes, as long as it can only be the
// Studio's; a shorter piece stays, and so does a line that was itself cut,
// or a person's own words that end so.
func TestAPreviewCutInTheHeadHasNoStudioWords(t *testing.T) {
	sum := testSum("k1")
	for _, char := range []string{"m", "é", "深"} {
		for n := 30; n <= 90; n++ {
			line := strings.Repeat(char, n/len(char)) + strings.Repeat("x", n%len(char))
			in := pikoCut(line + MessageWords(sum, "The user has scoped this conversation to one library: Desktop."))
			want := line
			if n > 80-len(" From ACTIVATE S") {
				want = in
			}
			if got := WithoutPreviewWords(in); got != want {
				t.Errorf("a line of %d: %q of %q, want %q", n, got, in, want)
			}
		}
	}
	// Not cut by piko: the person's own.
	for _, s := range []string{"Ask about From ACTIVATE Studio...", "What comes From ACTIVATE Studio, for", strings.Repeat("m", 62) + " From ACTIVATE Studio", strings.Repeat("m", 62) + " From ACTIVATE Studio…"} {
		if got := WithoutPreviewWords(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

// listClient answers every call with rows.
type listClient struct{ rows string }

func (listClient) Site() string { return "local" }
func (c listClient) Call(context.Context, string, string, any, time.Duration) (any, error) {
	return jsonv.DecodeString(c.rows)
}

// TestTheSessionListHasNoStudioWords: each session's preview, as the
// daemon lists it, without the Studio's words; the rest as it was.
func TestTheSessionListHasNoStudioWords(t *testing.T) {
	v, err := ListSessions(context.Background(), listClient{`[{"id":"s1","preview":"Hello 4 From ACTIVATE Studio, for this session (the person did not type thi...","messages":5},{"id":"s2","preview":"Plain words"}]`})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := jsonv.Marshal(v)
	if string(b) != `[{"id":"s1","preview":"Hello 4","messages":5},{"id":"s2","preview":"Plain words"}]` {
		t.Errorf("%s", b)
	}
}
