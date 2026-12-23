package pikoinstall

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A real program, built here as pw is built (on Apple silicon the linker
// signs it ad hoc, as pw's own release is), installs from the stand-in
// platform and runs at once, with no quarantine on it and nothing to
// click. CI runs it on both kinds of Mac; it needs the Go toolchain.
func TestInstalledProgramRuns(t *testing.T) {
	skipWindows(t)
	if testing.Short() {
		t.Skip("builds a program")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no Go toolchain")
	}
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"pw version v8.4.0\") }\n"), 0o644)
	os.WriteFile(filepath.Join(src, "go.mod"), []byte("module standpw\n\ngo 1.21\n"), 0o644)
	out := filepath.Join(t.TempDir(), "pw")
	build := exec.Command(goBin, "build", "-o", out, ".")
	build.Dir = src
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the stand-in pw: %v\n%s", err, b)
	}
	file, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	s := newStand(t, file)
	s.gzipped = true
	dir := filepath.Join(t.TempDir(), ".local", "bin")
	in, err := Install(context.Background(), s.src, s.man, dir, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{in.PW, in.Piko} {
		got, err := exec.Command(p, "--version").CombinedOutput()
		if err != nil || strings.TrimSpace(string(got)) != "pw version v8.4.0" {
			t.Errorf("%s: %q %v", p, got, err)
		}
	}
	if v := versionOf(in.PW); v != "v8.4.0" {
		t.Errorf("its version reads %q", v)
	}
	if runtime.GOOS == "darwin" {
		if b, err := exec.Command("/usr/bin/xattr", in.PW).CombinedOutput(); err != nil || strings.Contains(string(b), "com.apple.quarantine") {
			t.Errorf("pw's attributes: %q %v", b, err)
		}
		if b, err := exec.Command("/usr/bin/codesign", "-dv", in.PW).CombinedOutput(); err == nil || runtime.GOARCH == "arm64" {
			t.Logf("codesign -dv: %s", b)
		}
	}
}
