package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSaveLauncherSettingWhileOpen: a setting saved while another reader
// has the settings file open (the shell, a server starting, an antivirus)
// is written once the reader lets go, not refused. The port change in the
// install check's self test failed this way, 1.3 s after a relaunch.
func TestSaveLauncherSettingWhileOpen(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "studio.env")
	if err := os.WriteFile(file, []byte("PORT='4180'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUDIO_CONFIG_FILE", file)

	// The premise: a plain rename over a file open for reading is refused.
	held, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	tmp := file + ".probe"
	if err := os.WriteFile(tmp, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, file); err == nil {
		held.Close()
		t.Skip("this Windows replaces a file open for reading; nothing to wait for")
	}
	os.Remove(tmp)

	go func() {
		time.Sleep(150 * time.Millisecond)
		held.Close()
	}()
	if err := SaveLauncherSetting("PORT", "4181"); err != nil {
		t.Fatalf("saving while the file was open for 150 ms: %v", err)
	}
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "PORT='4181'") {
		t.Fatalf("settings after the save: %q, %v", b, err)
	}
}
