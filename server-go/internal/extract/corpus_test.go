package extract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// testdata/corpus, read as a deployment reads it: each document's index
// text holds what testdata/expectations.json says it must. The OCR cases
// need tesseract and are skipped without it.
func TestCorpus(t *testing.T) {
	repo := filepath.Join("..", "..", "..", "testdata")
	b, err := os.ReadFile(filepath.Join(repo, "expectations.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expectations map[string]json.RawMessage
	if err := json.Unmarshal(b, &expectations); err != nil {
		t.Fatal(err)
	}
	kb := t.TempDir()
	if err := os.CopyFS(kb, os.DirFS(filepath.Join(repo, "corpus"))); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var logged []string
	x, err := New(Options{OCR: true, Log: func(s string) { mu.Lock(); logged = append(logged, s); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	first, err := x.Run(t.Context(), PassOptions{KBRoot: kb, CacheRoot: cache})
	if err != nil {
		t.Fatal(err)
	}

	indexed := func(rel string) (string, bool) {
		file := CacheFile(cache, rel)
		if x.KindOf(rel) == KindText {
			file = filepath.Join(kb, filepath.FromSlash(rel))
		}
		text, err := ReadEntry(file)
		return IndexText(text), err == nil
	}
	for rel, raw := range expectations {
		if strings.HasPrefix(rel, "_") {
			continue
		}
		var spec struct {
			Why      string   `json:"why"`
			Contains []string `json:"contains"`
			Absent   []string `json:"absent"`
			MinChars int      `json:"minChars"`
		}
		if err := json.Unmarshal(raw, &spec); err != nil {
			t.Fatal(err)
		}
		t.Run(rel, func(t *testing.T) {
			text, ok := indexed(rel)
			if !ok {
				t.Fatalf("%s has no text (%s)", rel, spec.Why)
			}
			if n := utf8.RuneCountInString(text); n < spec.MinChars {
				t.Errorf("%d characters, want at least %d (%s):\n%.400s", n, spec.MinChars, spec.Why, text)
			}
			for _, s := range spec.Contains {
				if !strings.Contains(text, s) {
					t.Errorf("lacks %q (%s):\n%.800s", s, spec.Why, text)
				}
			}
			for _, s := range spec.Absent {
				if strings.Contains(text, s) {
					t.Errorf("holds %q (%s)", s, spec.Why)
				}
			}
		})
	}

	// A file whose extension lies is reported, not fatal, and indexes no text.
	if first.Failed < 1 {
		t.Errorf("no conversion failure reported: %+v", first)
	}
	if !strings.Contains(strings.Join(logged, "\n"), "broken/truncated.docx") {
		t.Errorf("the failing file is not named in the log:\n%s", strings.Join(logged, "\n"))
	}
	if text, ok := indexed("broken/truncated.docx"); ok && strings.TrimSpace(text) != "" {
		t.Errorf("a file nothing can read has text: %.200q", text)
	}

	if x.OCR() {
		for rel, wants := range map[string][]string{
			"scans/invoice-scan.pdf": {downmarkOCRMarker, "SCANNED PAGE 9931"},
			// The header is in the content stream, so a policy that reads
			// only pages with no text would lose the scanned body.
			"scans/form-mixed.pdf": {"TYPED HEADER 6620", "SCANNED BODY 7742"},
			"images/diagram.png":   {"DIAGRAM LABEL 3308"},
		} {
			text, _ := indexed(rel)
			for _, s := range wants {
				if !strings.Contains(text, s) {
					t.Errorf("%s lacks %q:\n%.800s", rel, s, text)
				}
			}
		}
	} else {
		t.Log("tesseract not found: the scans and the image are not checked")
	}

	// A second pass, whole or of one folder as the server runs it, reuses
	// what the first wrote.
	again, err := x.Run(t.Context(), PassOptions{KBRoot: kb, CacheRoot: cache})
	if err != nil || again.Converted != 0 || again.Reused != first.Converted+first.Reused {
		t.Errorf("second pass %+v after %+v (%v)", again, first, err)
	}
	scoped := t.TempDir()
	one, err := x.Run(t.Context(), PassOptions{KBRoot: kb, CacheRoot: scoped, Subdir: "docs"})
	if err != nil || one.Converted == 0 {
		t.Fatalf("scoped pass %+v (%v)", one, err)
	}
	two, err := x.Run(t.Context(), PassOptions{KBRoot: kb, CacheRoot: scoped, Subdir: "docs"})
	if err != nil || two.Converted != 0 || two.Reused != one.Converted {
		t.Errorf("second scoped pass %+v after %+v (%v)", two, one, err)
	}
}
