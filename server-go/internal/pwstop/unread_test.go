package pwstop

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Only an access.json that is not there means not stopped: one that
// cannot be read, or is not JSON, may say stop, so the computer's ACTIVATE
// sign-in is not read.
func TestAnAccessChoiceNotReadCountsAsStopped(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "access.json")
	os.WriteFile(file, []byte(`{"stopped":`), 0o600)
	if !In(dir) {
		t.Error("not JSON: not stopped")
	}
	os.WriteFile(file, []byte(`{"stopped":false}`), 0o600)
	if In(dir) {
		t.Error("stopped:false read as stopped")
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	os.WriteFile(file, []byte(`{"stopped":true}`), 0o600)
	os.Chmod(file, 0)
	defer os.Chmod(file, 0o600)
	if !In(dir) {
		t.Error("cannot be read: not stopped")
	}
}
