package index

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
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

// A document saved again in a form no reader here takes is no longer
// found by the text of its earlier version after a sync.
func TestADocumentThatCanNoLongerBeReadLosesItsEarlierText(t *testing.T) {
	f := newFixture(t)
	doc := filepath.Join(f.kb, "alpha", "budget.docx")
	if err := os.WriteFile(doc, docxOf(t, "the salary of the okapi keeper"), 0o644); err != nil {
		t.Fatal(err)
	}
	buildDone(t, f)
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	if got := textOf(t, db, "budget.docx"); !strings.Contains(got, "okapi") {
		t.Fatalf("first build: %q", got)
	}

	time.Sleep(20 * time.Millisecond)
	ole := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, bytes.Repeat([]byte{0}, 4096)...)
	if err := os.WriteFile(doc, ole, 0o644); err != nil {
		t.Fatal(err)
	}
	_, body, _ := f.do("POST", "/api/index/sweep", nil)
	if got := textOf(t, db, "budget.docx"); got != "" {
		t.Errorf("after the sync (changed %v) budget.docx is indexed with %q", body["changed"], got)
	}
	if exists(extract.CacheFile(f.ix.P.ExtractCache, "alpha/budget.docx")) {
		t.Error("its extract entry is left for the viewer")
	}
}

func docxOf(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range [][2]string{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`},
	} {
		w, _ := zw.Create(f[0])
		w.Write([]byte(f[1]))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
