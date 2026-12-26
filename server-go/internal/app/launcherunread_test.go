package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A save of one launcher setting keeps the rest of studio.env as it is:
// its comments, its lines that are not KEY=value, and its order. One the
// Studio cannot read is not written over.
func TestLauncherSettingsKeepTheRestOfTheFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "studio.env")
	t.Setenv("STUDIO_CONFIG_FILE", file)
	held := "# Written by the installer\nexport PATH=/opt/bin:$PATH\n\nPORT='4080'\n  # keep\nKB_ROOT='/data'\n"
	os.WriteFile(file, []byte(held), 0o600)
	if err := SaveLauncherSetting("PORT", "4100"); err != nil {
		t.Fatal(err)
	}
	if err := SaveLauncherSetting("STUDIO_INDEX_DIR", "/ix"); err != nil {
		t.Fatal(err)
	}
	want := "# Written by the installer\nexport PATH=/opt/bin:$PATH\n\nPORT='4100'\n  # keep\nKB_ROOT='/data'\nSTUDIO_INDEX_DIR='/ix'\n"
	if b, _ := os.ReadFile(file); string(b) != want {
		t.Errorf("%q", b)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	os.Chmod(file, 0)
	err := SaveLauncherSetting("PORT", "4200")
	if err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("not refused: %v", err)
	}
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != want {
		t.Errorf("written over: %q", b)
	}
}
