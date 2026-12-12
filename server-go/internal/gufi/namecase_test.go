package gufi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A name search finds a name whatever the case of its letters, accented
// and non-Latin ones too, and whether the name or the query is kept
// precomposed (NFC) or decomposed (NFD, as macOS often writes names).
func TestNameSearchFoldsCaseAndUnicodeForms(t *testing.T) {
	bin := gufiBin(t)
	base := t.TempDir()
	kb := filepath.Join(base, "kb")
	os.MkdirAll(kb, 0o755)
	files := []string{
		"Müller Studie.pdf",
		"Über die Messung.pdf",
		"Отчет за год.pdf",
		"Café Noir.pdf",
		"REPORT 2024.pdf",
		"Uber Rides.pdf",
	}
	for _, n := range files {
		if err := os.WriteFile(filepath.Join(kb, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix := filepath.Join(base, "ix")
	os.MkdirAll(ix, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), kb, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	for _, c := range []struct{ query, want, not string }{
		{"report", "REPORT 2024", ""},
		{"Müller", "Studie", ""},
		{"müller", "Studie", ""},
		{"über", "Messung", "Rides"},
		{"ÜBER", "Messung", "Rides"},
		{"отчет", "за год", ""},
		{"CAFÉ", "Noir", ""},
	} {
		out, err := exec.Command(filepath.Join(bin, ToolQuery), "-d", Delim, "-E", NamesSQL(c.query, 10), filepath.Join(ix, "kb")).CombinedOutput()
		if err != nil {
			t.Fatalf("gufi_query: %v %s", err, out)
		}
		if !strings.Contains(string(out), c.want) {
			t.Errorf("a name search for %q finds %q, not the file with %q", c.query, out, c.want)
		}
		if c.not != "" && strings.Contains(string(out), c.not) {
			t.Errorf("a name search for %q finds the file with %q: %q", c.query, c.not, out)
		}
	}
}
