package kb

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ownersStub answers a library of one id for each owner, as My library is.
type ownersStub struct {
	remoteStub
	files map[string][]byte // by owner/path
}

func stubOwner(r *http.Request) string { return r.Header.Get("X-Owner") }

func (s *ownersStub) Library(r *http.Request, id string) (Library, error) {
	return Library{ID: id, Label: "My library", IndexRoot: "remote:" + stubOwner(r) + ":" + id, Site: "box"}, nil
}
func (s *ownersStub) Download(r *http.Request, _ Library, rel string) (string, []byte, error) {
	b, ok := s.files[stubOwner(r)+"/"+rel]
	if !ok {
		return "", nil, Error(404, "box: no such file")
	}
	return filepath.Base(rel), b, nil
}

// onePage is a one-page PDF of the width given.
func onePage(width int) []byte {
	return []byte(fmt.Sprintf("%%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 %d 100]>>endobj\ntrailer<</Root 1 0 R>>\n%%%%EOF\n", width))
}

// A file's page images and the PDF made of an Office file are kept by
// library and owner, and the main library's by path.
func TestRenderingsAreKeptByLibraryAndOwner(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("no pdftoppm")
	}
	base := t.TempDir()
	roots := Roots{KBRoot: filepath.Join(base, "kb"), IndexBase: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "state")}
	// Stands for LibreOffice: the document is its PDF already.
	office := filepath.Join(base, "soffice")
	if err := os.WriteFile(office, []byte("#!/bin/sh\nb=$(basename \"$7\"); cp \"$7\" \"$6/${b%.*}.pdf\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOFFICE_BIN", office)
	m := &Module{Roots: roots, Libs: &Libraries{Roots: roots, Label: func() string { return "Notes" }}, Previews: &Previews{Roots: roots}}
	files := map[string][]byte{}
	for i, f := range []string{"aaaa/plan.pdf", "aaaa/notes.docx", "bbbb/plan.pdf", "bbbb/notes.docx"} {
		files[f] = onePage(100 + 10*i)
		if strings.HasSuffix(f, ".docx") {
			files[f] = wordFile(t, "notes of "+f)
		}
	}
	old := LibraryResolver
	LibraryResolver = &ownersStub{files: files}
	defer func() { LibraryResolver = old }()

	get := func(owner, route, file string, serve func(http.ResponseWriter, *http.Request) error) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/kb/"+route+"?library=u-space-studio&page=1&path="+file, nil)
		r.Header.Set("X-Owner", owner)
		w := httptest.NewRecorder()
		if err := serve(w, r); err != nil || w.Code != 200 {
			t.Fatalf("%s %s %s: %v %d", owner, route, file, err, w.Code)
		}
		return w.Body.String()
	}
	for _, o := range []string{"aaaa", "bbbb"} {
		if got := get(o, "pdf", "notes.docx", m.pdf); wordText(t, got) != "notes of "+o+"/notes.docx" {
			t.Errorf("%s: not the PDF of their file", o)
		}
		get(o, "pdf-page", "plan.pdf", m.pdfPage)
		key := "u-space-studio@" + o
		for _, f := range []string{
			filepath.Join(roots.Renderings(key), "office", "notes.docx.pdf"),
			filepath.Join(roots.Renderings(key), "pages", "plan.pdf", "p1.png"),
		} {
			if !exists(f) {
				t.Errorf("not kept at %s", f)
			}
		}
	}
	if exists(filepath.Join(roots.Renderings(""), "office", "notes.docx.pdf")) {
		t.Error("kept at the main library's path")
	}
	if _, err := m.Previews.OfficeToPDF(t.Context(), writeAt(t, filepath.Join(roots.KBRoot, "main.docx"), wordFile(t, "main")), "", "main.docx"); err != nil || !exists(filepath.Join(roots.Renderings(""), "office", "main.docx.pdf")) {
		t.Errorf("the main library's is kept by path: %v", err)
	}
}

