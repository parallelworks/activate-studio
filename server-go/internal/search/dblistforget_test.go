package search

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// A change to the index reported to the app ("dbList": a build, a sync, a
// folder indexed again) drops the list of the index's folders that search
// by meaning reads, which was kept a minute; another kind of change keeps
// it.
func TestIndexChangeDropsTheListOfIndexFolders(t *testing.T) {
	kbRoot, base := t.TempDir(), t.TempDir()
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": base, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(base, "no-gufi")}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	Of(a)
	root := filepath.Join(t.TempDir(), "kb")
	folder := func(rel string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel, "db.db"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	folder("")
	if got := listIndexDbs(root); len(got) != 1 {
		t.Fatalf("the first list: %v", got)
	}
	folder("papers")
	a.Providers.Changed(context.Background(), "context")
	if got := listIndexDbs(root); len(got) != 1 {
		t.Fatalf("a change to the chat's context dropped the list: %v", got)
	}
	a.Providers.Changed(context.Background(), "dbList", "context")
	if got := listIndexDbs(root); len(got) != 2 {
		t.Errorf("after a change to the index the list is %v", got)
	}
}
