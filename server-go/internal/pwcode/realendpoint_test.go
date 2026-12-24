package pwcode_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/tryagain"
)

// TestRealEndpointDaemon starts the endpoint daemon with a real pw: the one
// PIKO_REAL_PW names, or this computer's from the platform PIKO_REAL_PLATFORM
// names, checked against its signed manifest. It is used though pw's process
// title leaves its environment unreadable on Linux; a second Studio process,
// which did not start it, stops it and starts it again. Its home, folders
// and sign-in folder are the test's own, with no sign-in in them: on Linux,
// run it in a network of its own.
func TestRealEndpointDaemon(t *testing.T) {
	pw := os.Getenv("PIKO_REAL_PW")
	if host := os.Getenv("PIKO_REAL_PLATFORM"); pw == "" && host != "" {
		pw = installReal(t, host)
	}
	if pw == "" {
		t.Skip("neither PIKO_REAL_PW nor PIKO_REAL_PLATFORM is set")
	}
	out, _ := exec.Command(pw, "--version").CombinedOutput()
	t.Logf("pw: %s", strings.TrimSpace(string(out)))
	// Short paths: the daemon's socket must fit in 104 bytes.
	base, err := os.MkdirTemp("/tmp", "pe")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "h")
	os.MkdirAll(home, 0o700)
	t.Cleanup(func() {
		filepath.Walk(base, func(p string, fi os.FileInfo, err error) error {
			if err == nil && fi.IsDir() {
				os.Chmod(p, 0o700)
			}
			return nil
		})
		os.RemoveAll(base)
	})
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "PW_CLI": pw, "HOME": home, "PATH": "/usr/bin:/bin", "LANG": "C.UTF-8"}
	studio := func() *pwcode.Service {
		return pwcode.New(platform.New(platform.Options{IndexBase: filepath.Join(base, "ix"), Home: home,
			LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	first := studio()
	if !first.EndpointsOn() {
		t.Skip("no endpoint daemon on this system")
	}
	st, err := first.EnsureEndpoint(ctx)
	if err != nil {
		t.Fatalf("the daemon this Studio started: %v", err)
	}
	pid := int(jsonNum(st, "pid"))
	t.Cleanup(func() {
		if s := first.Status(context.Background(), first.Endpoint()); s != nil {
			first.Endpoint().Call(context.Background(), http.MethodPost, "/v1/shutdown", nil, 10*time.Second)
		}
	})
	seen := environOf(pid)
	t.Logf("started: pid %d, its environment as the check reads it: %s", pid, seen)
	if _, err := first.EnsureEndpoint(ctx); err != nil {
		t.Fatalf("asked again: %v", err)
	}
	// The Studio started again, its proof kept: the same daemon, used as
	// it is.
	again := studio()
	st2, err := again.EnsureEndpoint(ctx)
	if err != nil {
		t.Fatalf("started again: %v", err)
	}
	if pid2 := int(jsonNum(st2, "pid")); pid2 != pid {
		t.Fatalf("started again, its proof kept: pid %d, now pid %d", pid, pid2)
	}
	t.Logf("started again, its proof kept: pid %d kept", pid)
	// Another Studio process, which did not start it and keeps no proof of
	// it: stopped, started again, used.
	if err := os.Remove(filepath.Join(base, "ix", "piko", "endpoint-started.json")); err != nil && strings.HasPrefix(seen, "unread") {
		t.Fatalf("no proof was kept: %v", err)
	}
	second := studio()
	st3, err := second.EnsureEndpoint(ctx)
	if err != nil {
		t.Fatalf("found running: %v", err)
	}
	pid3 := int(jsonNum(st3, "pid"))
	t.Logf("found running, no proof kept: pid %d, now pid %d, its environment: %s", pid, pid3, environOf(pid3))
	// Where its environment can be read, the check decides and it is used
	// as it is; where it cannot, it is not the one found.
	if strings.HasPrefix(seen, "unread") && pid3 == pid {
		t.Fatalf("a daemon it did not start, whose environment cannot be read, was used: pid %d", pid)
	}
	t.Cleanup(func() {
		second.Endpoint().Call(context.Background(), http.MethodPost, "/v1/shutdown", nil, 10*time.Second)
	})
}

func jsonNum(o *jsonv.Object, k string) float64 {
	n, _ := jsonv.Num(jsonv.Path(o, k))
	return n
}

// environOf says whether HOME can be read in pid's environment as the
// check reads it: /proc on Linux, ps -E on macOS.
func environOf(pid int) string {
	var out []byte
	var err error
	switch runtime.GOOS {
	case "linux":
		out, err = os.ReadFile(filepath.Join("/proc", itoa(pid), "environ"))
		out = []byte(strings.ReplaceAll(string(out), "\x00", "\n"))
	case "darwin":
		out, err = exec.Command("ps", "-Eww", "-o", "command=", "-p", itoa(pid)).Output()
		out = []byte(strings.ReplaceAll(string(out), " ", "\n"))
	default:
		return "not read here"
	}
	if err != nil {
		return "unread: " + err.Error()
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "HOME=") {
			return "readable (HOME is there)"
		}
	}
	return "unread (no HOME in it)"
}

func itoa(n int) string { return strconv.Itoa(n) }

// installReal puts this computer's pw from host in a folder of the test's,
// checked against the platform's signed manifest as the Studio does.
func installReal(t *testing.T, host string) string {
	t.Helper()
	src, err := pikoinstall.PlatformSource(host)
	if err != nil {
		t.Fatal(err)
	}
	// Each read tried again where the platform fails for a moment
	// (internal/tryagain).
	m := tryagain.Read(t, "the manifest", func() (*pikoinstall.Manifest, error) { return src.Manifest(context.Background()) })
	in := tryagain.Read(t, "the install", func() (*pikoinstall.Installed, error) {
		return pikoinstall.Install(context.Background(), src, m, t.TempDir(), func(pikoinstall.Progress) {})
	})
	return in.PW
}
