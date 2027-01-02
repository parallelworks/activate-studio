package extract

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/office"
)

// The text of a document read by LibreOffice is of the document alone: it
// is given a copy without the files it names and a profile with the
// settings. A web page under an Office name is read here, and what is no
// Office document is not read, with why.
func TestLegacyReadsTheDocumentAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	base := t.TempDir()
	soffice := filepath.Join(base, "soffice")
	script := `#!/bin/sh
for a; do case "$a" in -env:UserInstallation=file://*) p="${a#-env:UserInstallation=file://}";; esac; in="$a"; done
cp "$in" "` + base + `/given"; cp "$p/user/registrymodifications.xcu" "` + base + `/settings"
`
	if err := os.WriteFile(soffice, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	x, err := New(Options{Soffice: soffice, Jobs: 1, Tools: &Tools{}})
	if err != nil {
		t.Fatal(err)
	}
	put := func(name, b string) string {
		p := filepath.Join(base, name)
		if err := os.WriteFile(p, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range [][2]string{
		{"mimetype", "application/vnd.oasis.opendocument.text"},
		{"content.xml", `<d xmlns:xlink="http://www.w3.org/1999/xlink"><p>stays</p><image xlink:href="file:///srv/private/away.png"/></d>`},
	} {
		w, _ := z.Create(f[0])
		io.WriteString(w, f[1])
	}
	z.Close()
	if _, err := x.Legacy(t.Context(), put("a.odt", b.String())); err != nil {
		t.Fatal(err)
	}
	given, err := zip.OpenReader(filepath.Join(base, "given"))
	if err != nil {
		t.Fatal(err)
	}
	defer given.Close()
	f, err := given.Open("content.xml")
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := io.ReadAll(f); !strings.Contains(string(c), "stays") || strings.Contains(string(c), "away") {
		t.Errorf("given %s", c)
	}
	if s, _ := os.ReadFile(filepath.Join(base, "settings")); !strings.Contains(string(s), "BlockUntrustedRefererLinks") {
		t.Errorf("the settings: %s", s)
	}

	os.Remove(filepath.Join(base, "given"))
	text, err := x.Legacy(t.Context(), put("page.doc", `<html><body><p>The text of a page</p></body></html>`))
	if err != nil || !strings.Contains(text, "The text of a page") {
		t.Errorf("a web page: %q %v", text, err)
	}
	text, err = x.Legacy(t.Context(), put("rtf.odt", `{\rtf1 a}`))
	if text != "" || err == nil || ReasonFor("rtf.odt", err) != "RTF, which the Studio does not convert" {
		t.Errorf("RTF: %q %v", text, err)
	}
	if _, err := os.Stat(filepath.Join(base, "given")); err == nil {
		t.Error("LibreOffice was given one of them")
	}
}

// Where people sign in, a file from before 2007 the readers here get
// nothing from is not given to LibreOffice, and the library's card says
// what to do; text read of one before stays.
func TestOldFormatsWherePeopleSignIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	base := t.TempDir()
	soffice := filepath.Join(base, "program", "soffice")
	for p, b := range map[string]string{soffice: "#!/bin/sh\necho x >> \"" + base + "/started\"\n",
		filepath.Join(base, "share", "registry", "main.xcd"): `oor:name="BlockUntrustedRefererLinks" oor:name="DisableActiveContent"`} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	book, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "office", "budget.xls"))
	if err != nil {
		t.Fatal(err)
	}
	// A workbook under the names of the other two, whose readers find
	// nothing in it.
	lib, cache := filepath.Join(base, "lib"), filepath.Join(base, "cache")
	os.MkdirAll(lib, 0o755)
	for _, n := range []string{"a.ppt", "a.doc", "a.xls"} {
		if err := os.WriteFile(filepath.Join(lib, n), book, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	x, err := New(Options{Soffice: soffice, Jobs: 1, Tools: &Tools{}})
	if err != nil {
		t.Fatal(err)
	}
	started := func() bool { _, err := os.Stat(filepath.Join(base, "started")); return err == nil }
	office.SetAlone(false)
	t.Cleanup(func() { office.SetAlone(false) })
	for _, n := range []string{"a.ppt", "a.doc"} {
		r := x.Update(t.Context(), filepath.Join(lib, n), n, cache)
		if why := ReasonFor(filepath.Join(lib, n), r.Err); r.Action != Failed || !strings.Contains(why, "save it as .docx, .xlsx or .pptx") {
			t.Errorf("%s: %v %q", n, r.Action, why)
		}
	}
	if r := x.Update(t.Context(), filepath.Join(lib, "a.xls"), "a.xls", cache); r.Action != Written {
		t.Errorf("a workbook its own reader reads: %v %v", r.Action, r.Err)
	}
	if started() {
		t.Error("LibreOffice was started")
	}
	st, _ := os.Stat(filepath.Join(lib, "a.ppt"))
	if err := writeEntryText(CacheFile(cache, "a.ppt"), "read before", filepath.Join(lib, "a.ppt"), st); err != nil {
		t.Fatal(err)
	}
	if r := x.Update(t.Context(), filepath.Join(lib, "a.ppt"), "a.ppt", cache); r.Action != Reused {
		t.Errorf("text read before: %v %v", r.Action, r.Err)
	}
	os.Remove(CacheFile(cache, "a.ppt"))
	office.SetAlone(true)
	if x.Update(t.Context(), filepath.Join(lib, "a.ppt"), "a.ppt", cache); !started() {
		t.Error("LibreOffice was not started where nobody signs in")
	}
}
