package kb

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A preview gives LibreOffice a copy of the document without the files it
// names, and a profile of its own with the settings; what is no Office
// document is not given to it, and the answer says why.
func TestAPreviewIsOfTheDocumentAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	base := t.TempDir()
	roots := Roots{KBRoot: filepath.Join(base, "kb"), IndexBase: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "state")}
	soffice := filepath.Join(base, "soffice")
	// Keeps what it is given, and draws a page.
	script := `#!/bin/sh
for a; do case "$a" in -env:UserInstallation=file://*) p="${a#-env:UserInstallation=file://}";; --outdir) o=next;; *) [ "$o" = next ] && o="$a";; esac; in="$a"; done
cp "$in" "` + base + `/given"; cp "$p/user/registrymodifications.xcu" "` + base + `/settings"
b=$(basename "$in"); echo "%PDF-1.4" > "$o/${b%.*}.pdf"
`
	if err := os.WriteFile(soffice, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOFFICE_BIN", soffice)
	m := &Module{Roots: roots, Libs: &Libraries{Roots: roots, Label: func() string { return "Notes" }}, Previews: &Previews{Roots: roots}}
	get := func(rel string) (*httptest.ResponseRecorder, error) {
		w := httptest.NewRecorder()
		return w, m.pdf(w, httptest.NewRequest("GET", "/api/kb/pdf?path="+rel, nil))
	}

	writeAt(t, filepath.Join(roots.KBRoot, "a.docx"), wordFile(t, `stays</w:t></w:r><w:r><w:pict src="file:///srv/private/away.png"/><w:t>`))
	if w, err := get("a.docx"); err != nil || w.Code != 200 {
		t.Fatalf("not shown: %v %d", err, w.Code)
	}
	given, err := os.ReadFile(filepath.Join(base, "given"))
	if err != nil {
		t.Fatal(err)
	}
	if text := wordText(t, string(given)); text != "stays" {
		t.Errorf("given %q", text)
	}
	if x := wordPart(t, string(given)); strings.Contains(x, "away") {
		t.Errorf("given the name of another file: %s", x)
	}
	if x, _ := os.ReadFile(filepath.Join(base, "settings")); !strings.Contains(string(x), "BlockUntrustedRefererLinks") {
		t.Errorf("the settings: %s", x)
	}

	for rel, b := range map[string]string{"rtf.doc": `{\rtf1 a}`, "page.doc": `<html><img src="file:///srv/private/away.png"></html>`, "flat.odt": `<?xml version="1.0"?><office:document/>`} {
		os.Remove(filepath.Join(base, "given"))
		writeAt(t, filepath.Join(roots.KBRoot, rel), []byte(b))
		if _, err := get(rel); err == nil || !strings.Contains(err.Error(), "its pages are not shown") {
			t.Errorf("%s: %v", rel, err)
		}
		if exists(filepath.Join(base, "given")) {
			t.Errorf("%s was given to LibreOffice", rel)
		}
	}
}
