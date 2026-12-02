package remote

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// A host like an older macOS, where uname says Darwin and base64 decodes
// with -D only: the loop decodes with -D and starts a GUFI tool under a
// prefix with the prefix's lib folder on DYLD_FALLBACK_LIBRARY_PATH.
func TestAMacHostStartsGufiToolsWithTheirLibraryPath(t *testing.T) {
	dir := t.TempDir()
	macBin := filepath.Join(dir, "mac-bin")
	envLog := filepath.Join(dir, "env.log")
	realBase64, err := exec.LookPath("base64")
	if err != nil {
		t.Skip("no base64")
	}
	realEnv, err := exec.LookPath("env")
	if err != nil {
		t.Skip("no env")
	}
	exe := func(f, body string) {
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe(filepath.Join(macBin, "uname"), "#!/bin/sh\necho Darwin\n")
	exe(filepath.Join(macBin, "base64"), `#!/bin/sh
case "$1" in
  -d) echo "base64: invalid option -- d" >&2; exit 64 ;;
  -D) exec `+realBase64+` -d ;;
  *) exec `+realBase64+` "$@" ;;
esac
`)
	exe(filepath.Join(macBin, "env"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+envLog+"'\nexec "+realEnv+" \"$@\"\n")
	// macOS drops DYLD_ variables on the way into /bin/sh, so the tool says
	// only what it was given; the env log shows the library path.
	tool := filepath.Join(dir, "gufi", "bin", "gufi_query")
	exe(tool, "#!/bin/sh\nprintf '%s|' \"$@\"\n")

	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		c := exec.Command("bash", "-c", command)
		c.Env = append(os.Environ(), "PATH="+macBin+":"+os.Getenv("PATH"))
		return c
	}})
	t.Cleanup(p.Shutdown)
	site, err := SSHSite("me@mac-box", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r, err := p.Run(ctx, site, "", []string{tool, "-E", "SELECT 1;"}, 10*time.Second)
	if err != nil || r.Code != 0 || r.Stdout != "-E|SELECT 1;|" {
		t.Fatalf("the tool: %+v %v", r, err)
	}
	lib := filepath.Join(dir, "gufi", "lib")
	logged, _ := os.ReadFile(envLog)
	if got, want := strings.TrimSpace(string(logged)), "DYLD_FALLBACK_LIBRARY_PATH="+lib+":/usr/local/lib:/usr/lib "+tool+" -E SELECT 1;"; got != want {
		t.Errorf("env was given\n%s\nwant\n%s", got, want)
	}

	// Other commands run as they are.
	plain, err := p.Run(ctx, site, "", []string{"printf", "x"}, 10*time.Second)
	if err != nil || plain.Stdout != "x" {
		t.Fatalf("printf: %+v %v", plain, err)
	}
	if logged, _ := os.ReadFile(envLog); strings.Count(string(logged), "\n") != 1 {
		t.Errorf("env ran for printf: %s", logged)
	}
}

// A session that cannot start fails its requests with what ssh said, the
// host named once.
func TestASessionThatCannotStartSaysWhatSSHSaid(t *testing.T) {
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		// It lives long enough for the request to be queued on it, as ssh does
		// while it connects.
		return exec.Command("sh", "-c", `sleep 0.2; echo "me@nokey: Permission denied (publickey,password)." >&2; exit 255`)
	}})
	t.Cleanup(p.Shutdown)
	_, err := p.Run(context.Background(), SSHScheme+"me@nokey", "", []string{"true"}, 10*time.Second)
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 502 || ae.Message != "me@nokey: Permission denied (publickey,password)." {
		t.Fatalf("got %v", err)
	}
}
