package extract

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// stubborn writes a helper that starts a grandchild, records both process
// ids in pids, and then outlives any timeout: what a wrapper script around
// pdftoppm, or soffice with its soffice.bin, looks like.
func stubborn(t *testing.T, dir string) (bin, pids string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	pids = filepath.Join(dir, "pids")
	bin = filepath.Join(dir, "helper")
	script := "#!/bin/sh\n[ \"$1\" = --warm ] && exit 0\nsleep 300 &\necho $$ $! > " + pids + "\nsleep 300\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// A new file's first exec can wait on a malware scan (macOS XProtect:
	// 0.6-2 s seen), past the timeouts these tests set.
	if out, err := exec.Command(bin, "--warm").CombinedOutput(); err != nil {
		t.Fatalf("the helper: %v %s", err, out)
	}
	return bin, pids
}

// gone waits for the processes listed in pids to exit.
func gone(t *testing.T, pids string) {
	t.Helper()
	b, err := os.ReadFile(pids)
	if err != nil {
		t.Fatalf("the helper did not start: %v", err)
	}
	var ids []int
	for _, f := range strings.Fields(string(b)) {
		n, _ := strconv.Atoi(f)
		ids = append(ids, n)
	}
	deadline := time.Now().Add(30 * time.Second) // returns as soon as they are gone
	for _, id := range ids {
		for alive(id) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if alive(id) {
			killHard(id)
			t.Errorf("process %d outlived the helper's timeout", id)
		}
	}
}

func TestHelperTimeoutKillsTheGroup(t *testing.T) {
	bin, pids := stubborn(t, t.TempDir())
	cmd, hctx, cancel := helper(context.Background(), 300*time.Millisecond, bin)
	defer cancel()
	start := time.Now()
	cmd.Run()
	if hctx.Err() == nil {
		t.Fatal("no timeout")
	}
	if d := time.Since(start); d > helperWaitDelay+60*time.Second {
		t.Fatalf("Run returned after %s", d)
	}
	gone(t, pids)
}

// TestRenderTimeout: a pdftoppm that does not finish is stopped at the
// render timeout with everything it started; having drawn no page, it
// leaves the document no OCR.
func TestRenderTimeout(t *testing.T) {
	dir := t.TempDir()
	bin, pids := stubborn(t, dir)
	defer func(d time.Duration) { ocrRenderTimeout = d }(ocrRenderTimeout)
	ocrRenderTimeout = 300 * time.Millisecond
	tools, _ := fakeTools(t, 2)
	tools.Pdftoppm = bin
	x := newX(t, Options{OCR: true, Tools: &tools})
	pdf := filepath.Join(dir, "a.pdf")
	put(t, pdf, pdfDoc("", ""))
	start := time.Now()
	if got := first(x.pdfOCR(context.Background(), pdf, 2, nil)); got != "" {
		t.Errorf("OCR text from a render that timed out: %q", got)
	}
	if d := time.Since(start); d > helperWaitDelay+60*time.Second {
		t.Fatalf("pdfOCR returned after %s", d)
	}
	gone(t, pids)
}

// TestTesseractTimeout: the same for one page's tesseract.
func TestTesseractTimeout(t *testing.T) {
	dir := t.TempDir()
	bin, pids := stubborn(t, dir)
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}})
	if _, err := x.tesseract(context.Background(), filepath.Join(dir, "p.png"), 300*time.Millisecond); err == nil {
		t.Error("no error after the timeout")
	}
	gone(t, pids)
}

// TestPassCancelKillsHelpers: stopping the pass stops a helper running.
func TestPassCancelKillsHelpers(t *testing.T) {
	dir := t.TempDir()
	bin, pids := stubborn(t, dir)
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if _, err := os.Stat(pids); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	x.tesseract(ctx, filepath.Join(dir, "p.png"), time.Hour)
	gone(t, pids)
}

// TestBuiltinRender: without pdftoppm the pages are drawn by the built-in
// renderer and read by tesseract, in page order.
func TestBuiltinRender(t *testing.T) {
	tools, log := fakeTools(t, 3)
	tools.Pdftoppm = ""
	x := newX(t, Options{OCR: true, Tools: &tools})
	pdf := filepath.Join(t.TempDir(), "a.pdf")
	put(t, pdf, pdfDoc("", "", ""))
	got := first(x.pdfOCR(context.Background(), pdf, 3, nil))
	want := OCRHeader + "\nink read from page-001.png\n\nink read from page-002.png\n\nink read from page-003.png"
	if got != want {
		t.Errorf("got %q", got)
	}
	b, _ := os.ReadFile(log)
	if strings.Contains(string(b), "pdftoppm") {
		t.Error("pdftoppm ran")
	}
}

// TestBuiltinRenderTimeout: each page gets renderPageTimeout and the
// render goes on after a page that runs out of it, writing what the page
// drew by then. With a timeout already past when a page starts, nothing
// is drawn and every page is still written: the page's fill shows only
// with the usual timeout. No wall-clock bound, so a loaded host cannot
// fail it.
func TestBuiltinRenderTimeout(t *testing.T) {
	defer func(d time.Duration) { renderPageTimeout = d }(renderPageTimeout)
	dir := t.TempDir()
	c := "0 0 612 792 re f"
	doc := bytes.Replace(pdfDoc("", ""), []byte("/Length 0 >>\nstream\n"), []byte("/Length "+strconv.Itoa(len(c))+" >>\nstream\n"+c), 1)
	pdf := filepath.Join(dir, "a.pdf")
	put(t, pdf, doc)
	centre := func(prefix string) []uint8 {
		t.Helper()
		pngs, _ := filepath.Glob(prefix + "-*.png")
		sort.Strings(pngs)
		var out []uint8
		for _, p := range pngs {
			f, err := os.Open(p)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			b := img.Bounds()
			out = append(out, color.GrayModel.Convert(img.At(b.Dx()/2, b.Dy()/2)).(color.Gray).Y)
		}
		return out
	}
	for _, tc := range []struct {
		timeout time.Duration
		want    []uint8 // centre grey of pages 1 and 2
	}{{time.Nanosecond, []uint8{255, 255}}, {time.Minute, []uint8{0, 255}}} {
		renderPageTimeout = tc.timeout
		prefix := filepath.Join(dir, fmt.Sprint(tc.timeout.Nanoseconds()))
		if err := renderBuiltin(context.Background(), pdf, 2, prefix); err != nil {
			t.Fatal(err)
		}
		if got := centre(prefix); fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("timeout %s: page centres %v, want %v", tc.timeout, got, tc.want)
		}
	}
}

