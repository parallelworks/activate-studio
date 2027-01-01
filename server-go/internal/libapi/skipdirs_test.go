package libapi

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A Service with no GUFI, for what needs none.
func newSkipFixture(t *testing.T) *buildFixture {
	t.Helper()
	dir := t.TempDir()
	f := &buildFixture{t: t, dir: dir, kb: filepath.Join(dir, "kb"), base: filepath.Join(dir, "ix")}
	put(t, filepath.Join(f.kb, "main.md"), "# main\n")
	t.Setenv("HOME", dir)
	env := map[string]string{"KB_ROOT": f.kb, "INDEX_BASE": f.base, "GUFI_BIN": filepath.Join(dir, "no-gufi"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	f.a = app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	f.s = New(f.a)
	t.Cleanup(func() { f.s.builds.stop() })
	return f
}

// A library's list is made once, from the main folder's, and the folder
// scan before its build and its syncs reads it; preparing a build or a
// sync never writes it again.
func TestLibrarySkipListIsMadeOnce(t *testing.T) {
	f := newSkipFixture(t)
	src := filepath.Join(f.dir, "project")
	for _, d := range []string{"notes", "build", "data", "node_modules"} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(f.base, "skip-dirs.txt"), "data\n")
	if got := f.s.builds.scan("project", src).Order; !slices.Equal(got, []string{"", "build", "node_modules", "notes"}) {
		t.Errorf("first scan %v", got)
	}
	own := filepath.Join(f.s.Reg.BuiltLibraryDir("project"), "skip-dirs.txt")
	if b, err := os.ReadFile(own); err != nil || string(b) != "data\n" {
		t.Fatalf("the library's list %q %v, want the main folder's", b, err)
	}

	// Both lists edited after: the library keeps its own.
	put(t, filepath.Join(f.base, "skip-dirs.txt"), "build\n")
	put(t, own, "node_modules\n")
	d := &libraries.Def{ID: "project", SourceRoot: &src, IndexRoot: filepath.Join(f.dir, "idx", "project"),
		Build: &libraries.LocalBuild{IndexDir: filepath.Join(f.dir, "idx"), CacheRoot: filepath.Join(f.dir, "extract")}}
	f.s.builds.work(d, 0, index.Settings{})
	if got := f.s.builds.scan("project", src).Order; !slices.Equal(got, []string{"", "build", "data", "notes"}) {
		t.Errorf("scan after the edits %v", got)
	}
	if b, _ := os.ReadFile(own); string(b) != "node_modules\n" {
		t.Errorf("the library's list was written: %q", b)
	}
}

// A library's skip file is the one list its build, its folder scan, its
// text and its syncs pass over: it starts as the main folder's, and edits
// to it stay.
func TestLibrarySkipFileIsKeptAndFollowed(t *testing.T) {
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "project")
	put(t, filepath.Join(src, "notes", "plan.md"), "# Plan\nThe gearbox redesign.\n")
	put(t, filepath.Join(src, "build", "report.md"), "# Report\nThe flywheel bench results.\n")
	put(t, filepath.Join(src, "data", "raw.md"), "# Raw\nThe sprocket readings.\n")
	// The main folder's list, edited: build/ is indexed, data/ is not.
	mainList := filepath.Join(f.base, "skip-dirs.txt")
	put(t, mainList, ".git\ndata\n")

	code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "label": "Project", "id": "project", "depth": "text"})
	if code != 200 {
		t.Fatalf("build: %d %v", code, r)
	}
	f.waitReady("project")
	own := filepath.Join(f.s.Reg.BuiltLibraryDir("project"), "skip-dirs.txt")
	if b, err := os.ReadFile(own); err != nil || string(b) != ".git\ndata\n" {
		t.Errorf("a new library's list: %q %v, want the main folder's", b, err)
	}
	if got := f.hits("flywheel", "project"); !slices.Equal(got, []string{"build/report.md"}) {
		t.Errorf("flywheel, in build/ which the list leaves in: %v", got)
	}
	if got := f.hits("sprocket", "project"); len(got) != 0 {
		t.Errorf("sprocket, in data/ which the list leaves out: %v", got)
	}
	if _, err := os.Stat(filepath.Join(f.s.Reg.AddedDef("project").IndexRoot, "data")); err == nil {
		t.Error("data/ is in the index")
	}

	// The library's own list, edited: now data/ is indexed and build/ is not.
	put(t, own, "build\n")
	if code, _ := f.call("POST", "/api/libraries/project/rebuild", nil); code != 200 {
		t.Fatalf("rebuild: %d", code)
	}
	f.waitReady("project")
	if b, _ := os.ReadFile(own); string(b) != "build\n" {
		t.Errorf("the rebuild wrote over the library's list: %q", b)
	}
	if b, _ := os.ReadFile(mainList); string(b) != ".git\ndata\n" {
		t.Errorf("the main folder's list changed: %q", b)
	}
	if got := f.hits("sprocket", "project"); !slices.Equal(got, []string{"data/raw.md"}) {
		t.Errorf("sprocket after the edit: %v", got)
	}
	if got := f.hits("flywheel", "project"); len(got) != 0 {
		t.Errorf("flywheel after the edit: %v", got)
	}

	// A sync passes over the same folders: a change in build/ is not
	// indexed, one in data/ is.
	later := time.Now().Add(5 * time.Second)
	put(t, filepath.Join(src, "build", "more.md"), "The camshaft log.\n")
	os.Chtimes(filepath.Join(src, "build"), later, later)
	put(t, filepath.Join(src, "data", "more.md"), "The crankpin log.\n")
	os.Chtimes(filepath.Join(src, "data"), later, later)
	changed, err := f.s.builds.sync("project")
	if err != nil || slices.ContainsFunc(changed, func(c string) bool { return strings.HasPrefix(c, "build") }) || !slices.Contains(changed, "data") {
		t.Errorf("sync: %v %v", changed, err)
	}
	if got := f.hits("camshaft", "project"); len(got) != 0 {
		t.Errorf("camshaft, in build/: %v", got)
	}
	if got := f.hits("crankpin", "project"); !slices.Equal(got, []string{"data/more.md"}) {
		t.Errorf("crankpin, in data/: %v", got)
	}
	if b, _ := os.ReadFile(own); string(b) != "build\n" {
		t.Errorf("the sync wrote over the library's list: %q", b)
	}

	// The next sync follows an edit: emptied, the list leaves nothing out,
	// and build/ is indexed.
	put(t, own, "")
	changed, err = f.s.builds.sync("project")
	if err != nil || !slices.Contains(changed, "build") {
		t.Errorf("sync after emptying the list: %v %v", changed, err)
	}
	if got := f.hits("camshaft", "project"); !slices.Equal(got, []string{"build/more.md"}) {
		t.Errorf("camshaft once nothing is left out: %v", got)
	}
	// A folder newly listed leaves the index.
	put(t, own, "data\n")
	changed, err = f.s.builds.sync("project")
	if err != nil || !slices.Contains(changed, "data (removed)") {
		t.Errorf("sync after listing data: %v %v", changed, err)
	}
	if got := f.hits("crankpin", "project"); len(got) != 0 {
		t.Errorf("crankpin once data/ is listed: %v", got)
	}
	if got := f.hits("flywheel", "project"); !slices.Equal(got, []string{"build/report.md"}) {
		t.Errorf("flywheel once data/ is listed: %v", got)
	}
}
