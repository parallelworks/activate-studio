package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestExtractorsFile(t *testing.T) {
	if p, req := ExtractorsFile("/x.json", env(map[string]string{"STUDIO_EXTRACTORS": "/y.json"})); p != "/x.json" || !req {
		t.Errorf("flag: %s %v", p, req)
	}
	if p, req := ExtractorsFile("", env(map[string]string{"STUDIO_EXTRACTORS": "/y.json", "INDEX_BASE": "/b"})); p != "/y.json" || !req {
		t.Errorf("env: %s %v", p, req)
	}
	if p, req := ExtractorsFile("", env(map[string]string{"INDEX_BASE": "/b"})); p != filepath.Join("/b", "extractors.json") || req {
		t.Errorf("default: %s %v", p, req)
	}
}

func TestMainExtractorsDefault(t *testing.T) {
	base, kb, cache := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("INDEX_BASE", base)
	t.Setenv("STUDIO_EXTRACTORS", "")
	var out, errb bytes.Buffer
	// No default file: the pass runs.
	if rc := Main([]string{"--kb-root", kb, "--extract-cache", cache, "--no-ocr"}, &out, &errb); rc != 0 {
		t.Fatalf("rc %d: %s", rc, errb.String())
	}
	// A broken default file is reported and the pass still runs.
	os.WriteFile(filepath.Join(base, "extractors.json"), []byte("{"), 0o644)
	errb.Reset()
	if rc := Main([]string{"--kb-root", kb, "--extract-cache", cache, "--no-ocr"}, &out, &errb); rc != 0 || !strings.Contains(errb.String(), "not used") {
		t.Fatalf("rc %d: %s", rc, errb.String())
	}
	// A broken file named on purpose stops it.
	t.Setenv("STUDIO_EXTRACTORS", filepath.Join(base, "extractors.json"))
	if rc := Main([]string{"--kb-root", kb, "--extract-cache", cache, "--no-ocr"}, &out, &errb); rc != 2 {
		t.Fatalf("named broken file: rc %d", rc)
	}
	t.Setenv("STUDIO_EXTRACTORS", filepath.Join(base, "missing.json"))
	if rc := Main([]string{"--kb-root", kb, "--extract-cache", cache, "--no-ocr"}, &out, &errb); rc != 2 {
		t.Fatalf("named missing file: rc %d", rc)
	}
}

// --skip-file is the index's skip file: the pass enters a folder it does not
// list and passes over one it does; a skip file that cannot be read stops it.
func TestMainSkipFile(t *testing.T) {
	base, kb := t.TempDir(), t.TempDir()
	t.Setenv("INDEX_BASE", base)
	t.Setenv("STUDIO_EXTRACTORS", "")
	for _, rel := range []string{"build/a.docx", "build/b.docx", "data/c.docx"} {
		p := filepath.Join(kb, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("not a document"), 0o644)
	}
	files := func(args ...string) int {
		t.Helper()
		var out, errb bytes.Buffer
		args = append([]string{"--kb-root", kb, "--extract-cache", t.TempDir(), "--no-ocr", "--jobs", "1"}, args...)
		if rc := Main(args, &out, &errb); rc != 0 {
			t.Fatalf("rc %d: %s", rc, errb.String())
		}
		var s struct {
			Files int `json:"files"`
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &s); err != nil {
			t.Fatalf("summary %q: %v", out.String(), err)
		}
		return s.Files
	}
	if n := files(); n != 1 {
		t.Errorf("built-in list: %d files, want data/c.docx alone", n)
	}
	skip := filepath.Join(base, "skip-dirs.txt")
	os.WriteFile(skip, []byte("data\n"), 0o644)
	if n := files("--skip-file", skip); n != 2 {
		t.Errorf("data listed: %d files, want build/a.docx and build/b.docx", n)
	}
	var out, errb bytes.Buffer
	if rc := Main([]string{"--kb-root", kb, "--extract-cache", t.TempDir(), "--skip-file", filepath.Join(base, "missing.txt")}, &out, &errb); rc != 2 {
		t.Errorf("a missing skip file: rc %d", rc)
	}
}
