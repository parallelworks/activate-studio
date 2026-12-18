package libapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The depth a library built of a folder on this computer starts at:
// Meaning on documents when none is chosen, read only or not, stored with
// it when it is added, so a later default leaves it as built.
func TestANewLibrarysDepth(t *testing.T) {
	f := newBuildFixture(t)
	stored := func() map[string]map[string]any {
		var s struct {
			Libraries map[string]map[string]any `json:"libraries"`
		}
		b, _ := os.ReadFile(filepath.Join(f.base, "indexing.json"))
		json.Unmarshal(b, &s)
		return s.Libraries
	}
	idOf := func(r map[string]any) string {
		lib, _ := r["library"].(map[string]any)
		id, _ := lib["id"].(string)
		return id
	}

	// The check reads at the depth a new library would get.
	put(t, filepath.Join(f.base, "models", "minilm384.gguf"), "")
	put(t, filepath.Join(f.dir, "kb2", "a.md"), "# a\n")
	extract := func(body map[string]any) string {
		t.Helper()
		_, r := f.call("POST", "/api/libraries/build/check", body)
		steps, _ := r["steps"].([]any)
		for _, s := range steps {
			if m := s.(map[string]any); m["name"] == "extract" {
				d, _ := m["detail"].(string)
				return d
			}
		}
		t.Fatalf("no extract step: %v", r)
		return ""
	}
	if d := extract(map[string]any{"sourceRoot": filepath.Join(f.dir, "kb2")}); !regexp.MustCompile(`so search covers what the files say, and by meaning\.$`).MatchString(d) {
		t.Errorf("the check at the new depth: %s", d)
	}
	if d := extract(map[string]any{"sourceRoot": filepath.Join(f.dir, "kb2"), "depth": "ocr"}); regexp.MustCompile(`by meaning`).MatchString(d) {
		t.Errorf("the check at Text + OCR: %s", d)
	}
	os.Remove(filepath.Join(f.base, "models", "minilm384.gguf"))

	// None chosen: Meaning on documents, stored at creation.
	src := filepath.Join(f.dir, "reports")
	put(t, filepath.Join(src, "summary.md"), "# Summary\nThe flow study.\n")
	code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "reports"), "label": "Reports", "create": true})
	id := idOf(r)
	if code != 200 || id == "" {
		t.Fatalf("build: %d %v", code, r)
	}
	if d := stored()[id]["depth"]; d != "meaning-documents" {
		t.Errorf("stored at creation: %v", d)
	}
	l := f.waitReady(id)
	if b, _ := l["build"].(map[string]any); b["state"] != "ready" || l["depth"] != "meaning-documents" || l["meaning"] != "documents" {
		t.Errorf("reports: %v %v %v", b, l["depth"], l["meaning"])
	}

	// A folder of read-only files starts there too, and is read only in the Studio.
	archive := filepath.Join(f.dir, "archive")
	for _, file := range []string{filepath.Join(archive, "old.md"), filepath.Join(archive, "year", "notes.txt")} {
		put(t, file, "# Old\n")
		os.Chmod(file, 0o444)
	}
	code, r = f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": archive, "indexRoot": filepath.Join(f.dir, "indexes", "archive"), "label": "Archive", "create": true})
	if code != 200 {
		t.Fatalf("archive: %d %v", code, r)
	}
	l = f.waitReady(idOf(r))
	if b, _ := l["build"].(map[string]any); b["state"] != "ready" || l["writable"] != false || l["depth"] != "meaning-documents" {
		t.Errorf("archive: %v %v %v", b, l["writable"], l["depth"])
	}

	// A depth chosen at creation is kept as chosen.
	codeSrc := filepath.Join(f.dir, "code")
	put(t, filepath.Join(codeSrc, "main.c"), "int main(void) { return 0; }\n")
	code, r = f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": codeSrc, "indexRoot": filepath.Join(f.dir, "indexes", "code"), "label": "Code", "depth": "text", "create": true})
	if code != 200 {
		t.Fatalf("code: %d %v", code, r)
	}
	if d := stored()[idOf(r)]["depth"]; d != "text" {
		t.Errorf("chosen at creation: %v", d)
	}
	f.waitReady(idOf(r))
}
