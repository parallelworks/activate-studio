//go:build !windows

package chat

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// loginShells is each login shell an account may have that is installed
// here, by name and path. One that is missing is skipped, or fails the test
// when STUDIO_TEST_SHELLS=all (CI's go job installs them).
func loginShells(t *testing.T) [][2]string {
	t.Helper()
	var out [][2]string
	for _, name := range []string{"sh", "bash", "dash", "zsh", "csh", "tcsh"} {
		p, err := exec.LookPath(name)
		if err != nil {
			if os.Getenv("STUDIO_TEST_SHELLS") == "all" {
				t.Fatalf("%s is not installed, and STUDIO_TEST_SHELLS=all", name)
			}
			t.Logf("%s is not installed here", name)
			continue
		}
		out = append(out, [2]string{name, p})
	}
	return out
}

// "Set up for me" reaches the machine as the Studio does, through a session
// that the account's login shell starts, and every step runs whichever
// login shell that is: the look, the entry pw code is given, and the try
// through the shim.
func TestSetUpForMeThroughEachLoginShell(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash for the session loop")
	}
	for _, sh := range loginShells(t) {
		login := sh[1]
		t.Run(sh[0], func(t *testing.T) {
			m, _, id := setupStudio(t)
			dir := t.TempDir()
			bin, home := filepath.Join(dir, "bin"), filepath.Join(dir, "home")
			os.MkdirAll(bin, 0o755)
			os.MkdirAll(home, 0o755)
			added := filepath.Join(dir, "added")
			pw := "#!/bin/sh\ncase \"$1 $2\" in\n" +
				"'auth whoami') echo bob ;;\n" +
				"'auth token') echo tok-123 ;;\n" +
				"'code mcp') case \"$3\" in get) exit 1 ;; add) printf '%s\\000' \"$@\" >" + added + "; echo Added ;; esac ;;\n" +
				"esac\n"
			// The Studio's answer to tools/list, as curl writes it.
			curl := "#!/bin/sh\no=\nwhile [ $# -gt 0 ]; do [ \"$1\" = -o ] && o=$2; shift; done\n" +
				"printf '%s' '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"tools\":[{\"name\":\"a\"},{\"name\":\"b\"}]}}' >\"$o\"\nprintf 200\n"
			os.WriteFile(filepath.Join(bin, "pw"), []byte(pw), 0o755)
			os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0o755)
			pool := remote.New(remote.Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
				cmd := exec.Command(login, "-c", command)
				cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + home, "SHELL=" + login}
				return cmd
			}})
			defer pool.Close()
			m.bridgeRunFn = pool.Run
			code, out := setupAs(t, m, bobProxy, `{"conversationId":"`+id+`"}`)
			if code != 200 || out["done"] != true || out["tools"] != float64(2) {
				t.Fatalf("%d %v", code, out)
			}
			b, _ := os.ReadFile(added)
			args := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
			// The session loop drops an argument's trailing newlines.
			if len(args) != 14 || args[10] != strings.TrimRight(bridgeShim, "\n") || args[11] != bridgeShimName || args[12] != "https://platform.example/me/session/ada/studio/api/mcp" || args[13] != filepath.Join(bin, "pw") {
				t.Fatalf("pw code was given %q", args)
			}
		})
	}
}
