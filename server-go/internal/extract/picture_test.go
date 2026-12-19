package extract

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// picture is a small picture in one of the kinds read here.
func picture(t *testing.T, kind string) []byte {
	t.Helper()
	m := image.NewPaletted(image.Rect(0, 0, 40, 40), color.Palette{color.White, color.Black})
	var b bytes.Buffer
	var err error
	switch kind {
	case "png":
		err = png.Encode(&b, m)
	case "jpg":
		err = jpeg.Encode(&b, m, nil)
	case "gif":
		err = gif.Encode(&b, m, nil)
	case "webp":
		b.WriteString("RIFF\x00\x00\x00\x00WEBPVP8 ")
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pdfPicture is a PDF of one page that paints one picture stored as JPEG
// data.
func pdfPicture(data []byte) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 400] /Contents 4 0 R /Resources << /XObject << /I 5 0 R >> >> >>",
		"<< /Length 27 >>\nstream\nq 400 0 0 400 0 0 cm /I Do Q\nendstream",
		fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 400 /Height 400 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream", len(data), data),
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var at []int
	for i, o := range objs {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

// wordPicture is a PNG that reads HILL TILL HILL TILL HILL.
func wordPicture(t *testing.T) []byte {
	t.Helper()
	letters := map[rune][7]string{
		'H': {"#   #", "#   #", "#   #", "#####", "#   #", "#   #", "#   #"},
		'I': {"#####", "  #  ", "  #  ", "  #  ", "  #  ", "  #  ", "#####"},
		'L': {"#    ", "#    ", "#    ", "#    ", "#    ", "#    ", "#####"},
		'T': {"#####", "  #  ", "  #  ", "  #  ", "  #  ", "  #  ", "  #  "},
	}
	const dot = 8
	m := image.NewPaletted(image.Rect(0, 0, 27*6*dot, 12*dot), color.Palette{color.White, color.Black})
	for n, c := range "HILL TILL HILL TILL HILL" {
		for y, row := range letters[c] {
			for x, on := range row {
				for i := 0; on == '#' && i < dot*dot; i++ {
					m.SetColorIndex((6+n*6+x)*dot+i%dot, (2+y)*dot+i/dot, 1)
				}
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// OCR is given pictures only: tesseract takes anything else for a list of
// the pictures to read.
func TestOnlyPicturesAreReadByOCR(t *testing.T) {
	bin, err := exec.LookPath("tesseract")
	if err != nil {
		t.Skip("no tesseract")
	}
	dir := t.TempDir()
	found := filepath.Join(dir, "elsewhere.png")
	put(t, found, wordPicture(t))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}})
	if s, err := x.tesseract(context.Background(), found, ocrImageTimeout); err != nil || !strings.Contains(s, "HILL TILL") {
		t.Fatalf("tesseract does not read the test's picture: %q %v", s, err)
	}
	list := []byte(strings.Repeat(found+"\n", 1+MinImageBytes/len(found)))
	kb, cache := filepath.Join(dir, "kb"), filepath.Join(dir, "cache")
	for _, name := range []string{"a.png", "a.jpg", "a.gif", "a.webp"} {
		put(t, filepath.Join(kb, name), list)
	}
	put(t, filepath.Join(kb, "a.pdf"), pdfPicture(list))
	words, _ := os.ReadFile(found)
	put(t, filepath.Join(kb, "real.jpg"), append(words, make([]byte, MinImageBytes)...)) // a PNG by another name is read
	for _, name := range []string{"a.png", "a.jpg", "a.gif", "a.webp", "a.pdf", "real.jpg"} {
		r := x.Update(context.Background(), filepath.Join(kb, name), name, cache)
		b, _ := os.ReadFile(CacheFile(cache, name))
		if got, want := strings.Contains(string(b)+r.Text, "HILL TILL"), name == "real.jpg"; got != want {
			t.Errorf("%s: read the picture elsewhere or not its own: %v, want %v (%v)", name, got, want, r.Err)
		}
	}
}

// What tesseract is given is a copy under the name of its own kind.
func TestAPictureIsKnownByItsBytes(t *testing.T) {
	for kind, want := range map[string]string{"png": "png", "jpg": "jpg", "gif": "gif", "webp": "webp"} {
		if got := pictureKind(picture(t, kind)); got != want {
			t.Errorf("%s: %q", kind, got)
		}
	}
	for _, s := range []string{"", "/etc/hosts\n", "GIF8", "GIF88a", "RIFF0000WAVE", "II*\x00", "BM", "\x89PNG", "%PDF-1.4", "http://127.0.0.1/a.png\n"} {
		if got := pictureKind([]byte(s)); got != "" {
			t.Errorf("%q taken for %s", s, got)
		}
	}
}

// A small picture is read where a person attached it to a chat, and passed
// by elsewhere, whatever path the file is opened by.
func TestASmallAttachedPictureIsRead(t *testing.T) {
	tools, _ := fakeTools(t, 1)
	kb, cache := t.TempDir(), t.TempDir()
	reach.Set(reach.Policy{Hold: true})
	t.Cleanup(reach.Reset)
	x := newX(t, Options{OCR: true, Tools: &tools})
	for rel, want := range map[string]bool{"uploads/chat/attached.png": true, "figures/attached.png": false} {
		put(t, filepath.Join(kb, filepath.FromSlash(rel)), picture(t, "png"))
		x.Update(context.Background(), filepath.Join(kb, filepath.FromSlash(rel)), rel, cache)
		b, _ := os.ReadFile(CacheFile(cache, rel))
		if got := strings.Contains(string(b), "ink read"); got != want {
			t.Errorf("%s: read %v, want %v", rel, got, want)
		}
	}
}

// The copies tesseract reads are named by their real path: on macOS its
// image library takes a path that begins with /tmp/, where /tmp is a link
// to /private/tmp, for one in the account's own temp folder.
func TestTheCopiesTesseractReadsHaveTheirRealPath(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "tmp")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", link)
	src := filepath.Join(t.TempDir(), "scan.png")
	put(t, src, picture(t, "png"))
	at, kind, done, err := pictureOf(src)
	if err != nil || kind != "png" {
		t.Fatalf("pictureOf: %q %q %v", at, kind, err)
	}
	defer done()
	if resolved, err := filepath.EvalSymlinks(at); err != nil || resolved != at {
		t.Errorf("the picture is copied to %s, by a link to %s", at, resolved)
	}
	b, _ := os.ReadFile(at)
	if !bytes.Equal(b, picture(t, "png")) {
		t.Error("the copy is not the picture")
	}
	dir, err := tempFolder("studio-ocr-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if resolved, _ := filepath.EvalSymlinks(dir); resolved != dir {
		t.Errorf("the pages are rendered in %s, by a link to %s", dir, resolved)
	}
}

// When tesseract prints nothing, the pass logs why.
func TestTesseractReadingNothingIsLogged(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tesseract")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'Error in fopenReadStream: file not found' >&2\necho second line >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var logged []string
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Log: func(s string) { logged = append(logged, s) }})
	if s, _ := x.tesseract(context.Background(), "/nowhere/scan.png", ocrImageTimeout); s != "" {
		t.Fatalf("read %q", s)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "exit status 1") || !strings.Contains(logged[0], "fopenReadStream: file not found") || strings.Contains(logged[0], "second line") {
		t.Errorf("logged %q", logged)
	}

	// A picture with no text in it, read without error, is not logged.
	quiet := filepath.Join(t.TempDir(), "tesseract")
	if err := os.WriteFile(quiet, []byte("#!/bin/sh\necho 'Estimating resolution as 300' >&2\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	logged = nil
	x = newX(t, Options{OCR: true, Tools: &Tools{Tesseract: quiet}, Log: func(s string) { logged = append(logged, s) }})
	if s, _ := x.tesseract(context.Background(), "/nowhere/photo.png", ocrImageTimeout); s != "" || len(logged) != 0 {
		t.Errorf("a picture with no text: read %q, logged %q", s, logged)
	}
}
