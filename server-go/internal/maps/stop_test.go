package maps

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/semanticmap"
)

// A map being made as the Studio stops is cut off: the stop's wait ends
// once the build has, nothing of the build is left beside the map, the map
// in place stays as it was, and no map is asked for after.
func TestAMapBeingMadeIsCutAtTheStop(t *testing.T) {
	dir := t.TempDir()
	m := New(nil, nil, nil, nil, "", "", filepath.Join(dir, "semantic-map"), dir, nil)
	out := m.SemanticMapDir
	os.MkdirAll(out, 0o755)
	os.WriteFile(filepath.Join(out, "overview.json"), []byte(`{"available":true}`), 0o644)
	reading := make(chan struct{})
	testSource = func(emit func(semanticmap.File) error) (int, error) {
		for i := 0; ; i++ {
			v := make([]float32, semanticmap.Dims)
			v[i%7] = 1
			if err := emit(semanticmap.File{Path: fmt.Sprintf("f%d.md", i), Vec: v, Model: "m"}); err != nil {
				return i / 100, err
			}
			if i == 1000 {
				close(reading)
			}
			time.Sleep(100 * time.Microsecond)
		}
	}
	t.Cleanup(func() { testSource = nil })
	built := make(chan error, 1)
	m.mu.Lock()
	m.afterLocked(m.stateOf("kb"), 0, func() { built <- m.build(Target{ID: "kb", Key: "kb", Out: out}) })
	m.mu.Unlock()
	select {
	case <-reading:
	case <-time.After(30 * time.Second):
		t.Fatal("the build did not start")
	}
	t0 := time.Now()
	m.cut()
	m.waitCut()
	if d := time.Since(t0); d > 5*time.Second {
		t.Errorf("the stop waited %s", d)
	}
	select {
	case err := <-built:
		if err == nil {
			t.Error("the build cut off ended without an error")
		}
	default:
		t.Fatal("the stop's wait ended while the map was still being made")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "semantic-map" {
		t.Errorf("beside the map after the stop: %v", entries)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "overview.json")); string(b) != `{"available":true}` {
		t.Errorf("the map in place: %s", b)
	}
	m.Schedule("kb", 0)
	m.mu.Lock()
	n := m.pending
	m.mu.Unlock()
	if n != 0 {
		t.Errorf("a map was asked for after the stop: %d pending", n)
	}
}

// The folder of a build that did not end (its process killed) is removed
// by the next build there, once nothing in it has changed for an hour; one
// that may be another Studio's build under way is left.
func TestTheFolderOfABuildThatDidNotEndIsRemoved(t *testing.T) {
	dir := t.TempDir()
	m := New(nil, nil, nil, nil, "", "", filepath.Join(dir, "semantic-map"), dir, nil)
	old := filepath.Join(dir, "semantic-map-123")
	fresh := filepath.Join(dir, "semantic-map-456")
	for _, d := range []string{old, fresh, filepath.Join(dir, "semantic-map-keep")} {
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "means.f32"), []byte("x"), 0o644)
	}
	then := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{filepath.Join(old, "means.f32"), old} {
		os.Chtimes(p, then, then)
	}
	// A file in it written just now: a build under way, though its folder is old.
	os.Chtimes(fresh, then, then)
	m.removeScratch(m.SemanticMapDir)
	if exists(old) {
		t.Error("the old folder is left")
	}
	if !exists(fresh) || !exists(filepath.Join(dir, "semantic-map-keep")) {
		t.Error("a folder that may be in use, or not a build's, was removed")
	}
}
