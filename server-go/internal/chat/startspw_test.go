package chat

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
)

// startsPW puts a pw in dir that writes the arguments of each run as a
// line to dir/starts and exits with exit, and gives it as PW_CLI takes it.
// On Windows, where the tests' shell script cannot run, it is a small
// program built once for the test binary, handed over with forward
// slashes so it reads as a path (platform.FindCLI); a machine with no Go
// to build it skips the test, saying so. STANDIN_PW_BUILT set in the
// environment uses the built program on other systems too, to check it
// where Windows is not at hand.
func startsPW(t *testing.T, dir string, exit int) string {
	t.Helper()
	if runtime.GOOS != "windows" && os.Getenv("STANDIN_PW_BUILT") == "" {
		cli := filepath.Join(dir, "pw")
		script := "#!/bin/sh\necho \"$*\" >> " + filepath.Join(dir, "starts") + "\nexit " + strconv.Itoa(exit) + "\n"
		if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return cli
	}
	built := buildStandInPW(t)
	b, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	name := "pw"
	if runtime.GOOS == "windows" {
		name = "pw.exe"
	}
	cli := filepath.Join(dir, name)
	if err := os.WriteFile(cli, b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "exit"), []byte(strconv.Itoa(exit)), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(cli)
}

var standInBuild struct {
	once sync.Once
	dir  string
	path string
	err  string
}

// removeStartsPW removes the built stand-in once the package's tests end.
func removeStartsPW() {
	if standInBuild.dir != "" {
		os.RemoveAll(standInBuild.dir)
	}
}

// standInSource is the built stand-in: it writes its arguments beside
// itself (starts) and exits with the code written there (exit).
const standInSource = `package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	dir := filepath.Dir(exe)
	f, err := os.OpenFile(filepath.Join(dir, "starts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
		f.Close()
	}
	b, _ := os.ReadFile(filepath.Join(dir, "exit"))
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	os.Exit(n)
}
`

func buildStandInPW(t *testing.T) string {
	t.Helper()
	standInBuild.once.Do(func() {
		dir, err := os.MkdirTemp("", "pwstand")
		if err != nil {
			standInBuild.err = err.Error()
			return
		}
		standInBuild.dir = dir
		src := filepath.Join(dir, "main.go")
		if err := os.WriteFile(src, []byte(standInSource), 0o644); err != nil {
			standInBuild.err = err.Error()
			return
		}
		out := filepath.Join(dir, "pw.bin")
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", out, src)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GO111MODULE=on", "CGO_ENABLED=0", "GOTOOLCHAIN=local")
		if b, err := cmd.CombinedOutput(); err != nil {
			standInBuild.err = err.Error() + ": " + string(b)
			return
		}
		standInBuild.path = out
	})
	if standInBuild.path == "" {
		t.Skip("no stand-in pw could be built for this system (" + standInBuild.err + "), and the tests' shell script does not run here")
	}
	return standInBuild.path
}
