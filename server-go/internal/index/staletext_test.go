package index

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mailOf(body string) string {
	return "From: a@example.org\r\nSubject: memo\r\nContent-Type: text/plain\r\n\r\n" + body + "\r\n"
}

func buildDone(t *testing.T, f *fixture) {
	t.Helper()
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s: %v", j.State, j.Error)
	}
}

// textOf is the words row of name in a folder's db.db, or "".
func textOf(t *testing.T, db, name string) string {
	t.Helper()
	for _, w := range words(t, db) {
		if w[1] == name {
			return w[2]
		}
	}
	return ""
}

// A document replaced by a copy that keeps an older mtime (cp -p, rsync
// -a, a restore from a backup) is indexed with the copy's text after a
// sync and after a whole rebuild.
func TestAnOlderCopyOverADocumentIsIndexedWithItsOwnText(t *testing.T) {
	f := newFixture(t)
	incoming := filepath.Join(t.TempDir(), "memo.eml")
	write(t, incoming, mailOf("the final version names the pangolin"))
	hourAgo := time.Now().Add(-time.Hour)
	os.Chtimes(incoming, hourAgo, hourAgo)
	memo := filepath.Join(f.kb, "alpha", "memo.eml")
	write(t, memo, mailOf("the first draft names the aardvark"))
	buildDone(t, f)
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	if got := textOf(t, db, "memo.eml"); !strings.Contains(got, "aardvark") {
		t.Fatalf("first build: %q", got)
	}

	time.Sleep(20 * time.Millisecond)
	b, _ := os.ReadFile(incoming)
	write(t, memo, string(b))
	os.Chtimes(memo, hourAgo, hourAgo)
	_, body, _ := f.do("POST", "/api/index/sweep", nil)
	if got := textOf(t, db, "memo.eml"); !strings.Contains(got, "pangolin") {
		t.Errorf("after the sync (changed %v) memo.eml is indexed as %q", body["changed"], got)
	}
	buildDone(t, f)
	if got := textOf(t, db, "memo.eml"); !strings.Contains(got, "pangolin") {
		t.Errorf("after a whole rebuild memo.eml is indexed as %q", got)
	}
}
