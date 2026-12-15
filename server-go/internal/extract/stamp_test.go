//go:build unix

package extract

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/fsctime"
)

func needsCtime(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the ctime is read on Linux and macOS")
	}
}

// countHashes counts the reads of a source to hash it, for the test.
func countHashes(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	was := hashFile
	hashFile = func(name string) (string, error) {
		n.Add(1)
		return was(name)
	}
	t.Cleanup(func() { hashFile = was })
	return &n
}

func mailOf(body string) []byte {
	return []byte("From: a@example.com\nSubject: Plan\n\n" + body + "\n")
}

// laterOnDisk waits until the filesystem stamps a write later than file's
// times: its clock can tick coarser than two writes in a row, and a
// change in the same tick would leave the ctime where it was.
func laterOnDisk(t *testing.T, file string) {
	t.Helper()
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	was := max(st.ModTime().UnixNano(), fsctime.Nanos(st))
	probe := filepath.Join(t.TempDir(), "probe")
	for {
		put(t, probe, nil)
		if p, err := os.Stat(probe); err == nil && fsctime.Nanos(p) > was {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// copyKeepingTimes writes b over file and sets its times back, as cp -p,
// scp -p and touch -r leave a file.
func copyKeepingTimes(t *testing.T, file string, b []byte) {
	t.Helper()
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	laterOnDisk(t, file)
	put(t, file, b)
	if err := os.Chtimes(file, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
}

// A document copied over with its old times kept (cp -p, scp -p, touch -r)
// is read again, by Update and by Unchanged's stat calls: one of another
// size without hashing, one of the same size by its content.
func TestACopyKeepingTheOldTimesIsReadAgain(t *testing.T) {
	needsCtime(t)
	odt := func(text string) []byte {
		return zipOf(t, map[string]string{"content.xml": `<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:text><text:p>` + text + `</text:p></office:text></office:body></office:document-content>`})
	}
	for _, c := range []struct {
		name         string
		doc          func(string) []byte
		first, final string
	}{
		{"report.docx", func(text string) []byte { return docx(t, text) }, "first draft", "the final copy"},
		{"notes.odt", odt, "first draft", "the final copy"},
		// Same size, so the content alone tells them apart.
		{"plan.eml", func(text string) []byte { return mailOf(text) }, "first draft", "final draft"},
	} {
		t.Run(c.name, func(t *testing.T) {
			kb, cache := t.TempDir(), t.TempDir()
			ctx := context.Background()
			src, entry := filepath.Join(kb, c.name), CacheFile(cache, c.name)
			pass := PassOptions{KBRoot: kb, CacheRoot: cache}
			x := newX(t, Options{})
			was := time.Now().Add(-time.Hour)
			put(t, src, c.doc(c.first))
			os.Chtimes(src, was, was)
			if r := x.Update(ctx, src, c.name, cache); r.Action != Written {
				t.Fatalf("first pass: %+v", r)
			}
			if got := EntryStamp(entry); len(strings.Fields(got)) != 4 {
				t.Fatalf("stamp %q, want size, mtime, ctime and a hash", got)
			}
			if _, same, err := x.Unchanged(ctx, pass); err != nil || !same {
				t.Fatalf("before the copy: Unchanged %v, %v", same, err)
			}
			laterOnDisk(t, entry)
			copyKeepingTimes(t, src, c.doc(c.final))
			if _, same, err := x.Unchanged(ctx, pass); err != nil || same {
				t.Fatalf("after a copy that kept the times: Unchanged %v, %v", same, err)
			}
			if r := x.Update(ctx, src, c.name, cache); r.Action != Written {
				t.Fatalf("after the copy: %+v", r)
			}
			if got := IndexText(read(t, entry)); !strings.Contains(got, c.final) || strings.Contains(got, c.first) {
				t.Fatalf("entry after the copy: %q", got)
			}
			if _, same, err := x.Unchanged(ctx, pass); err != nil || !same {
				t.Fatalf("after the pass that read it: Unchanged %v, %v", same, err)
			}
		})
	}
}

// What moves a file's times but not its content is not read again: Update
// hashes the file once and keeps its entry, and the next pass's stat calls
// find it current.
func TestAChangeThatLeavesTheContentIsNotReadAgain(t *testing.T) {
	needsCtime(t)
	for _, c := range []struct {
		name   string
		change func(t *testing.T, src string)
	}{
		{"chmod", func(t *testing.T, src string) {
			if err := os.Chmod(src, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"label", func(t *testing.T, src string) {
			err := unix.Setxattr(src, "user.studio.tags", []byte(`["plans"]`), 0)
			if err == syscall.ENOTSUP || err == syscall.EPERM {
				t.Skip("no user extended attributes here")
			}
			if err != nil {
				t.Fatal(err)
			}
		}},
		{"saved unchanged", func(t *testing.T, src string) {
			b, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			put(t, src, b)
		}},
		{"times set back", func(t *testing.T, src string) {
			b, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			copyKeepingTimes(t, src, b)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			kb, cache := t.TempDir(), t.TempDir()
			ctx := context.Background()
			src, entry := filepath.Join(kb, "plan.eml"), CacheFile(cache, "plan.eml")
			pass := PassOptions{KBRoot: kb, CacheRoot: cache}
			x := newX(t, Options{})
			put(t, src, mailOf("first draft"))
			if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
				t.Fatalf("first pass: %+v", r)
			}
			want := IndexText(read(t, entry))
			laterOnDisk(t, entry)
			c.change(t, src)
			if _, same, err := x.Unchanged(ctx, pass); err != nil || same {
				t.Fatalf("with the times moved: Unchanged %v, %v, want a pass to record them", same, err)
			}
			hashes := countHashes(t)
			if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Reused {
				t.Fatalf("after %s: %+v, want the entry kept", c.name, r)
			}
			if n := hashes.Load(); n != 1 {
				t.Fatalf("after %s: %d hashes, want 1", c.name, n)
			}
			if got := IndexText(read(t, entry)); got != want {
				t.Fatalf("after %s the text changed: %q, want %q", c.name, got, want)
			}
			if _, same, err := x.Unchanged(ctx, pass); err != nil || !same {
				t.Fatalf("on the pass after: Unchanged %v, %v", same, err)
			}
			if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Reused || hashes.Load() != 1 {
				t.Fatalf("on the pass after: %+v, %d hashes in all", r, hashes.Load())
			}
		})
	}
}

// A source whose size changed is stale on its stats alone: nothing reads it
// to decide.
func TestASizeChangeIsStaleWithoutHashing(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	src, entry := filepath.Join(kb, "plan.eml"), CacheFile(cache, "plan.eml")
	x := newX(t, Options{})
	put(t, src, mailOf("first draft"))
	if r := x.Update(context.Background(), src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("first pass: %+v", r)
	}
	laterOnDisk(t, entry)
	put(t, src, mailOf("a longer second draft"))
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	hashes := countHashes(t)
	if ok, _ := Current(entry, src, st); ok || hashes.Load() != 0 {
		t.Fatalf("current %v after %d hashes, want stale after none", ok, hashes.Load())
	}
}

// An entry from before the stamp is current while it is newer than its
// source's last change, with no read. One whose source changed since in any
// way, its metadata alone or a copy that kept older times, says nothing of
// what it was read from: the source is read again, once, and stamped, and
// none of the earlier text stays.
func TestAnEntryFromBeforeTheStamp(t *testing.T) {
	needsCtime(t)
	ctx := context.Background()
	x := newX(t, Options{})
	t.Run("current", func(t *testing.T) {
		kb, cache := t.TempDir(), t.TempDir()
		src, entry := filepath.Join(kb, "plan.eml"), CacheFile(cache, "plan.eml")
		put(t, src, mailOf("first draft"))
		laterOnDisk(t, src)
		put(t, entry, []byte("From: a@example.com\nSubject: Plan\n\nfirst draft"))
		// An entry from before the stamp is current while it is newer than
		// its source's last change: no read, no pass.
		hashes := countHashes(t)
		if _, same, err := x.Unchanged(ctx, PassOptions{KBRoot: kb, CacheRoot: cache}); err != nil || !same {
			t.Fatalf("Unchanged %v, %v, want the entry kept", same, err)
		}
		if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Reused || hashes.Load() != 0 {
			t.Fatalf("unchanged pass: %+v, %d hashes, want the entry kept with no read", r, hashes.Load())
		}
		if got := EntryStamp(entry); got != "" {
			t.Fatalf("stamp %q, want none yet", got)
		}
		// A save of the same content moves the times: the entry is older and
		// has no stamp to check, so the source is read again and stamped.
		laterOnDisk(t, entry)
		put(t, src, mailOf("first draft"))
		if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
			t.Fatalf("after a save: %+v", r)
		}
		if got := EntryStamp(entry); len(strings.Fields(got)) != 4 {
			t.Fatalf("stamp %q, want size, mtime, ctime and a hash", got)
		}
	})
	t.Run("metadata changed since", func(t *testing.T) {
		kb, cache := t.TempDir(), t.TempDir()
		src, entry := filepath.Join(kb, "plan.eml"), CacheFile(cache, "plan.eml")
		put(t, src, mailOf("first draft"))
		laterOnDisk(t, src)
		put(t, entry, []byte("From: a@example.com\nSubject: Plan\n\nfirst draft"))
		laterOnDisk(t, entry)
		if err := os.Chmod(src, 0o640); err != nil {
			t.Fatal(err)
		}
		if _, same, err := x.Unchanged(ctx, PassOptions{KBRoot: kb, CacheRoot: cache}); err != nil || same {
			t.Fatalf("Unchanged %v, %v; a pass is due to read it", same, err)
		}
		if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
			t.Fatalf("after a chmod: %+v, want the source read", r)
		}
		if got := EntryStamp(entry); len(strings.Fields(got)) != 4 {
			t.Fatalf("stamp %q, want size, mtime, ctime and a hash", got)
		}
		// Stamped now, so the next such change costs a hash.
		laterOnDisk(t, entry)
		if err := os.Chmod(src, 0o600); err != nil {
			t.Fatal(err)
		}
		hashes := countHashes(t)
		if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Reused || hashes.Load() != 1 {
			t.Fatalf("after a second chmod: %+v, %d hashes, want the entry kept after one", r, hashes.Load())
		}
	})
	for _, c := range []struct {
		name, old, stamp string
		doc              []byte
	}{
		{"report.docx", "aardvark burrows", "", docx(t, "zeppelin hangars")},
		{"report.docx", "aardvark burrows", "<!-- extracted by downmark 0.10.0 -->\n\n", docx(t, "zeppelin hangars")},
		{"plan.eml", "aardvark burrows", "", mailOf("zeppelin hangars")},
	} {
		t.Run("a copy with older times over "+c.name+" "+c.stamp, func(t *testing.T) {
			kb, cache := t.TempDir(), t.TempDir()
			src, entry := filepath.Join(kb, c.name), CacheFile(cache, c.name)
			put(t, src, []byte("what the entry was read from"))
			laterOnDisk(t, src)
			put(t, entry, []byte(c.stamp+c.old))
			laterOnDisk(t, entry)
			put(t, src, c.doc)
			old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
			if err := os.Chtimes(src, old, old); err != nil {
				t.Fatal(err)
			}
			if _, same, err := x.Unchanged(ctx, PassOptions{KBRoot: kb, CacheRoot: cache}); err != nil || same {
				t.Fatalf("Unchanged %v, %v; a pass is due to read the copy", same, err)
			}
			if r := x.Update(ctx, src, c.name, cache); r.Action != Written {
				t.Fatalf("after the copy: %+v, want it read", r)
			}
			if got := IndexText(read(t, entry)); !strings.Contains(got, "zeppelin hangars") || strings.Contains(got, "aardvark") {
				t.Fatalf("entry: %q", got)
			}
			if got := EntryStamp(entry); len(strings.Fields(got)) != 4 {
				t.Fatalf("stamp %q, want size, mtime, ctime and a hash", got)
			}
		})
	}
}

// A file renamed with its entry (kb's moveCaches) has a new ctime and the
// same content: hashed once, not read again, and the stamp comes with it.
func TestARenamedFileKeepsItsEntry(t *testing.T) {
	needsCtime(t)
	kb, cache := t.TempDir(), t.TempDir()
	ctx := context.Background()
	x := newX(t, Options{})
	src := filepath.Join(kb, "plan.eml")
	entry := CacheFile(cache, "plan.eml")
	put(t, src, mailOf("first draft"))
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("first pass: %+v", r)
	}
	laterOnDisk(t, entry)
	to := filepath.Join(kb, "later", "final.eml")
	os.MkdirAll(filepath.Dir(to), 0o755)
	os.MkdirAll(filepath.Dir(CacheFile(cache, "later/final.eml")), 0o700)
	if err := os.Rename(src, to); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(CacheFile(cache, "plan.eml"), CacheFile(cache, "later/final.eml")); err != nil {
		t.Fatal(err)
	}
	hashes := countHashes(t)
	if r := x.Update(ctx, to, "later/final.eml", cache); r.Action != Reused || hashes.Load() > 1 {
		t.Fatalf("after the rename: %+v, %d hashes", r, hashes.Load())
	}
}

// An entry rewritten by another writer loses its stamp, and the pass reads
// it again: a stamp that names no content holds for nothing.
func TestARewrittenEntryIsReadAgain(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	src, entry := filepath.Join(kb, "plan.eml"), CacheFile(cache, "plan.eml")
	x := newX(t, Options{})
	put(t, src, mailOf("first draft"))
	if r := x.Update(context.Background(), src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("first pass: %+v", r)
	}
	put(t, entry, []byte("a writer that is not this one\n"))
	// The source changes after the other writer's entry: the entry is the
	// older one, so the pass reads the source again.
	laterOnDisk(t, entry)
	put(t, src, mailOf("second draft"))
	if r := x.Update(context.Background(), src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("after another writer: %+v", r)
	}
	if got := EntryStamp(entry); len(strings.Fields(got)) != 4 {
		t.Fatalf("stamp %q, want the entry stamped again", got)
	}
}

// An empty entry with a stamp line of its own is empty text: the stamp is
// metadata, so a failed image caption is still retried.
func TestAnEmptyEntryReadsAsEmpty(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "pic.png")
	put(t, src, []byte("png"))
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	entry := CacheFile(filepath.Join(dir, "cache"), "pic.png")
	if err := writeEntry(entry, "", src, st); err != nil {
		t.Fatal(err)
	}
	if ok, _ := fresh(entry, src, st); !ok {
		t.Fatalf("empty entry: not current")
	}
	if entryHasText(entry) {
		t.Fatalf("an empty entry reads as text")
	}
	if err := writeEntry(entry, "a caption", src, st); err != nil {
		t.Fatal(err)
	}
	if !entryHasText(entry) {
		t.Fatalf("an entry with a caption reads as empty")
	}
}

// A stamp of the size and mtime alone (studio/bugfixes) is upgraded on the
// next pass, and the upgraded stamp catches a copy of the same size that
// kept the old mtime.
func TestASizeAndMtimeStampIsReplacedWhenTheSourceChanges(t *testing.T) {
	needsCtime(t)
	kb, cache := t.TempDir(), t.TempDir()
	ctx := context.Background()
	src, entry := filepath.Join(kb, "plan.eml"), CacheFile(cache, "plan.eml")
	x := newX(t, Options{})
	put(t, src, mailOf("first draft"))
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	old := fmt.Sprintf("<!-- studio source %d %d -->\n", st.Size(), st.ModTime().UnixNano())
	laterOnDisk(t, src)
	put(t, entry, []byte(old+"From: a@example.com\nSubject: Plan\n\nfirst draft"))
	hashes := countHashes(t)
	if _, same, err := x.Unchanged(ctx, PassOptions{KBRoot: kb, CacheRoot: cache}); err != nil || !same {
		t.Fatalf("Unchanged %v, %v, want the entry kept", same, err)
	}
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Reused || hashes.Load() != 0 {
		t.Fatalf("unchanged pass: %+v, %d hashes, want it kept with no read", r, hashes.Load())
	}
	if got := EntryStamp(entry); len(strings.Fields(got)) != 2 {
		t.Fatalf("stamp %q, want it as it was", got)
	}
	// A save moves the times; a stamp of the size and mtime alone cannot
	// tell, so the source is read again and the full stamp written.
	laterOnDisk(t, entry)
	put(t, src, mailOf("first draft"))
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("after a save: %+v", r)
	}
	if got := EntryStamp(entry); len(strings.Fields(got)) != 4 {
		t.Fatalf("stamp %q, want size, mtime, ctime and a hash", got)
	}
	laterOnDisk(t, entry)
	copyKeepingTimes(t, src, mailOf("final draft"))
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("after the copy: %+v, want the full stamp to catch it", r)
	}
	if got := read(t, entry); !strings.Contains(got, "final draft") {
		t.Fatalf("entry: %q", got)
	}
}

