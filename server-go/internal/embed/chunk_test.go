package embed

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
	"unsafe"
)

// Full takes every file with text but markup; Documents takes documents
// and images only.
func TestEmbedsFileAtEachLevel(t *testing.T) {
	for _, c := range []struct {
		name            string
		full, documents bool
	}{
		{"report.PDF", true, true},
		{"notes.md", true, true},
		{"slides.pptx", true, true},
		{"photo.jpg", true, true},
		{"model.py", true, false},
		{"data.parquet", true, false},
		{"table.xlsx", true, false},
		{"page.html", false, false},
		{"data.csv", false, false},
	} {
		if got := EmbedsFile(c.name, false); got != c.full {
			t.Errorf("Full, %s: %v", c.name, got)
		}
		if got := EmbedsFile(c.name, true); got != c.documents {
			t.Errorf("Documents, %s: %v", c.name, got)
		}
	}
}

func TestChunkWindows(t *testing.T) {
	a, b, e := strings.Repeat("a", 1000), strings.Repeat("b", 999), strings.Repeat("é", 1000)
	digits, words := strings.Repeat("1", 1760), strings.Repeat("word ", 400)
	for _, c := range []struct {
		name, text string
		limit      int
		want       []string
	}{
		{"empty", "", 12, nil},
		{"short", "a few words", 12, []string{"a few words"}},
		{"stride and tail", strings.Repeat("a", 2500), 12, []string{a, a, a, strings.Repeat("a", 460)}},
		{"limit", strings.Repeat("a", 2500), 2, []string{a, a}},
		{"invalid UTF-8 is one character a byte", "\xff" + strings.Repeat("b", 1200), 12, []string{"�" + b, strings.Repeat("b", 521)}},
		{"characters, not bytes", strings.Repeat("é", 1500), 12, []string{e, strings.Repeat("é", 820), strings.Repeat("é", 140)}},
		{"windows that aren't prose are passed by", digits + words, 1, []string{words[:1000]}},
		{"to the end when too few are prose", digits + strings.Repeat("x y ", 100), 12, []string{strings.Repeat("x y ", 30)}},
		{"six in ten is not prose", strings.Repeat("a", 600) + strings.Repeat("1", 400), 12, nil},
		{"more than six in ten is", strings.Repeat("a", 601) + strings.Repeat("1", 399), 12, []string{strings.Repeat("a", 601) + strings.Repeat("1", 399)}},
		{"a window ending at the text's end has a tail", strings.Repeat("a", 1000), 12, []string{a, strings.Repeat("a", 320)}},
		{"a tail when the text ends past the step", strings.Repeat("a", 880), 12, []string{strings.Repeat("a", 880), strings.Repeat("a", 200)}},
		{"spaces Python counts", strings.Repeat("\x1c\x1d\x1e\x1f\u0085\u00a0\u2003 ", 110), 12, []string{strings.Repeat("\x1c\x1d\x1e\x1f\u0085\u00a0\u2003 ", 110), strings.Repeat("\x1c\x1d\x1e\x1f\u0085\u00a0\u2003 ", 25)}},
	} {
		if got := Chunk(c.text, c.limit); !slices.Equal(got, c.want) {
			t.Errorf("%s: %d passages %q, want %d", c.name, len(got), got, len(c.want))
		}
	}
}

// meaning-whole cuts up to 1,000 passages (index.WholeChunks) and the index
// keeps at most 500,000 characters of a file (search.IndexTextCap): the
// last passage's start, plus the passage length, must reach the cap.
func TestMeaningWholeReachesTheEndOfTheLargestFile(t *testing.T) {
	const fileCap = 500_000
	if last := 999*offlineWindow.Step + chunkChars; last < fileCap {
		t.Fatalf("meaning-whole reaches %d characters, want at least %d", last, fileCap)
	}
}

