package extract

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A document replaced by a copy that keeps an older mtime (cp -p, rsync
// -a, a restore) is read again, not kept as the text of the one it
// replaced, whether its entry is downmark's or another reader's.
func TestAnOlderCopyOverADocumentIsReadAgain(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  func(string) []byte
	}{
		{"memo.eml", func(s string) []byte { return mailOf(s) }},
		{"memo.docx", func(s string) []byte { return docx(t, s) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kb, cache := t.TempDir(), t.TempDir()
			src := filepath.Join(kb, tc.name)
			put(t, src, tc.doc("the first draft names the aardvark"))
			x := newX(t, Options{})
			if r := x.Update(context.Background(), src, tc.name, cache); r.Action != Written {
				t.Fatalf("first pass: %+v", r)
			}
			put(t, src, tc.doc("the final version names the pangolin"))
			hourAgo := time.Now().Add(-time.Hour)
			os.Chtimes(src, hourAgo, hourAgo)
			if r := x.Update(context.Background(), src, tc.name, cache); r.Action != Written {
				t.Fatalf("second pass: %+v", r)
			}
			entry := CacheFile(cache, tc.name)
			if got := read(t, entry); !strings.Contains(got, "pangolin") {
				t.Fatalf("the entry holds %q", got)
			}
			if EntryStamp(entry) == "" {
				t.Fatalf("the entry carries no stamp")
			}
			if r := x.Update(context.Background(), src, tc.name, cache); r.Action != Reused {
				t.Fatalf("third pass: %+v", r)
			}
		})
	}
}

// A cache entry carries its source's size and mtime in its own first line:
// the folder holds the entry and nothing beside it, and the stamp is
// neither searched nor shown.
func TestAnEntryCarriesItsStampAndNothingBesideIt(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		doc  func() []byte
	}{
		{"memo.eml", func() []byte { return mailOf("the minutes name the tapir") }},
		{"memo.docx", func() []byte { return docx(t, "the minutes name the tapir") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := t.TempDir()
			src := filepath.Join(dir, tc.name)
			put(t, src, tc.doc())
			x := newX(t, Options{})
			if r := x.Update(context.Background(), src, tc.name, cache); r.Action != Written {
				t.Fatalf("%+v", r)
			}
			entry := CacheFile(cache, tc.name)
			names, err := os.ReadDir(filepath.Dir(entry))
			if err != nil {
				t.Fatal(err)
			}
			if len(names) != 1 || names[0].Name() != filepath.Base(entry) {
				t.Fatalf("the cache folder holds %v, want just %s", names, filepath.Base(entry))
			}
			stamp := EntryStamp(entry)
			if stamp == "" {
				t.Fatal("the entry carries no stamp")
			}
			text := read(t, entry)
			if !strings.Contains(text, stamp) {
				t.Fatalf("the entry does not hold its stamp %q: %q", stamp, text)
			}
			indexed := IndexText(text)
			if strings.Contains(indexed, stamp) || strings.Contains(indexed, kb.StampPrefix) {
				t.Errorf("the stamp is in the indexed text: %q", indexed)
			}
			if !strings.Contains(indexed, "tapir") {
				t.Errorf("the indexed text lacks the document: %q", indexed)
			}
			shown, _, _, ok := kb.CachedText(tc.name, cache)
			if !ok || strings.Contains(shown, stamp) || strings.Contains(shown, kb.StampPrefix) || !strings.Contains(shown, "tapir") {
				t.Errorf("the reader shows %q", shown)
			}
		})
	}
}

// A document saved again in a form no reader here takes (a Word file with
// a password is an OLE container, not a zip) loses the entry of its
// earlier version: nothing goes on showing the text of a version that is
// gone.
func TestAnUnreadableNewVersionDropsTheEarlierText(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kb, "budget.docx")
	put(t, src, docx(t, "the salary of the okapi keeper"))
	var logged []string
	x := newX(t, Options{Log: func(s string) { logged = append(logged, s) }})
	if r := x.Update(context.Background(), src, "budget.docx", cache); r.Action != Written {
		t.Fatalf("first pass: %+v", r)
	}
	put(t, src, append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 4096)...))
	if r := x.Update(context.Background(), src, "budget.docx", cache); r.Action != Failed {
		t.Fatalf("second pass: %+v", r)
	}
	entry := CacheFile(cache, "budget.docx")
	if _, err := os.Stat(entry); err == nil {
		t.Errorf("%s is left", filepath.Base(entry))
	}
	if names, _ := os.ReadDir(filepath.Dir(entry)); len(names) != 0 {
		t.Errorf("the cache folder holds %v", names)
	}
	if !strings.Contains(strings.Join(logged, "\n"), "budget.docx: could not be read") {
		t.Errorf("the log does not name it: %q", logged)
	}
}

