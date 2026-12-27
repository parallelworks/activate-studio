//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// -r ID, --resume ID and --resume=ID name the chat, -r alone piko's list;
// the rest goes to piko in its order.
func TestPikoArgs(t *testing.T) {
	for _, c := range []struct {
		args []string
		id   string
		rest []string
	}{
		{nil, "", nil},
		{[]string{"-r", "abc"}, "abc", nil},
		{[]string{"--model", "m", "--resume", "abc", "-p", "hi"}, "abc", []string{"--model", "m", "-p", "hi"}},
		{[]string{"--resume=abc", "x"}, "abc", []string{"x"}},
		{[]string{"-r"}, "pick", nil},
		{[]string{"-r", "--model", "m"}, "pick", []string{"--model", "m"}},
		{[]string{"-r", "latest"}, "latest", nil},
	} {
		id, rest := pikoArgs(c.args)
		if id != c.id || !slices.Equal(rest, c.rest) {
			t.Errorf("%q: %q %q", c.args, id, rest)
		}
	}
}

// Only the account that owns the data of a Studio of one, opened once,
// opens its chats; each refusal says why in one line.
func TestPikoWhose(t *testing.T) {
	base := filepath.Join(t.TempDir(), "index")
	cfg := config.Config{IndexBase: base}
	me := os.Geteuid()
	says := func(off string, euid int, want string) {
		t.Helper()
		got := pikoWhose(cfg, off, euid)
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) || strings.Contains(got, "\n") {
			t.Errorf("%q as %d: %q, want %q", off, euid, got, want)
		}
	}
	says("", me, "not been opened")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	says("", me, "not been opened")
	os.WriteFile(filepath.Join(base, state.MarkerName), []byte("{}"), 0o600)
	says("", me, "")
	says(platform.PikoOffAdministrator, me, "")
	says(platform.PikoOffSignIn, me, platform.PikoOffSignIn)
	says(platform.PikoOffRoot, me, platform.PikoOffRoot)
	says(platform.PikoOffSystem, me, platform.PikoOffSystem)
	says(platform.PikoOffContainer, me, platform.PikoOffContainer)
	says("", me+1, "another account's")
	if es, _ := os.ReadDir(base); len(es) != 1 {
		t.Errorf("it wrote into the data: %v", es)
	}
}

// A value with newlines survives the terminal's environment as it is read.
func TestReadTerminalEnv(t *testing.T) {
	got, err := readTerminalEnv(strings.NewReader("A=1\x00TWO=first\nsecond\x00EMPTY=\x00=bad\x00noequals\x00"))
	if err != nil || !slices.Equal(got, []string{"A=1", "TWO=first\nsecond", "EMPTY="}) {
		t.Errorf("%q %v", got, err)
	}
}

