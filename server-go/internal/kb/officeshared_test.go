package kb

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/office"
)

// officeBed is a library whose LibreOffice is a stand-in that draws an
// empty page and counts how often it was started.
func officeBed(t *testing.T) (m *Module, get func(ctx context.Context, rel string) error, started func() int) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	base := t.TempDir()
	roots := Roots{KBRoot: filepath.Join(base, "kb"), IndexBase: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "state")}
	soffice := filepath.Join(base, "program", "soffice")
	writeAt(t, filepath.Join(base, "share", "registry", "main.xcd"), []byte(`oor:name="BlockUntrustedRefererLinks" oor:name="DisableActiveContent"`))
	writeAt(t, soffice, []byte(`#!/bin/sh
for a; do [ "$o" = next ] && o="$a"; [ "$a" = --outdir ] && o=next; in="$a"; done
echo x >> "`+base+`/started"
b=$(basename "$in"); echo "%PDF-1.4" > "$o/${b%.*}.pdf"
`))
	os.Chmod(soffice, 0o755)
	t.Setenv("SOFFICE_BIN", soffice)
	m = &Module{Roots: roots, Libs: &Libraries{Roots: roots, Label: func() string { return "Notes" }}, Previews: &Previews{Roots: roots}}
	return m, func(ctx context.Context, rel string) error {
			return m.pdf(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/kb/pdf?path="+rel, nil).WithContext(ctx))
		}, func() int {
			b, _ := os.ReadFile(filepath.Join(base, "started"))
			return bytes.Count(b, []byte("x"))
		}
}

// Where people sign in a file from before 2007 has no pages, and no
// document has where they are turned off, not those drawn before either.
func TestOfficePagesWherePeopleSignIn(t *testing.T) {
	m, get, started := officeBed(t)
	old, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "office", "budget.xls"))
	if err != nil {
		t.Fatal(err)
	}
	writeAt(t, filepath.Join(m.Roots.KBRoot, "a.xls"), old)
	writeAt(t, filepath.Join(m.Roots.KBRoot, "a.docx"), wordFile(t, "stays"))
	writeAt(t, filepath.Join(m.Roots.KBRoot, "as-old.xls"), wordFile(t, "stays"))

	office.SetAlone(true)
	t.Cleanup(func() { office.SetAlone(false) })
	t.Setenv(office.PagesEnv, "off") // it is for where people sign in
	for _, rel := range []string{"a.xls", "a.docx"} {
		if err := get(t.Context(), rel); err != nil {
			t.Errorf("nobody signs in: %s: %v", rel, err)
		}
	}
	if started() != 2 {
		t.Fatalf("started %d times", started())
	}

	office.SetAlone(false)
	t.Setenv(office.PagesEnv, "")
	if err := get(t.Context(), "a.xls"); err == nil || !strings.Contains(err.Error(), "Save it as .docx, .xlsx or .pptx") {
		t.Errorf("an old workbook: %v", err)
	}
	for _, rel := range []string{"a.docx", "as-old.xls"} {
		if err := get(t.Context(), rel); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}

	was := started()
	t.Setenv(office.PagesEnv, "off")
	for _, rel := range []string{"a.docx", "a.xls", "as-old.xls"} {
		if err := get(t.Context(), rel); err == nil || !strings.Contains(err.Error(), "turned off on this Studio") {
			t.Errorf("pages off: %s: %v", rel, err)
		}
	}
	if started() != was {
		t.Error("LibreOffice was started")
	}
}

// A document that takes long to read keeps no other from being drawn, and
// one that nobody waits for is given up.
func TestASlowDocumentKeepsNoOtherWaiting(t *testing.T) {
	m, get, started := officeBed(t)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range [][2]string{{"mimetype", "application/vnd.oasis.opendocument.text"}, {"META-INF/manifest.xml", "<m/>"}, {"content.xml", "<c/>"},
		{"Pictures/a.svg", "<svg>" + strings.Repeat("<a/>", 20_000_000) + "</svg>"}} {
		w, err := z.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, f[1])
	}
	z.Close()
	writeAt(t, filepath.Join(m.Roots.KBRoot, "slow.odt"), b.Bytes())
	writeAt(t, filepath.Join(m.Roots.KBRoot, "a.docx"), wordFile(t, "stays"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	slow := make(chan error, 1)
	go func() { slow <- get(ctx, "slow.odt") }()
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	if err := get(t.Context(), "a.docx"); err != nil {
		t.Fatal(err)
	}
	waited := time.Since(start)
	select {
	case err := <-slow:
		t.Fatalf("the slow one was done already: %v", err)
	default:
	}
	if waited > 3*time.Second {
		t.Errorf("an ordinary document waited %v", waited)
	}
	cancel()
	start = time.Now()
	if err := <-slow; !errors.Is(err, context.Canceled) {
		t.Errorf("given up: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("given up, ended after %v", d)
	}
	if started() != 1 {
		t.Error(fmt.Sprint("started ", started(), " times"))
	}
}

// Two documents of one name and two kinds have pages of their own.
func TestDocumentsOfOneNameKeepTheirOwnPages(t *testing.T) {
	m, get, started := officeBed(t)
	writeAt(t, filepath.Join(m.Roots.KBRoot, "plan.docx"), wordFile(t, "theirs"))
	writeAt(t, filepath.Join(m.Roots.KBRoot, "plan.odt"), wordFile(t, "mine"))
	long := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(m.Roots.KBRoot, "plan.odt"), long, long)
	for i, rel := range []string{"plan.docx", "plan.odt"} {
		if err := get(t.Context(), rel); err != nil {
			t.Fatal(err)
		}
		if started() != i+1 {
			t.Errorf("%s: shown the pages drawn of the other", rel)
		}
	}
}