// A model's window is its own: the offline model's follows its token cut,
// and an endpoint model's is its input limit, the offline window when it
// reports none. Each steps inside its cap, so its passages tile the text.
func TestTheModelsWindows(t *testing.T) {
	if w := OfflineWindow(); w.Cap != embedCap || w.Step != embedCap-chunkOverlap {
		t.Fatalf("offline window = %+v", w)
	}
	if w := WindowForTokens(128); w.Cap != 400 || w.Step >= w.Cap || w.Step <= 0 {
		t.Fatalf("128-token window = %+v", w)
	}
	// The model reads no more than its 256 tokens: a larger request keeps
	// the offline window, so the embedded head still covers the step.
	if w := WindowForTokens(512); w != OfflineWindow() {
		t.Fatalf("512-token window = %+v, want the offline window", w)
	}
	if w := EndpointWindow(0); w.Cap != DefaultEndpointChars || w.Step != DefaultEndpointChars-chunkOverlap {
		t.Fatalf("default endpoint window = %+v", w)
	}
	if w := EndpointWindow(4000); w.Cap != 4000 || w.Step >= w.Cap || w.Step <= 0 {
		t.Fatalf("4000-character endpoint window = %+v", w)
	}
}

// Passages covers every character: a fact placed anywhere in the text is
// in at least one passage of any window, and the old cut (a passage
// stepping by its whole length) leaves the tail of each head unread.
func TestPassagesCoverEveryCharacter(t *testing.T) {
	// Distinct runes, so each passage has one place in the text.
	var b strings.Builder
	for i := 0; i < 2000; i++ {
		b.WriteRune(rune(0x4e00 + i))
	}
	text := b.String()
	for _, w := range []Window{OfflineWindow(), EndpointWindow(0), EndpointWindow(400), {Cap: 50, Step: 40}} {
		ps := Passages(text, w)
		seen := make([]bool, len(text))
		for _, p := range ps {
			i := strings.Index(text, p)
			if i < 0 {
				t.Fatalf("a passage is not the text's: %q", p)
			}
			for j := i; j < i+len(p); j++ {
				seen[j] = true
			}
		}
		for i, ok := range seen {
			if !ok {
				t.Fatalf("window %+v leaves character %d unread", w, i)
			}
		}
	}
}

// The backend is chosen while a pass reads the folders, but nothing is
// written or printed before it is: a pass whose backend can't be had
// leaves gchunks as they were, and one that runs reports its model first.
func TestPassChoosesTheBackendBeforeWriting(t *testing.T) {
	setup := func(t *testing.T) string {
		idx := t.TempDir()
		db, err := sql.Open("sqlite", filepath.Join(idx, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, q := range []string{
			"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)",
			"INSERT INTO words VALUES ('2', 'b.txt', 'a short note on the wombat and its burrow')",
			"INSERT INTO words VALUES ('1', 'a.txt', '" + strings.Repeat("the quokka keeps field notes on the numbat. ", 30) + "')",
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT)",
			"INSERT INTO gchunks VALUES (1, '9', 'old.txt', 0, 'an old passage', 'old')",
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(q, err)
			}
		}
		return idx
	}
	gchunks := func(t *testing.T, idx string) string {
		db, err := sql.Open("sqlite", filepath.Join(idx, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query("SELECT cid, tinode, fname, seq, ctext, h FROM gchunks ORDER BY cid")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var cid, seq int
			var tinode, fname, ctext, h string
			rows.Scan(&cid, &tinode, &fname, &seq, &ctext, &h)
			fmt.Fprintf(&b, "%d %s %s %d %s %q\n", cid, tinode, fname, seq, h, ctext)
		}
		return b.String()
	}
	for _, c := range []struct {
		name string
		o    PassOptions
		err  string
	}{
		{"no ONNX model", PassOptions{Backend: "onnx", ONNX: "/nonexistent"}, "the ONNX backend cannot run"},
		{"no model at all", PassOptions{Backend: "lembed"}, "no embedding model"},
	} {
		idx := setup(t)
		before := gchunks(t, idx)
		var out strings.Builder
		c.o.Index, c.o.NoRecurse, c.o.Out, c.o.Cache, c.o.Scratch = idx, true, &out, filepath.Join(t.TempDir(), "cache.db"), t.TempDir()
		if _, err := Pass(t.Context(), c.o); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Fatalf("%s: %v, want %q", c.name, err, c.err)
		}
		if got := gchunks(t, idx); got != before || out.Len() != 0 {
			t.Fatalf("%s: gchunks\n%s\nprinted %q", c.name, got, out.String())
		}
	}

	idx := setup(t)
	want := setup(t)
	if _, _, err := chunkDB(filepath.Join(want, "db.db"), LembedModel, PassOptions{MaxChunks: 12}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	res, err := Pass(t.Context(), PassOptions{Index: idx, NoRecurse: true, Backend: "lembed", Model: "/nonexistent.gguf",
		GufiSqlite3: "/nonexistent", Cache: filepath.Join(t.TempDir(), "cache.db"), Scratch: t.TempDir(), Out: &out, Jobs: 2})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out.String(), "\n")
	if res.Chunks == 0 || len(lines) < 2 || lines[0] != "model: "+LembedModel+" (lembed)" || !strings.HasPrefix(lines[1], fmt.Sprintf("chunked: %d chunks across 1 dbs", res.Chunks)) {
		t.Fatalf("printed %q, %+v", out.String(), res)
	}
	if got, w := gchunks(t, idx), gchunks(t, want); got != w || !strings.HasPrefix(got, "1 1 a.txt 0 ") {
		t.Fatalf("gchunks\n%s\nwant\n%s", got, w)
	}
}

