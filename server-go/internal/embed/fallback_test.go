package embed

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Where the ONNX backend cannot run and its fallback, sqlite-lembed, is not
// in gufi_sqlite3 (GUFI's lean build), no passage gets a vector: the pass
// asks gufi_sqlite3 once, not once a passage, counts none as embedded,
// and says why.
func TestAPassThatCanEmbedNothingSaysWhy(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	dir := t.TempDir()
	model := filepath.Join(dir, "minilm384.gguf")
	if err := os.WriteFile(model, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	asked := filepath.Join(dir, "asked")
	lean := filepath.Join(dir, "gufi_sqlite3")
	script := "#!/bin/sh\nin=$(cat)\ncase \"$in\" in\n*lembed*) echo lembed >> '" + asked + "'; echo 'Error: SQL error: no such table: temp.lembed_models' >&2; exit 1;;\nesac\nprintf '%s\\n' \"$in\" | exec '" + sqlite3 + "' \"$@\"\n"
	if err := os.WriteFile(lean, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	root := folder(t, shelf)
	var out, errs strings.Builder
	res, err := Pass(t.Context(), PassOptions{Index: root, NoRecurse: true, Model: model, GufiSqlite3: lean,
		Cache: filepath.Join(dir, "cache.db"), Scratch: t.TempDir(), Out: &out, Err: &errs, Jobs: 2, MaxChunks: 4})
	if err != nil {
		t.Fatal(err)
	}
	n := len(hashes(shelf))
	if res.Pending != n || res.Embedded != 0 || res.Errors != 1 {
		t.Fatalf("%+v\n%s%s", res, out.String(), errs.String())
	}
	for _, want := range []string{"the ONNX backend cannot run (no ONNX model in", "neither can its fallback: this gufi_sqlite3 has no sqlite-lembed"} {
		if !strings.Contains(res.First, want) || !strings.Contains(errs.String(), "embed error: ") {
			t.Errorf("the error does not say %q: %q\n%s", want, res.First, errs.String())
		}
	}
	for _, want := range []string{"embedded: 0 new chunks", "not embedded: " + strconv.Itoa(n) + " chunks: the ONNX backend cannot run"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the pass did not print %q:\n%s", want, out.String())
		}
	}
	if b, _ := os.ReadFile(asked); strings.Count(string(b), "lembed") != 1 {
		t.Errorf("sqlite-lembed was asked for %d times, want once", strings.Count(string(b), "lembed"))
	}
}
