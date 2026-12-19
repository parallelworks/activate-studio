package updates

// The Windows app's kit, its check and its zip unpacking. The swap itself
// (swap_windows.go) runs only on Windows: its helper is tested there
// (swap_windows_test.go), and deploy/windows/test_install.ps1 installs an
// update end to end.

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// windowsApp writes a Windows app's folder: the window's program, the
// server it starts, the version and the key a later update is verified with.
func windowsApp(t *testing.T, dir, version string, pub []byte) {
	t.Helper()
	write(t, filepath.Join(dir, windowsExe), "MZ", 0o755)
	write(t, filepath.Join(dir, "app", "bin", "studio-server.exe"), "MZ", 0o755)
	write(t, filepath.Join(dir, "app", "build-info.json"), `{"version": "`+version+`"}`, 0o644)
	write(t, filepath.Join(dir, "manifest.json"), `{"version": "`+version+`", "shell": "`+windowsExe+`"}`, 0o644)
	if pub != nil {
		write(t, filepath.Join(dir, "update-signing.pub"), string(pub), 0o644)
	}
}

// windowsFixture is one Windows install: the app where the per-user install
// puts it, its data folder, and the updater the server runs there.
func windowsFixture(t *testing.T, version string) (*Updater, string) {
	t.Helper()
	root := t.TempDir()
	app := filepath.Join(root, "Programs", windowsTop)
	windowsApp(t, app, version, newKeys(t).pub)
	index := filepath.Join(root, "data", "index")
	os.MkdirAll(index, 0o755)
	env := map[string]string{"STUDIO_PAYLOAD_ROOT": app, "STUDIO_DATA_DIR": filepath.Join(root, "data")}
	store := settings.Open(index, filepath.Join(root, "kb"), false, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	u := New(Options{
		ProjectRoot: filepath.Join(app, "app"), IndexBase: index,
		Getenv: func(k string) string { return env[k] }, Settings: store, GOOS: "windows", GOARCH: "amd64",
		Restart:       func(int) bool { return true },
		Version:       func() (string, *string) { return version, nil },
		SystemVersion: func() string { return "10.0.26100" },
		Timings:       Timings{FirstCheck: time.Hour, Interval: time.Hour, Soon: time.Hour, Poll: time.Hour, Idle: time.Hour, IdlePoll: time.Hour, Healthy: time.Hour},
	})
	t.Cleanup(u.wait)
	return u, app
}

func TestWindowsKit(t *testing.T) {
	u, _ := windowsFixture(t, "v1.140")
	if u.Mode() != "app" {
		t.Fatalf("mode %s", u.Mode())
	}
	k := u.kit()
	if k == nil || k.flavor != "windows" || k.top != windowsTop || k.asset != "activate-studio-windows-x64.zip" ||
		k.manifest != "activate-studio-windows-x64.manifest.json" ||
		k.signature != "activate-studio-windows-x64.manifest.json.sig" {
		t.Fatalf("kit %+v", k)
	}
	u.o.GOARCH = "arm64"
	if a := u.WindowsAsset(); a != "activate-studio-windows-arm64.zip" {
		t.Fatalf("arm64 asset %s", a)
	}
	if m := u.windowsKit().manifest; m != "activate-studio-windows-arm64.manifest.json" {
		t.Fatalf("arm64 manifest %s", m)
	}
}

func TestWindowsCheck(t *testing.T) {
	u, app := windowsFixture(t, "v1.140")
	if err := u.checkWindows(app, "v1.140"); err != nil {
		t.Fatalf("the app it runs from was refused: %v", err)
	}
	if err := u.checkWindows(app, "v1.141"); err == nil {
		t.Fatal("a tree of another version was accepted")
	}
	pub := newKeys(t).pub
	for _, f := range []string{windowsExe, filepath.Join("app", "bin", "studio-server.exe"), "update-signing.pub", "manifest.json"} {
		dir := t.TempDir()
		windowsApp(t, dir, "v1.141", pub)
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
		if err := u.checkWindows(dir, "v1.141"); err == nil || !strings.Contains(err.Error(), f) {
			t.Fatalf("accepted without %s: %v", f, err)
		}
	}
}

// zipOf writes a zip of the entries, with their names as given.
func zipOf(t *testing.T, entries [][2]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWindowsUnpack(t *testing.T) {
	u, _ := windowsFixture(t, "v1.140")
	good := zipOf(t, [][2]string{
		{windowsTop + "/", ""},
		{windowsTop + "/" + windowsExe, "MZ"},
		{windowsTop + "/app/bin/studio-server.exe", "MZ"},
		{windowsTop + "/app/build-info.json", `{"version": "v1.141"}`},
		{windowsTop + "/manifest.json", `{"version": "v1.141", "shell": "` + windowsExe + `"}`},
		{windowsTop + "/update-signing.pub", "PUB"},
	})
	next, err := u.unpackZip(good)
	if err != nil {
		t.Fatal(err)
	}
	if next != u.beside("new") {
		t.Fatalf("unpacked to %s, not %s", next, u.beside("new"))
	}
	if !isFile(filepath.Join(next, "app", "bin", "studio-server.exe")) {
		t.Fatal("the server is not in the unpacked app")
	}
	if _, err := os.Stat(filepath.Join(next, windowsTop)); err == nil {
		t.Fatal("the archive's top folder was kept")
	}
	// Every entry has to be under the app's folder, and a link is not a file
	// the updater writes.
	for name, entries := range map[string][][2]string{
		"above the folder":   {{"../evil", "x"}},
		"another folder":     {{"elsewhere/x", "x"}},
		"a backslash":        {{windowsTop + `\app\x`, "x"}},
		"an absolute path":   {{"/etc/x", "x"}},
		"a parent in a path": {{windowsTop + "/app/../../x", "x"}},
	} {
		if _, err := u.unpackZip(zipOf(t, entries)); err == nil {
			t.Fatalf("accepted an entry %s", name)
		}
	}
	link := filepath.Join(t.TempDir(), "link.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: windowsTop + "/link", Method: zip.Store}
	h.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("app/bin/studio-server.exe"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := u.unpackZip(link); err == nil {
		t.Fatal("accepted a link")
	}
}
