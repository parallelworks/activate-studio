package index

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

func TestSpareUsesOnlyFreeSlots(t *testing.T) {
	for _, c := range []struct{ slots, held, n int }{{4, 2, 100}, {4, 4, 50}, {8, 1, 3}, {2, 1, 0}, {1, 1, 1}} {
		sem := make(chan struct{}, c.slots)
		for range c.held {
			sem <- struct{}{}
		}
		seen := make([]int32, c.n)
		var active, most atomic.Int32
		var mu sync.Mutex
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			spare(c.n, sem, func(i int) {
				now := active.Add(1)
				mu.Lock()
				most.Store(max(most.Load(), now))
				mu.Unlock()
				atomic.AddInt32(&seen[i], 1)
				time.Sleep(200 * time.Microsecond)
				active.Add(-1)
			})
		}()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Fatalf("%+v: spare waited for a slot", c)
		}
		for i, k := range seen {
			if k != 1 {
				t.Fatalf("%+v: item %d ran %d times", c, i, k)
			}
		}
		if limit := int32(c.slots - c.held + 1); most.Load() > limit {
			t.Fatalf("%+v: %d at once, want at most %d", c, most.Load(), limit)
		}
		if c.n > c.slots && c.held < c.slots && most.Load() < 2 {
			t.Fatalf("%+v: read one at a time with %d slots free", c, c.slots-c.held)
		}
		if len(sem) != c.held {
			t.Fatalf("%+v: %d slots held after, want %d", c, len(sem), c.held)
		}
	}
}

// wordRowsOf is a words table's rows in rowid order.
func wordRowsOf(t *testing.T, db string) []string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rs, err := c.Query("SELECT tinode, fname, wordf FROM words ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var ino, name, text string
		if err := rs.Scan(&ino, &name, &text); err != nil {
			t.Fatal(err)
		}
		out = append(out, ino+"\x00"+name+"\x00"+text)
	}
	return out
}

func TestABigFolderIsReadSideBySide(t *testing.T) {
	kb, dir := t.TempDir(), t.TempDir()
	cache := filepath.Join(dir, "extract")
	d := filepath.Join(kb, "d")
	os.MkdirAll(d, 0o755)
	body := func(name string, n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%s line %d of the file %s, about the quokka.\n", name, i, name)
		}
		return b.String()
	}
	var names []string
	for i := range 240 {
		name := fmt.Sprintf("f%03d.txt", i)
		if err := os.WriteFile(filepath.Join(d, name), []byte(body(name, 20+i%37)), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	// Documents read from their extract entries, one with none.
	for i := range 30 {
		name := fmt.Sprintf("p%03d.pdf", i)
		os.WriteFile(filepath.Join(d, name), []byte("%PDF-1.4\n"), 0o644)
		if i == 7 {
			continue
		}
		entry := extract.CacheFile(cache, "d/"+name)
		os.MkdirAll(filepath.Dir(entry), 0o755)
		if err := os.WriteFile(entry, []byte(body(name, 15)), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	n := 0
	write := func(jobs int, previous string) (string, WordsResult) {
		t.Helper()
		n++
		root := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(filepath.Join(root, "d"), 0o755)
		os.WriteFile(filepath.Join(root, "d", "db.db"), nil, 0o644)
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: jobs, Previous: previous})
		if err != nil {
			t.Fatal(err)
		}
		return root, res
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	alone, _ := write(1, "")
	side, res := write(8, "")
	want := wordRowsOf(t, db(alone))
	if len(want) != len(names) {
		t.Fatalf("%d rows written alone, want %d", len(want), len(names))
	}
	for i, r := range want {
		parts := strings.SplitN(r, "\x00", 3)
		if parts[1] != names[i] || !strings.HasPrefix(parts[2], names[i]+" line 0 ") {
			t.Fatalf("row %d: %q holds %.40q", i, parts[1], parts[2])
		}
	}
	if got := wordRowsOf(t, db(side)); !slices.Equal(got, want) {
		t.Fatalf("read side by side, the rows differ from one at a time")
	}
	if res.Documents[".pdf"] == nil || res.Documents[".pdf"].Files != 30 || res.Documents[".pdf"].NoText != 1 {
		t.Fatalf("documents %+v", res.Documents[".pdf"])
	}
	// A sync side by side keeps the rest and leaves nothing beside db.db.
	if err := os.WriteFile(filepath.Join(d, "f100.txt"), []byte("f100.txt now about the numbat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fresh, _ := write(1, "")
	synced, sres := write(8, side)
	if sres.Kept != len(names)-1 {
		t.Fatalf("kept %d rows, want %d", sres.Kept, len(names)-1)
	}
	checkWords(t, db(synced))
	queries := []string{"quokka", "numbat", "\"line 3\"", "f1*"}
	if a, b := wordsState(t, db(synced), queries), wordsState(t, db(fresh), queries); a != b {
		t.Fatalf("the synced words differ from a fresh write:\n%s\nwant\n%s", a, b)
	}
	onlyDB(t, synced)
}

// onlyDB fails where an index tree holds anything but folders and db.db.
func onlyDB(t *testing.T, root string) {
	t.Helper()
	filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() && e.Name() != "db.db" {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
}

func TestAFolderWithNoTextLeavesNoClone(t *testing.T) {
	kb, dir := t.TempDir(), t.TempDir()
	cache := filepath.Join(dir, "extract")
	d := filepath.Join(kb, "d")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "a.txt"), []byte("the quokka\n"), 0o644)
	n := 0
	write := func(previous string) string {
		t.Helper()
		n++
		root := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(filepath.Join(root, "d"), 0o755)
		os.WriteFile(filepath.Join(root, "d", "db.db"), nil, 0o644)
		if _, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 4, Previous: previous}); err != nil {
			t.Fatal(err)
		}
		return root
	}
	before := write("")
	// Now its one file is a document with no entry: no text to keep.
	os.Remove(filepath.Join(d, "a.txt"))
	os.WriteFile(filepath.Join(d, "b.pdf"), []byte("%PDF-1.4\n"), 0o644)
	synced := write(before)
	if rows := wordRowsOf(t, filepath.Join(synced, "d", "db.db")); len(rows) != 0 {
		t.Fatalf("rows %q", rows)
	}
	onlyDB(t, synced)
}