// A file whose reader fails today (no LibreOffice, a reader timing out, a
// caption request refused) keeps an entry that still matches it: one from
// before stamps that is not older than the file, which an upgrade reads
// again, and a stamped one.
func TestAFailedReadKeepsAnEntryThatStillMatches(t *testing.T) {
	ctx := context.Background()
	kb, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kb, "notes.odt")
	put(t, src, []byte("not a zip"))
	hourAgo := time.Now().Add(-time.Hour)
	os.Chtimes(src, hourAgo, hourAgo)
	entry := CacheFile(cache, "notes.odt")
	put(t, entry, []byte("the minutes name the tapir"))
	// Written after the file's last edit but before its last change (a
	// chmod since, say), so it is read again rather than kept unread.
	halfHourAgo := time.Now().Add(-30 * time.Minute)
	os.Chtimes(entry, halfHourAgo, halfHourAgo)
	if r := newX(t, Options{}).Update(ctx, src, "notes.odt", cache); r.Action != Failed {
		t.Fatalf("an unreadable file: %+v", r)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Errorf("an entry from before stamps was dropped: %v", err)
	}

	img := filepath.Join(kb, "p.png")
	put(t, img, bytes.Repeat([]byte{1}, MinImageBytes+1))
	st, _ := os.Stat(img)
	if err := writeEntry(CacheFile(cache, "p.png"), "", img, st); err != nil {
		t.Fatal(err)
	}
	x := newX(t, Options{Vision: Vision{Model: "m", Key: "k", BaseURL: "http://127.0.0.1:1"}})
	if r := x.Update(ctx, img, "p.png", cache); r.Action != Failed {
		t.Fatalf("a refused caption: %+v", r)
	}
	if _, err := os.Stat(CacheFile(cache, "p.png")); err != nil {
		t.Errorf("the stamped entry of an unchanged image was dropped: %v", err)
	}
}

// A failure of this computer's, not the file's, keeps the entry: a source
// that cannot be stat'ed (a share gone away) and an entry that cannot be
// written (a full disk), even for a file that changed.
func TestAStatOrWriteFailureKeepsTheEntry(t *testing.T) {
	ctx := context.Background()
	x := newX(t, Options{})
	first := func(t *testing.T) (src, entry, cache string) {
		kb, cache := t.TempDir(), t.TempDir()
		src = filepath.Join(kb, "memo.eml")
		put(t, src, mailOf("the first draft names the aardvark"))
		if r := x.Update(ctx, src, "memo.eml", cache); r.Action != Written {
			t.Fatalf("first pass: %+v", r)
		}
		return src, CacheFile(cache, "memo.eml"), cache
	}
	t.Run("stat", func(t *testing.T) {
		src, entry, cache := first(t)
		os.Remove(src)
		if r := x.Update(ctx, src, "memo.eml", cache); r.Action != Failed {
			t.Fatalf("%+v", r)
		}
		if got, err := os.ReadFile(entry); err != nil || !strings.Contains(string(got), "aardvark") {
			t.Errorf("a failed stat dropped the entry: %q, %v", got, err)
		}
	})
	t.Run("write", func(t *testing.T) {
		src, entry, cache := first(t)
		put(t, src, mailOf("the final version names the pangolin"))
		rename = func(string, string) error { return errors.New("no space left on device") }
		t.Cleanup(func() { rename = os.Rename })
		r := x.Update(ctx, src, "memo.eml", cache)
		if r.Action != Failed || !strings.Contains(r.Text, "pangolin") {
			t.Fatalf("%+v", r)
		}
		if got, err := os.ReadFile(entry); err != nil || !strings.Contains(string(got), "aardvark") {
			t.Errorf("a failed write dropped the entry: %q, %v", got, err)
		}
	})
}

// A document whose name is as long as a folder takes (255 bytes on APFS
// and ext4) gets an entry that fits, cut short with a hash where it would
// not, which the viewer reads and the next pass reuses.
func TestADocumentWithALongNameIsCached(t *testing.T) {
	dir := t.TempDir()
	x := newX(t, Options{})
	for _, name := range []string{
		strings.Repeat("n", 236) + ".eml",
		strings.Repeat("n", 247) + ".eml",
		strings.Repeat("n", 251) + ".eml",
		"n" + strings.Repeat("é", 125) + ".eml",
	} {
		cache := t.TempDir()
		src := filepath.Join(dir, name)
		put(t, src, mailOf("the minutes name the tapir"))
		if r := x.Update(context.Background(), src, name, cache); r.Action != Written {
			t.Fatalf("a document with a %d-byte name: %s, %v", len(name), r.Action, r.Err)
		}
		entry := CacheFile(cache, name)
		base := filepath.Base(entry)
		if len(base) > 255 || !utf8.ValidString(base) {
			t.Errorf("the entry of a %d-byte name is %q (%d bytes)", len(name), base, len(base))
		}
		if got := read(t, entry); !strings.Contains(got, "tapir") {
			t.Errorf("the entry of a %d-byte name holds %q", len(name), got)
		}
		if got, _, _, ok := kb.CachedText(name, cache); !ok || !strings.Contains(got, "tapir") {
			t.Errorf("the viewer reads the entry of a %d-byte name as %q", len(name), got)
		}
		if EntryStamp(entry) == "" {
			t.Errorf("the entry of a %d-byte name carries no stamp", len(name))
		}
		if names, _ := os.ReadDir(filepath.Dir(entry)); len(names) != 1 {
			t.Errorf("the cache folder of a %d-byte name holds %v", len(name), names)
		}
		if r := x.Update(context.Background(), src, name, cache); r.Action != Reused {
			t.Errorf("a document with a %d-byte name is read again: %s, %v", len(name), r.Action, r.Err)
		}
	}
}