// wordFile is a Word document that holds text.
func wordFile(t *testing.T, text string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range [][2]string{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`},
	} {
		w, err := z.Create(p[0])
		if err == nil {
			_, err = io.WriteString(w, p[1])
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// wordPart is the body of the document in b, and wordText its first text.
func wordPart(t *testing.T, b string) string {
	t.Helper()
	z, err := zip.NewReader(strings.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	x, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(x)
}

func wordText(t *testing.T, b string) string {
	t.Helper()
	_, x, _ := strings.Cut(wordPart(t, b), "<w:t>")
	x, _, _ = strings.Cut(x, "</w:t>")
	return x
}

func writeAt(t *testing.T, p string, b []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// The main library's renderings and another library's are kept apart
// whatever a path in the main library is called, or how it is written.
func TestNoPathLeadsToAnotherLibrarysRenderings(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("no pdftoppm")
	}
	base := t.TempDir()
	key := "u-space-studio@bbbb"
	// A main folder whose own path ends as a library's renderings do.
	roots := Roots{KBRoot: filepath.Join(base, "libraries", key, "pages"), IndexBase: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "state")}
	m := &Module{Roots: roots, Libs: &Libraries{Roots: roots, Label: func() string { return "Notes" }}, Previews: &Previews{Roots: roots}}
	theirs := onePage(222)
	old := LibraryResolver
	LibraryResolver = &ownersStub{files: map[string][]byte{"bbbb/plan.pdf": theirs}}
	defer func() { LibraryResolver = old }()
	page := func(q string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/kb/pdf-page?page=1&"+q, nil)
		r.Header.Set("X-Owner", "bbbb")
		w := httptest.NewRecorder()
		if err := m.pdfPage(w, r); err != nil || w.Code != 200 {
			t.Fatalf("%s: %v %d", q, err, w.Code)
		}
		return w.Body.String()
	}
	ownPage := page("library=u-space-studio&path=plan.pdf")
	past := time.Now().Add(-time.Hour)
	for _, at := range []string{"plan.pdf", ".libraries/" + key + "/plan.pdf", "libraries/" + key + "/plan.pdf", "libraries/" + key + "/pages/plan.pdf", "renderings/libraries/" + key + "/pages/plan.pdf"} {
		p := writeAt(t, filepath.Join(roots.KBRoot, at), onePage(111))
		os.Chtimes(p, past, past)
		if page("library=kb&path="+at) == ownPage {
			t.Errorf("%s in the main library is shown as the other library's", at)
		}
	}
	// The same file, by a path that climbs out and back.
	if page("library=kb&path=../../../libraries/"+key+"/pages/plan.pdf") == ownPage {
		t.Error("a path that climbs is shown as the other library's")
	}
	if page("library=u-space-studio&path=plan.pdf") != ownPage {
		t.Error("the other library's is shown as the main library's")
	}
	for _, rel := range []string{"../../libraries/" + key + "/models/x", "/../../x", "a/../../../x"} {
		if p := roots.ModelCachePath("", rel); !strings.HasPrefix(p, filepath.Join(roots.Renderings(""), "models")+"/") {
			t.Errorf("%s is kept at %s", rel, p)
		}
	}
}

// What earlier versions kept is removed at a start, also when one ran in
// between, and what this one keeps stays until its library goes.
func TestEarlierRenderingsAreRemoved(t *testing.T) {
	base := t.TempDir()
	roots := Roots{IndexBase: base}
	put := func(p string) string { return writeAt(t, filepath.Join(base, p), []byte("x")) }
	key := "u-space-studio@aaaa"
	kept := put("renderings/main/office/notes.pdf")
	os.Chmod(filepath.Join(base, "renderings"), 0o755)
	theirs := []string{filepath.Join(roots.Renderings(key), "office", "notes.pdf"), filepath.Join(roots.Renderings(key), "pages", "plan.pdf", "p1.png"), roots.ModelCachePath(key, "part.stl")}
	for _, p := range theirs {
		writeAt(t, p, []byte("x"))
	}
	for _, start := range []string{"first", "after an earlier version ran"} {
		gone := []string{put("pdf-preview/notes.pdf"), put("pdf-preview/.libraries/parts/a.pdf"), put("pdf-pages/.libraries/u-space-studio/plan.pdf/p1.png"), put("model-cache/libraries/u-space-studio/part.stl.mdl"),
			put(".soffice/user/registrymodifications.xcu"), put("renderings/main/pdf/notes.pdf"), put("renderings/libraries/" + key + "/pdf/notes.pdf")}
		CloseRenderings(base)
		for _, p := range gone {
			for i := 0; i < 200 && exists(p); i++ {
				time.Sleep(10 * time.Millisecond)
			}
			if exists(p) {
				t.Errorf("%s start: %s is still there", start, p)
			}
		}
		for _, p := range append([]string{kept}, theirs...) {
			if !exists(p) {
				t.Errorf("%s start: %s was removed", start, p)
			}
		}
	}
	if st, err := os.Stat(filepath.Join(base, "renderings")); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("open to others: %v %v", st, err)
	}
	ForgetRenderings(base, key)
	for _, p := range theirs {
		if exists(p) {
			t.Errorf("%s outlives its library", p)
		}
	}
	if !exists(kept) {
		t.Error("the main library's went with it")
	}
}

// A move, a delete and a folder's delete in the main library reach its own
// renderings and no other library's.
func TestRenderingsFollowTheMainLibrarysFiles(t *testing.T) {
	base := t.TempDir()
	roots := Roots{KBRoot: filepath.Join(base, "kb"), IndexBase: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "state")}
	f := &Files{Roots: roots, Previews: &Previews{Roots: roots}}
	all := func(lib, rel string) []string {
		p := &Previews{Roots: roots}
		return []string{p.pdfOut(lib, rel), filepath.Join(p.pageDir(lib, rel), "p1.png"), roots.ModelCachePath(lib, rel)}
	}
	put := func(files []string) {
		for _, p := range files {
			writeAt(t, p, []byte("x"))
		}
	}
	is := func(what string, want bool, files []string) {
		t.Helper()
		for _, p := range files {
			if exists(p) != want {
				t.Errorf("%s: %s there is %v", what, p, !want)
			}
		}
	}
	theirs := append(all("u-space-studio@aaaa", "docs/a.docx"), all("parts", "docs/a.docx")...)
	put(theirs)
	put(all("", "docs/a.docx"))
	writeAt(t, filepath.Join(roots.KBRoot, "new/b.docx"), []byte("x"))
	st, err := os.Lstat(filepath.Join(roots.KBRoot, "new/b.docx"))
	if err != nil {
		t.Fatal(err)
	}
	f.moveCaches("docs/a.docx", "new/b.docx", st)
	is("moved from", false, all("", "docs/a.docx"))
	is("moved to", true, all("", "new/b.docx"))
	f.dropCaches("new/b.docx")
	is("deleted", false, all("", "new/b.docx"))
	put(all("", "docs/a.docx"))
	roots.RemoveFolderRenderings("docs")
	is("folder deleted", false, all("", "docs/a.docx"))
	is("another library's", true, theirs)
}