// The line on how to open the chat again names the launcher, and is not
// given for a chat that a plain pw reaches.
func TestPikoAgain(t *testing.T) {
	mac := "/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio"
	for _, c := range []struct{ daemon, id, command, want string }{
		{"endpoint", "s1", "activate-studio", "To open this chat again: activate-studio piko -r s1"},
		{"own", "", "activate-studio", "To open these chats again: activate-studio piko"},
		{"endpoint", "pick", mac, "To open these chats again: '" + mac + "' piko"},
		{"account", "s1", "activate-studio", ""},
	} {
		if got := pikoAgain(pwcode.Terminal{Daemon: c.daemon}, c.id, c.command); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

// TestHelperPikoEnv stands in for the server binary in
// TestPikoGetsTheTerminalsEnvironment: it reads the terminal's environment
// as the piko subcommand does and writes it, then its own.
func TestHelperPikoEnv(t *testing.T) {
	out := os.Getenv("PIKO_HELPER_OUT")
	if out == "" {
		t.Skip("run by TestPikoGetsTheTerminalsEnvironment")
	}
	env, _, err := pikoFromLauncher()
	if err != nil {
		os.WriteFile(out, []byte("error: "+err.Error()), 0o600)
		os.Exit(0)
	}
	os.WriteFile(out, []byte(strings.Join(env, "\x00")+"\x01"+strings.Join(os.Environ(), "\x00")), 0o600)
	os.Exit(0)
}

// Through each payload's studio-run.sh --piko (Linux, macOS), the piko
// subcommand gets the terminal's environment as it was, a value with a
// newline included, an exported function whose body has newlines too, and
// without what the launcher and the run script add; its own environment,
// which the Studio's code reads, is the server's, with studio.env's
// settings. Where env has no -0 (older macOS), the variables still come
// through. STUDIO_BASH runs the scripts with another bash (macOS's is 3.2).
func TestPikoGetsTheTerminalsEnvironment(t *testing.T) {
	bash := os.Getenv("STUDIO_BASH")
	if bash == "" {
		bash = "/bin/bash"
	}
	for _, c := range []struct{ name, script, res string }{
		{"linux", "../../../deploy/linux/studio-run.sh", "activate-studio"},
		{"linux-no-env-0", "../../../deploy/linux/studio-run.sh", "activate-studio"},
		{"macos", "../../../deploy/mac/studio-run.sh", "ACTIVATE Studio.app/Contents/Resources"},
		{"macos-no-env-0", "../../../deploy/mac/studio-run.sh", "ACTIVATE Studio.app/Contents/Resources"},
	} {
		t.Run(c.name, func(t *testing.T) {
			noEnv0 := strings.HasSuffix(c.name, "-no-env-0")
			script, err := os.ReadFile(c.script)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			res, data, out := filepath.Join(root, c.res), filepath.Join(root, "data"), filepath.Join(root, "out")
			write := func(f, body string, mode os.FileMode) {
				os.MkdirAll(filepath.Dir(f), 0o755)
				if err := os.WriteFile(f, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(res, "studio-run.sh"), string(script), 0o755)
			write(filepath.Join(data, "studio.env"), "MADE_UP_KEY='sk-made-up-123'\nPIKO_HELPER_OUT='"+out+"'\n", 0o600)
			write(filepath.Join(res, "app", "bin", "studio-server"), "#!/bin/sh\nexec '"+os.Args[0]+"' -test.run='^TestHelperPikoEnv$' -test.count=1\n", 0o755)
			path := "/usr/bin:/bin"
			if noEnv0 {
				// An env that refuses -0, as macOS's before it had it.
				write(filepath.Join(root, "fake", "env"), "#!/bin/sh\nfor a; do [ \"$a\" = -0 ] && { echo 'env: illegal option -- 0' >&2; exit 1; }; done\nexec /usr/bin/env \"$@\"\n", 0o755)
				path = filepath.Join(root, "fake") + ":" + path
			}
			// The terminal exports a function with newlines in its body, as
			// Lmod exports module, in the format of the bash that runs it.
			cmd := exec.Command(bash, "-c", "twolines() {\n  echo one\n  echo two\n}\nexport -f twolines\nexec \"$BASH\" \"$@\"",
				"bash", filepath.Join(res, "studio-run.sh"), "--piko", data, "-r", "s1")
			cmd.Dir = root
			// As the Linux launcher runs it: STUDIO_DEFAULT_KB its own.
			cmd.Env = []string{"HOME=" + root, "PATH=" + path, "LANG=C.UTF-8", "TWO_LINES=first\nsecond", "SPACED=a  b ",
				"STUDIO_DEFAULT_KB=" + filepath.Join(root, "kb"), "STUDIO_PIKO_ADDED=STUDIO_DEFAULT_KB", "STUDIO_PIKO_COMMAND=activate-studio"}
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, b)
			}
			b, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			term, own, ok := strings.Cut(string(b), "\x01")
			if !ok {
				t.Fatalf("%s", b)
			}
			terminal, server := strings.Split(term, "\x00"), strings.Split(own, "\x00")
			for _, want := range []string{"TWO_LINES=first\nsecond", "SPACED=a  b ", "HOME=" + root, "LANG=C.UTF-8"} {
				if !slices.Contains(terminal, want) {
					t.Errorf("the terminal's environment lacks %q: %q", want, terminal)
				}
			}
			for _, kv := range terminal {
				k, _, _ := strings.Cut(kv, "=")
				switch {
				case k == "MADE_UP_KEY", k == "NODE_ENV", k == "INDEX_BASE", k == "PORT", k == "HOST", k == "PIKO_HELPER_OUT", k == "_",
					strings.HasPrefix(k, "STUDIO_"), strings.HasPrefix(k, "PYTHON"):
					t.Errorf("the terminal's environment has %s", kv)
				}
			}
			if !noEnv0 {
				fn := exec.Command(bash, "-c", "twolines")
				fn.Env = terminal
				if b, err := fn.CombinedOutput(); err != nil || string(b) != "one\ntwo\n" {
					t.Errorf("the terminal's exported function, in the environment received: %v %q (%q)", err, b, terminal)
				}
			}
			for _, want := range []string{"MADE_UP_KEY=sk-made-up-123", "NODE_ENV=production", "INDEX_BASE=" + filepath.Join(data, "index")} {
				if !slices.Contains(server, want) {
					t.Errorf("the server's environment lacks %q", want)
				}
			}
			for _, kv := range server {
				if strings.HasPrefix(kv, "STUDIO_PIKO_") {
					t.Errorf("the server's environment keeps %s", kv)
				}
			}
		})
	}
}
