package delegation

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// The record of delegations is never written over a file the Studio could
// not read; one that is not a list is set aside, and the record written.
func TestDelegationRecordsNotReadAreNotWrittenOver(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	dir := t.TempDir()
	env := map[string]string{"INDEX_BASE": dir, "STUDIO_NODE": "off", "KB_ROOT": filepath.Join(dir, "kb")}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	s := &Service{A: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)}
	file := s.file()
	os.MkdirAll(filepath.Dir(file), 0o700)
	held := `[{"session":"old","site":"local","owner":"ann","state":"done"}]`
	os.WriteFile(file, []byte(held), 0)
	if err := s.save(&Record{Session: "new", Site: "local", Owner: "ann", State: "working"}); err == nil {
		t.Error("not refused")
	}
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != held {
		t.Errorf("written over: %s", b)
	}
	if err := s.save(&Record{Session: "new", Site: "local", Owner: "ann", State: "working"}); err != nil {
		t.Fatal(err)
	}
	if s.get("old") == nil || s.get("new") == nil {
		t.Error("a record lost")
	}
	os.WriteFile(file, []byte(`[{"session":`), 0o600)
	if err := s.save(&Record{Session: "x", Site: "local", Owner: "ann"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "unread", "delegation-sessions.json.*")); len(got) != 1 {
		t.Errorf("not set aside: %v", got)
	}
}
