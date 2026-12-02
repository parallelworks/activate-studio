package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A library built before its depth was stored when it was added keeps what
// it had after an update: Text + OCR with no settings, else what its
// settings said. Reading them writes nothing.
func TestALibraryFromBeforeKeepsItsDepth(t *testing.T) {
	dir := t.TempDir()
	kbDir, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	os.MkdirAll(kbDir, 0o755)
	os.MkdirAll(ix, 0o755)
	os.WriteFile(filepath.Join(kbDir, "main.md"), []byte("# main\n"), 0o644)
	old := func(id string) map[string]any {
		return map[string]any{"id": id, "label": id, "indexRoot": filepath.Join(dir, "old", id, id), "sourceRoot": filepath.Join(dir, "old-src", id),
			"build": map[string]any{"indexDir": filepath.Join(dir, "old", id), "cacheRoot": filepath.Join(dir, "old", id, ".extract"), "managed": false,
				"state": "ready", "error": nil, "builtAt": "2026-01-01T00:00:00.000Z", "files": 0, "dirs": 1}}
	}
	defs, _ := json.Marshal([]any{old("plain"), old("with-meaning"), old("with-depth")})
	os.WriteFile(filepath.Join(ix, "libraries.json"), defs, 0o644)
	before := []byte(`{"libraries":{"kb":{"threads":2},"with-meaning":{"meaning":"documents"},"with-depth":{"depth":"text"}}}`)
	os.WriteFile(filepath.Join(ix, "indexing.json"), before, 0o644)

	by := librariesOf(t, studioServer(studioConfig(t, map[string]string{"KB_ROOT": kbDir, "INDEX_BASE": ix})))
	for id, want := range map[string][2]string{
		"plain":        {"ocr", "off"},
		"with-meaning": {"meaning-documents", "documents"},
		"with-depth":   {"text", "off"},
	} {
		l := by[id]
		if l == nil || l["depth"] != want[0] || l["meaning"] != want[1] {
			t.Errorf("%s: %v %v, want %v", id, l["depth"], l["meaning"], want)
		}
	}
	if by["kb"]["depth"] != "meaning-documents" {
		t.Errorf("the main folder: %v", by["kb"]["depth"])
	}
	var was, now any
	json.Unmarshal(before, &was)
	after, _ := os.ReadFile(filepath.Join(ix, "indexing.json"))
	json.Unmarshal(after, &now)
	if !reflect.DeepEqual(now, was) {
		t.Errorf("reading them wrote %s", after)
	}
}
