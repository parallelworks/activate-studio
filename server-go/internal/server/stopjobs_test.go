package server

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// An idle server with every module registered, started and stopped as
// main.go does: every background job ends at the stop, so the stop does
// not wait out its limit for one. Jobs that modules start as they
// register (the update check, piko's bridge sweeper) never ended, and
// every stop took the whole 5 s, which the window then cut short.
func TestAnIdleServerEndsItsBackgroundJobsAtTheStop(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "GUFI_BIN": filepath.Join(dir, "no-gufi"),
		"STUDIO_NODE": "off", "HOST": "127.0.0.1", "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "HOME": filepath.Join(dir, "home")}
	for _, d := range []string{env["KB_ROOT"], env["INDEX_BASE"], env["STUDIO_WEB_DIST"], env["HOME"]} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	_ = NewWithApp(cfg, slog.New(slog.DiscardHandler), a, nil, nil)
	quietAtEnd(t, a)

	jobs, end := context.WithCancel(context.Background())
	defer end()
	a.Start(jobs)
	time.Sleep(500 * time.Millisecond)

	start := time.Now()
	a.Drain("SIGTERM", 20*time.Second)
	end()
	if left := a.Wait(5 * time.Second); len(left) > 0 {
		t.Fatalf("background jobs still running 5 s after the stop: %v", left)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("the stop took %v", d)
	}
}