// chunkRunes is the cutter Chunk replaced, which decoded the text into
// runes: Chunk must cut exactly what it cut.
func chunkRunes(text string, limit int) []string {
	var r []rune
	var out []string
	for i := 0; len(out) < limit; i += offlineWindow.Step {
		for len(r) < i+chunkChars && text != "" {
			c, n := utf8.DecodeRuneInString(text)
			r = append(r, c)
			text = text[n:]
		}
		if i >= len(r) {
			break
		}
		c := r[i:min(i+chunkChars, len(r))]
		n := 0
		for _, ch := range c {
			if isProse(ch) {
				n++
			}
		}
		if float64(n)/float64(max(len(c), 1)) > 0.6 {
			out = append(out, string(c))
		}
	}
	return out
}

func TestChunkCutsWhatTheRuneCutterCut(t *testing.T) {
	pieces := []string{"a", "Z", "word ", " ", "\t", "\n", "\r\n", "\v", "\f", "\x1c", "\x1f", "\x00", "7", ".", "; ",
		"é", "ß", "日本", "\u2003", "\u0085", "\u00a0", "\u3000", "😀", "\U0001D400", "\u0301", "\ufeff",
		"\xff", "\xc3", "\xe6\x97", "\xed\xa0\x80", "\xef\xbf\xbd", "\xf4\x90\x80\x80", "\xc0\xaf", "\x80"}
	rng := rand.New(rand.NewPCG(1, 2))
	runs := 0
	for k := range 4000 {
		// Texts mostly of one kind, so whole windows land either side of
		// six in ten, with the rest mixed in.
		bias := pieces[rng.IntN(len(pieces))]
		var b strings.Builder
		for n := rng.IntN([]int{40, 1200, 4000, 9000}[k%4]); n > 0; n-- {
			if rng.IntN(3) > 0 {
				b.WriteString(bias)
			} else {
				b.WriteString(pieces[rng.IntN(len(pieces))])
			}
		}
		text := b.String()
		for _, limit := range []int{0, 1, 2, 4, 12, 1000} {
			got, want := Chunk(text, limit), chunkRunes(text, limit)
			if !slices.Equal(got, want) {
				t.Fatalf("text %d (%d bytes, limit %d): %d passages, want %d\n%q\nwant\n%q", k, len(text), limit, len(got), len(want), got, want)
			}
			runs += len(want)
		}
	}
	if runs < 20000 {
		t.Fatalf("only %d passages compared", runs)
	}
}

// A passage is a copy: it doesn't keep the whole text (up to 500,000
// characters) alive while the pass holds its passages.
func TestAPassageHoldsNoText(t *testing.T) {
	for _, text := range []string{strings.Repeat("a quiet text. ", 400), strings.Repeat("é", 3000), "\xff" + strings.Repeat("b", 1200)} {
		lo := uintptr(unsafe.Pointer(unsafe.StringData(text)))
		hi := lo + uintptr(len(text))
		got := Chunk(text, 12)
		if len(got) < 2 {
			t.Fatalf("%d passages", len(got))
		}
		for _, c := range got {
			if p := uintptr(unsafe.Pointer(unsafe.StringData(c))); p >= lo && p < hi {
				t.Fatalf("a passage of %d bytes points into the text", len(c))
			}
		}
	}
}
