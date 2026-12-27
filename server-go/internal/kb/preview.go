package kb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/office"
)

// MIME is preview.ts's table: what a file is served as.
var MIME = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml",
	".pdf": "application/pdf",
	".md":  "text/plain; charset=utf-8", ".txt": "text/plain; charset=utf-8",
	".html": "text/html; charset=utf-8", ".json": "application/json",
	".csv": "text/csv; charset=utf-8",
}

// MimeFor is preview.ts's mimeFor.
func MimeFor(p string) string {
	if t, ok := MIME[strings.ToLower(ExtName(p))]; ok {
		return t
	}
	return "application/octet-stream"
}

// Convertible are the office formats LibreOffice renders as PDF.
var Convertible = set(".docx", ".pptx", ".xlsx", ".doc", ".ppt", ".xls", ".odt", ".odp", ".ods")

// Previews renders office documents and PDF pages with the optional
// helpers: LibreOffice's soffice and poppler's pdfinfo and pdftoppm.
type Previews struct {
	Roots Roots
	// Getenv is os.Getenv; tests replace it.
	Getenv func(string) string
	// One LibreOffice at a time: each takes a core and much memory.
}

func (p *Previews) env(k string) string {
	if p.Getenv != nil {
		return p.Getenv(k)
	}
	return os.Getenv(k)
}

// Soffice is extractors.ts's findSoffice: SOFFICE_BIN, the PATH, then where
// LibreOffice's installer puts it. "" when there is none.
func (p *Previews) Soffice() string {
	if b := p.env("SOFFICE_BIN"); b != "" {
		return b
	}
	if b, err := exec.LookPath("soffice"); err == nil {
		return b
	}
	return InstalledSoffice(runtime.GOOS, os.Getenv)
}

// InstalledSoffice is LibreOffice's soffice where its installer puts it,
// which is not on the PATH: the app in Applications on macOS, and its
// folder in Program Files on Windows (or in the user's own programs, for
// an install without administrator rights). "" when it is not there.
func InstalledSoffice(goos string, getenv func(string) string) string {
	var cands []string
	switch goos {
	case "darwin":
		home, _ := os.UserHomeDir()
		for _, app := range []string{"/Applications/LibreOffice.app", filepath.Join(home, "Applications", "LibreOffice.app")} {
			cands = append(cands, filepath.Join(app, "Contents", "MacOS", "soffice"))
		}
	case "windows":
		for _, k := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
			if d := getenv(k); d != "" {
				cands = append(cands, filepath.Join(d, "LibreOffice", "program", "soffice.exe"))
			}
		}
		if d := getenv("LOCALAPPDATA"); d != "" {
			cands = append(cands, filepath.Join(d, "Programs", "LibreOffice", "program", "soffice.exe"))
		}
	}
	for _, b := range cands {
		if exists(b) {
			return b
		}
	}
	return ""
}

// pdfOut is where the PDF of an office document at rel in lib (a StateKey,
// "" for the main library) is cached, by its whole name: a folder can hold
// plan.docx and plan.odt.
func (p *Previews) pdfOut(lib, rel string) string {
	return p.Roots.rendering(lib, "office", rel+".pdf")
}

func (p *Previews) pageDir(lib, rel string) string {
	return p.Roots.rendering(lib, "pages", rel)
}

// PreviewPaths are the cached renderings of a file in the main library, so
// a move can carry them: its PDF and its page images.
func (p *Previews) PreviewPaths(rel string) (file, pages string) {
	return p.PreviewPathsIn("", rel)
}

// PreviewPathsIn is PreviewPaths in the library lib (its StateKey, "" the
// main library).
func (p *Previews) PreviewPathsIn(lib, rel string) (file, pages string) {
	return p.pdfOut(lib, rel), p.pageDir(lib, rel)
}

// RemovePreviewIn is RemovePreview in the library lib.
func (p *Previews) RemovePreviewIn(lib, rel string) {
	os.Remove(p.pdfOut(lib, rel))
	os.RemoveAll(p.pageDir(lib, rel))
}

// RemovePreview drops the cached renderings of a file in the main library.
func (p *Previews) RemovePreview(rel string) {
	os.Remove(p.pdfOut("", rel))
	os.RemoveAll(p.pageDir("", rel))
}

