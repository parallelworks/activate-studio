package index

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// A document copied over with the same size and the old mtime kept (cp -p,
// scp -p, touch -r) is read again, so search finds its new text and not its
// old: the extract pass's stamp carries the content's hash.
func TestASameSizeCopyRefreshesSearch(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the extract and words passes")
	}
	kb, index, cache := t.TempDir(), t.TempDir(), t.TempDir()
	rel := "notes"
	src := filepath.Join(kb, rel, "plan.eml")
	os.MkdirAll(filepath.Dir(src), 0o755)
	mail := func(body string) []byte {
		return []byte("From: a@example.com\nSubject: Plan\n\n" + body + "\n")
	}
	if err := os.WriteFile(src, mail("first draft"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The entry is stamped with the source's ctime: let the clock move
	// past the write before the copy replaces it.
	time.Sleep(10 * time.Millisecond)
	x, err := extract.New(extract.Options{Tools: &extract.Tools{}, Jobs: 1})
	if err != nil {
		t.Fatal(err)
	}
	run := func(wantWritten int) {
		t.Helper()
		s, err := x.Run(context.Background(), extract.PassOptions{KBRoot: kb, CacheRoot: cache})
		if err != nil || s.Written != wantWritten {
			t.Fatalf("extract: %+v, %v, want %d written", s, err, wantWritten)
		}
	}
	found := func(word string) bool {
		t.Helper()
		dbDir := filepath.Join(index, rel)
		os.MkdirAll(dbDir, 0o755)
		db := filepath.Join(dbDir, "db.db")
		if err := os.WriteFile(db, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := WriteWords(context.Background(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 1}); err != nil {
			t.Fatal(err)
		}
		h, err := sql.Open("sqlite", db)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		var n int
		if err := h.QueryRow("SELECT count(*) FROM words WHERE words MATCH ?", word).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	run(1)
	if !found("first") || found("final") {
		t.Fatalf("search before the copy: first %v, final %v", found("first"), found("final"))
	}
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	// Same size, same mtime, new content: what cp -p over the old copy
	// leaves, and what an mtime alone cannot see.
	if err := os.WriteFile(src, mail("final draft"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	run(1)
	if !found("final") || found("first") {
		t.Fatalf("search after the copy: first %v, final %v, want its new text", found("first"), found("final"))
	}
}