// A source that changes while it is read is not counted as failed: nothing
// is written, the old entry and stamp stand, and the next pass reads the
// new version.
func TestASourceThatChangesWhileItIsReadIsLeftForTheNextPass(t *testing.T) {
	needsCtime(t)
	kb, cache := t.TempDir(), t.TempDir()
	ctx := context.Background()
	src, entry := filepath.Join(kb, "plan.eml"), CacheFile(cache, "plan.eml")
	x := newX(t, Options{})
	// The source moves as the pass hashes it: what a save during a sync
	// leaves.
	was := hashFile
	move := func(name string) (string, error) {
		sum, err := was(name)
		if err != nil {
			return sum, err
		}
		now := time.Now().Add(time.Second)
		if err := os.Chtimes(name, now, now); err != nil {
			t.Fatal(err)
		}
		return sum, nil
	}
	put(t, src, mailOf("first draft"))
	hashFile = move
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action == Failed || r.Err != nil {
		t.Fatalf("a new file that changed while read: %+v, want it left for the next pass", r)
	}
	hashFile = was
	if _, err := os.Stat(entry); err == nil {
		t.Fatal("an entry was written from a version that is not on disk")
	}
	// The pass after it, with the source still, writes the entry.
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("the next pass: %+v", r)
	}
	before := read(t, entry)
	// An old entry stands as it was.
	laterOnDisk(t, entry)
	put(t, src, mailOf("final draft"))
	hashFile = move
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Reused || r.Err != nil {
		t.Fatalf("a changed source over an entry: %+v, want the old entry kept", r)
	}
	hashFile = was
	if after := read(t, entry); after != before {
		t.Fatalf("the entry was rewritten while its source changed: %q", after)
	}
	// The pass after it reads the new version.
	if r := x.Update(ctx, src, "plan.eml", cache); r.Action != Written {
		t.Fatalf("the next pass: %+v", r)
	}
	if got := read(t, entry); !strings.Contains(got, "final draft") {
		t.Fatalf("entry: %q", got)
	}
}