// OfficeToPDF is preview.ts's officeToPdf: the document rendered by
// LibreOffice, cached by the source's modification time. A host without
// LibreOffice, and a document it is not given, get a 415 that says so.
func (p *Previews) OfficeToPDF(ctx context.Context, abs, lib, rel string) (string, error) {
	in, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer in.Close()
	src, err := in.Stat()
	if err != nil {
		return "", err
	}
	if err := office.Closed(office.Head(in)); err != nil {
		return "", refusal(err)
	}
	outFile := p.pdfOut(lib, rel)
	made := func() bool {
		c, err := os.Stat(outFile)
		return err == nil && mtimeMs(c) >= mtimeMs(src)
	}
	if made() {
		return outFile, nil
	}
	bin := p.Soffice()
	shown := bin
	if bin == "" {
		bin, shown = "soffice", "soffice"
	}
	missing := func() error {
		msg := fmt.Sprintf("LibreOffice is not available on this deployment (%s not found), so Word, PowerPoint and Excel files cannot be rendered here.", shown)
		switch runtime.GOOS {
		case "darwin":
			msg += " Install LibreOffice in Applications to preview them; their text is still shown."
		case "windows":
			msg += " Install LibreOffice to preview them; their text is still shown."
		}
		return Error(415, "%s", msg)
	}
	if bin, err = exec.LookPath(bin); err != nil {
		return "", missing()
	}
	// Each document made ready is a copy on the disk until it is drawn.
	select {
	case ready <- struct{}{}:
		defer func() { <-ready }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	run, err := office.Prepare(ctx, bin, rel, in, src.Size(), "pdf")
	if err != nil {
		return "", refusal(err)
	}
	defer run.Done()
	done, err := office.Turn(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	if made() { // for another who asked
		return outFile, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, run.Args...)
	cmd.Env = append(os.Environ(), run.Env...)
	var se strings.Builder
	cmd.Stderr = &se
	if err := memlimit.RunNeeding(cmd, 256<<20); err != nil {
		if e := memoryError(err); e != nil {
			return "", e
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", missing()
		}
		detail := se.String()
		if detail == "" {
			detail = "Command failed: " + strings.Join(cmd.Args, " ")
		}
		return "", Error(415, "conversion failed: %s", detail)
	}
	pdf := run.Out()
	if pdf == "" {
		return "", errors.New("conversion produced no output")
	}
	if err := os.MkdirAll(filepath.Dir(outFile), 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(outFile), ".making-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	whole := filepath.Join(tmp, "a.pdf")
	if err := copyPlain(pdf, whole); err != nil {
		return "", err
	}
	if err := os.Rename(whole, outFile); err != nil {
		return "", err
	}
	return outFile, nil
}

// ready has a place for each document made ready to be drawn at a time.
var ready = make(chan struct{}, 4)

// refusal is err as the viewer is answered.
func refusal(err error) error {
	var no *office.Refused
	if errors.As(err, &no) {
		return Error(415, "%s", no.Why)
	}
	return err
}

// copyPlain copies the plain file at from to a new file at to.
func copyPlain(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// PreviewPDF is the PDF behind a preview: the file itself, or its
// LibreOffice rendering for an office document.
func (p *Previews) PreviewPDF(ctx context.Context, abs, lib, rel string) (string, error) {
	if Convertible[strings.ToLower(ExtName(rel))] {
		return p.OfficeToPDF(ctx, abs, lib, rel)
	}
	return abs, nil
}

var pagesLine = regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)

// PageCount is pdfinfo's page count.
func (p *Previews) PageCount(ctx context.Context, pdf string) (int, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "pdfinfo", pdf)
	var se strings.Builder
	cmd.Stderr = &se
	out, err := cmd.Output()
	if err != nil {
		if e := popplerMissing(err, "pdfinfo"); e != nil {
			return 0, e
		}
		return 0, errors.New(firstNonEmpty(se.String(), err.Error()))
	}
	m := pagesLine.FindSubmatch(out)
	if m == nil {
		return 0, errors.New("pdfinfo reported no page count")
	}
	n, _ := strconv.Atoi(string(m[1]))
	return n, nil
}

var pageFile = regexp.MustCompile(`^p-?0*(\d+)\.png$`)

// PageDPIs are the resolutions a page image is drawn at. The first fits
// the Viewer's column; it asks for the others as a page is zoomed in.
var PageDPIs = []int{130, 200, 300, 400}

// PageDPI is the resolution in PageDPIs for a wanted one: the least that
// is at least as fine, and the finest past the last.
func PageDPI(want float64) int {
	for _, d := range PageDPIs {
		if want <= float64(d) {
			return d
		}
	}
	return PageDPIs[len(PageDPIs)-1]
}

// PagePNG renders one page (1-based) at dpi, one of PageDPIs, cached by
// the PDF's modification time, and returns the image's path. Each
// resolution but the first is kept in a folder of its own.
func (p *Previews) PagePNG(ctx context.Context, abs, lib, rel string, page, dpi int) (string, error) {
	dpi = PageDPI(float64(dpi))
	pdf, err := p.PreviewPDF(ctx, abs, lib, rel)
	if err != nil {
		return "", err
	}
	src, err := os.Stat(pdf)
	if err != nil {
		return "", err
	}
	dir := p.pageDir(lib, rel)
	if dpi != PageDPIs[0] {
		dir = filepath.Join(dir, "r"+strconv.Itoa(dpi))
	}
	outFile := filepath.Join(dir, fmt.Sprintf("p%d.png", page))
	if c, err := os.Stat(outFile); err == nil && mtimeMs(c) >= mtimeMs(src) {
		return outFile, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// A stale image goes first: pdftoppm writes p-N.png, which is renamed
	// to pN.png below only when that is missing, so an old pN.png left in
	// place was served again for a PDF rewritten under the same name.
	if err := os.Remove(outFile); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	n := strconv.Itoa(page)
	cmd := exec.CommandContext(cctx, "pdftoppm", "-f", n, "-l", n, "-r", strconv.Itoa(dpi), "-png", pdf, filepath.Join(dir, "p"))
	var se strings.Builder
	cmd.Stderr = &se
	if err := memlimit.Run(cmd); err != nil {
		if e := memoryError(err); e != nil {
			return "", e
		}
		if e := popplerMissing(err, "pdftoppm"); e != nil {
			return "", e
		}
		// pdftoppm refuses a page past the end ("Wrong page range
		// given"); the count says whether that is what happened.
		if total, cerr := p.PageCount(ctx, pdf); cerr == nil && page > total {
			return "", &PastLastPage{Page: page, Pages: total}
		}
		return "", fmt.Errorf("page render failed: %s", firstNonEmpty(se.String(), err.Error()))
	}
	// pdftoppm writes <prefix>-<page>.png, zero-padded once the page count
	// needs it; whatever it wrote becomes pN.png.
	if !exists(outFile) {
		entries, _ := os.ReadDir(dir)
		made := ""
		for _, e := range entries {
			if e.Name() == filepath.Base(outFile) {
				continue
			}
			if m := pageFile.FindStringSubmatch(e.Name()); m != nil {
				if v, _ := strconv.Atoi(m[1]); v == page {
					made = e.Name()
					break
				}
			}
		}
		if made == "" {
			return "", errors.New("page render produced no output")
		}
		if err := os.Rename(filepath.Join(dir, made), outFile); err != nil {
			return "", err
		}
	}
	return outFile, nil
}

// popplerMissing is the 415 for a host without poppler, whose pdfinfo and
// pdftoppm draw PDF pages; the viewer shows a PDF's text instead and says
// why. The macOS app does not include poppler; its server's PATH has
// Homebrew's, so installing it there brings the page images. nil for any
// other failure.
func popplerMissing(err error, tool string) error {
	if !errors.Is(err, exec.ErrNotFound) && !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	msg := fmt.Sprintf("poppler's %s is not installed", tool)
	if runtime.GOOS == "darwin" {
		msg += "; brew install poppler adds it"
	}
	return Error(415, "%s", msg)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// renderingsDir holds the renderings under INDEX_BASE (Roots.Renderings).
const renderingsDir = "renderings"

// CloseRenderings is run when the Studio starts. The folder of renderings
// is closed to other accounts on this host. The folders earlier versions
// kept theirs in are removed, also when one ran here in between (Roll
// back); a rendering is made again when it is asked for.
func CloseRenderings(indexBase string) {
	top := filepath.Join(indexBase, renderingsDir)
	os.MkdirAll(top, 0o700)
	os.Chmod(top, 0o700)
	go office.RemoveLeftovers()
	old := []string{filepath.Join(indexBase, "pdf-preview"), filepath.Join(indexBase, "pdf-pages"), filepath.Join(indexBase, "model-cache"),
		// LibreOffice's, which has a profile of its own for each document
		// now, and the PDFs it made of documents as they were, with what
		// they named of other files (internal/office).
		filepath.Join(indexBase, ".soffice"), filepath.Join(top, "main", "pdf")}
	theirs, _ := os.ReadDir(filepath.Join(top, "libraries"))
	for _, lib := range theirs {
		old = append(old, filepath.Join(top, "libraries", lib.Name(), "pdf"))
	}
	for _, p := range old {
		if exists(p) {
			go func() {
				if err := os.RemoveAll(p); err != nil {
					slog.Warn("earlier previews could not be removed", "folder", p, "error", err)
				}
			}()
		}
	}
}

// ForgetRenderings removes what is kept of a library's renderings, by its
// StateKey.
func ForgetRenderings(indexBase, key string) {
	if key != "" {
		os.RemoveAll(Roots{IndexBase: indexBase}.Renderings(key))
	}
}

// memoryError is a render the Studio's memory limit held back or stopped,
// as the page gets it (503: try again), nil for any other failure.
func memoryError(err error) error {
	if memlimit.IsMemory(err) {
		return Error(503, "%s", err.Error())
	}
	return nil
}
