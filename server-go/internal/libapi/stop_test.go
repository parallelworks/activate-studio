package libapi

import (
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// The server's stop returns once the work it cut off has ended, so none of
// it writes in the index folder afterwards, and no work starts after it.
func TestStopWaitsForTheWorkItCutOff(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "kb", "main.md"), "# main\n")
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	s := New(app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil))
	var wrote atomic.Bool
	if !s.builds.goWork(func() {
		<-s.builds.ctx.Done()
		time.Sleep(100 * time.Millisecond)
		wrote.Store(true)
	}) {
		t.Fatal("no work before the stop")
	}
	s.builds.stop()
	if !wrote.Load() {
		t.Error("stop returned while the work it cut off still ran")
	}
	if s.builds.goWork(func() {}) {
		t.Error("work started after the stop")
	}
}
