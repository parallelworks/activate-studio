package gufi

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// chunkRow is a passages row of a chunk at place pos (from 1) of text.
func chunkRow(text string, pos, end int, d float64) WalkRow {
	b, from := 0, pos-1
	if pos > 1 {
		b, from = 1, pos-2
	}
	return WalkRow{Kind: KindPassage, R: d, Snippet: fmt.Sprintf("m||%d|%d|%s", pos, b, text[from:end])}
}

// stretchRow is a passages row of all of text, each term marked.
func stretchRow(text, term string) WalkRow {
	return WalkRow{Kind: KindPassage, R: 1000, Snippet: "s||1|" + strings.ReplaceAll(text, term, "\x02"+term+"\x03")}
}

func infoRow(length, whole, found, sent int, cut bool, cover int) WalkRow {
	c := 0
	if cut {
		c = 1
	}
	return WalkRow{Kind: KindPassage, Snippet: fmt.Sprintf("i||%d|%d|%d|%d|%d|%d", length, whole, found, sent, c, cover)}
}

// Two neighbouring chunks are two passages: the second loses what it
// shares with the first, and is kept.
func TestNeighbouringChunksAreTwoQuotes(t *testing.T) {
	seam := "The seam sentence holds the fox word, right in the overlap of the two chunks."
	text := "Alpha comes first in this note, before anything else is said. " + seam + " Omega comes last, where the river bends past the old mill and the road."
	at := strings.Index(text, seam)
	rows := []WalkRow{
		chunkRow(text, 1, at+len(seam), 0.1),
		chunkRow(text, at+10, len(text), 0.2),
		infoRow(len(text), 1, 0, 11, false, len(text)),
	}
	q := Quotes(rows, []string{"fox"}, 5, true)
	want := []string{"Alpha comes first in this note, before anything else is said. " + seam, "Omega comes last, where the river bends past the old mill and the road."}
	if !reflect.DeepEqual(q.Passages, want) || !q.All || q.MeaningPart || q.TextPart {
		t.Errorf("%+v\nwant %q", q, want)
	}
}

// Two places with the same words are one quote; the file still has no
// more distinct ones.
func TestTheSameWordsAtTwoPlacesAreOneQuote(t *testing.T) {
	p := "The fox ran far away from the barn today, and nobody saw where it went after that."
	text := p + "\n\nThe fox ran far away from the barn today, and nobody saw where it went after that.\n"
	rows := []WalkRow{stretchRow(strings.ReplaceAll(text, "\n", " "), "fox"), infoRow(len(text), -1, 1, 11, false, -1)}
	q := Quotes(rows, []string{"fox"}, 5, false)
	if !reflect.DeepEqual(q.Passages, []string{p}) || !q.All {
		t.Errorf("%+v", q)
	}
}

// What the walk knew of a file's text: a file with more places than were
// sent, one the index holds the first part of, and one with the meaning
// of only its first part, are none of them one with no more.
func TestQuotesSayWhatWasLookedAt(t *testing.T) {
	text := "A heron stood in the reeds by the lake all morning, waiting for the fish to rise."
	for _, c := range []struct {
		name                string
		info                WalkRow
		all, part, meanPart bool
	}{
		{"all", infoRow(len(text), 1, 1, 11, false, len(text)), true, false, false},
		{"more places", infoRow(len(text), 1, 12, 11, false, len(text)), false, false, false},
		{"first part of the text", infoRow(TextCap, 1, 1, 11, true, len(text)), false, true, false},
		{"first part of the meaning", infoRow(len(text), 0, 1, 11, false, 40), true, false, true},
	} {
		q := Quotes([]WalkRow{chunkRow(text, 1, len(text), 0.1), c.info}, []string{"heron"}, 5, true)
		if q.All != c.all || q.TextPart != c.part || q.MeaningPart != c.meanPart || !reflect.DeepEqual(q.Passages, []string{text}) {
			t.Errorf("%s: %+v", c.name, q)
		}
	}
	// No facts of the text: not one with no more.
	if q := Quotes([]WalkRow{chunkRow(text, 1, len(text), 0.1)}, []string{"heron"}, 5, true); q.All {
		t.Errorf("no facts: %+v", q)
	}
}

// A snippet as a quote has no brackets or "…", and no word cut.
func TestQuoteOfSnippet(t *testing.T) {
	if got := QuoteOfSnippet(" … [Seal] [leakage] at the [pump] [shaft] … "); got != "Seal leakage at the pump shaft" {
		t.Errorf("%q", got)
	}
	cut := strings.Repeat("abcd ", 39) + "abcde"
	if got := QuoteOfSnippet(cut); got != strings.TrimSpace(strings.Repeat("abcd ", 39)) {
		t.Errorf("%q", got)
	}
}

// A stretch is cut round its first match: a later match whose sentence
// its cut end goes through gives no quote, as the piece would end within
// the sentence.
func TestAStretchGivesNoPieceOfASentenceAtItsCutEnd(t *testing.T) {
	text := "Visit 1. A lynx was seen at the pond, after the thaw, and the warden wrote it in the log. " +
		strings.Repeat("The path to the hide was cleared at dawn by the field team. ", 3) +
		"Visit 2. The tracks near the lynx den were fresh again, as the warden said in the evening report."
	cut := strings.Index(text, "den were")
	rows := []WalkRow{stretchRow(text[:cut], "lynx"), infoRow(len(text), -1, 1, 3, false, -1)}
	q := Quotes(rows, []string{"lynx"}, 5, false)
	for _, p := range q.Passages {
		if !strings.Contains(text, p) || strings.Contains(p, "near the lynx") {
			t.Errorf("passage %q", p)
		}
	}
	if len(q.Passages) != 1 || !strings.HasPrefix(q.Passages[0], "A lynx was seen") {
		t.Errorf("passages %q", q.Passages)
	}
}