// pagesThenStuck is a pdftoppm that writes two pages and a third as the
// file last holds, then does not finish.
func pagesThenStuck(t *testing.T, dir string, last []byte) (bin, pids string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	pids = filepath.Join(dir, "pids")
	third := filepath.Join(dir, "third")
	if err := os.WriteFile(third, last, 0o600); err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(dir, "pdftoppm")
	script := "#!/bin/sh\n[ \"$1\" = --warm ] && exit 0\nfor a in \"$@\"; do prefix=$a; done\n" +
		"printf png > \"$prefix-1.png\"; printf png > \"$prefix-2.png\"; cat " + third + " > \"$prefix-3.png\"\n" +
		"sleep 300 &\necho $$ $! > " + pids + "\nsleep 300\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "--warm").CombinedOutput(); err != nil {
		t.Fatalf("the helper: %v %s", err, out)
	}
	return bin, pids
}

// TestARenderOutOfTimeKeepsThePagesDrawn: the pages pdftoppm drew before
// its timeout are read; the one it was writing is read only where it is a
// whole PNG.
func TestARenderOutOfTimeKeepsThePagesDrawn(t *testing.T) {
	defer func(d time.Duration) { ocrRenderTimeout = d }(ocrRenderTimeout)
	ocrRenderTimeout = 500 * time.Millisecond
	whole := append([]byte("\x89PNG\r\n\x1a\n...."), pngEnd...)
	for _, c := range []struct {
		name  string
		third []byte
		want  string
	}{
		{"cut off", []byte("\x89PNG\r\n\x1a\n...."), "\nink read from page-1.png\n\nink read from page-2.png"},
		{"whole", whole, "\nink read from page-1.png\n\nink read from page-2.png\n\nink read from page-3.png"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			bin, pids := pagesThenStuck(t, dir, c.third)
			tools, _ := fakeTools(t, 5)
			tools.Pdftoppm = bin
			var logged []string
			x := newX(t, Options{OCR: true, Tools: &tools, Log: func(s string) { logged = append(logged, s) }})
			pdf := filepath.Join(dir, "a.pdf")
			put(t, pdf, pdfDoc("", "", "", "", ""))
			if got := first(x.pdfOCR(context.Background(), pdf, 5, nil)); got != OCRHeader+c.want {
				t.Errorf("got %q", got)
			}
			gone(t, pids)
			if len(logged) != 1 || !strings.Contains(logged[0], "are read") {
				t.Errorf("logged %q", logged)
			}
		})
	}
}

// TestAStoppedPassReadsNoPagesDrawn: a pass stopped while pdftoppm draws
// reads none of the pages drawn.
func TestAStoppedPassReadsNoPagesDrawn(t *testing.T) {
	dir := t.TempDir()
	bin, pids := pagesThenStuck(t, dir, []byte("png"))
	tools, log := fakeTools(t, 5)
	tools.Pdftoppm = bin
	x := newX(t, Options{OCR: true, Tools: &tools})
	pdf := filepath.Join(dir, "a.pdf")
	put(t, pdf, pdfDoc("", "", "", "", ""))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if _, err := os.Stat(pids); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if got := first(x.pdfOCR(ctx, pdf, 5, nil)); got != "" {
		t.Errorf("got %q", got)
	}
	gone(t, pids)
	if b, _ := os.ReadFile(log); strings.Contains(string(b), "page-") {
		t.Errorf("tesseract ran: %s", b)
	}
}

// TestPdftotextOutOfTimeKeepsItsPages: the pages pdftotext wrote whole
// before its timeout are kept, not the page it was writing, and the PDF
// reader, where allowed, reads on from there.
func TestPdftotextOutOfTimeKeepsItsPages(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	defer func(d time.Duration) { pdftotextTimeout = d }(pdftotextTimeout)
	pdftotextTimeout = 500 * time.Millisecond
	dir := t.TempDir()
	pids := filepath.Join(dir, "pids")
	bin := filepath.Join(dir, "pdftotext")
	script := "#!/bin/sh\n[ \"$1\" = --warm ] && exit 0\nprintf 'first page words\\fsecond page words\\fthird pa'\n" +
		"sleep 300 &\necho $$ $! > " + pids + "\nsleep 300\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "--warm").CombinedOutput(); err != nil {
		t.Fatalf("the helper: %v %s", err, out)
	}
	pdf := filepath.Join(dir, "a.pdf")
	put(t, pdf, pdfDoc("first page words", "second page words", "third page words"))
	for reader, want := range map[string]string{
		"auto":      "first page words\fsecond page words\fthird page words",
		"pdftotext": "first page words\fsecond page words\f",
	} {
		os.Remove(pids)
		x := newX(t, Options{PDFReader: reader, Tools: &Tools{Pdftotext: bin}})
		if got := first(x.pdfText(context.Background(), pdf)); got != want {
			t.Errorf("%s: got %q, want %q", reader, got, want)
		}
		gone(t, pids)
	}
}
