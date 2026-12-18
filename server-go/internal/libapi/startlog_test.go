package libapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// The start writes each library's state line to the index log, as
// main.ts did.
func TestStartStateLines(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	env := map[string]string{"KB_ROOT": kb, "INDEX_BASE": filepath.Join(dir, "ix"), "GUFI_BIN": filepath.Join(dir, "no-gufi")}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	Register(http.NewServeMux(), a)
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	file := index.Of(a).Log.File
	want := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d library kb \(.+\): index no, words no, vectors no`)
	deadline := time.Now().Add(5 * time.Second)
	var b []byte
	for time.Now().Before(deadline) {
		if b, _ = os.ReadFile(file); want.Match(b) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	a.Wait(2 * time.Second)
	if !want.Match(b) {
		t.Fatalf("index log: %q", b)
	}
}
