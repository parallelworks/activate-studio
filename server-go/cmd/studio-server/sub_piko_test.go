//go:build unix

package main

import (
	"io"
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
// After piko on the endpoint daemon or the Studio's own, the line that
// opens the chat again through the launcher: the chat given, or the ID
// piko printed above where none was.
func TestPikoAfter(t *testing.T) {
	mac := "/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio"
	for _, c := range []struct{ given, command, want string }{
		{"0b0ec750-1c2d-4e5f-8a9b-0c1d2e3f4a5b", "activate-studio", "That is for piko outside the Studio. For this chat: activate-studio piko -r 0b0ec750-1c2d-4e5f-8a9b-0c1d2e3f4a5b"},
		{"20261227-094828-aebf76fe", mac, "That is for piko outside the Studio. For this chat: '" + mac + "' piko -r 20261227-094828-aebf76fe"},
		{"", "activate-studio", "That is for piko outside the Studio. For this chat: activate-studio piko -r with the ID above."},
		{pwcode.ResumePick, "activate-studio", "That is for piko outside the Studio. For this chat: activate-studio piko -r with the ID above."},
	} {
		if got := pikoAfter(c.given, c.command); got != c.want {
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
	pikoFromWindow()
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
				"STUDIO_DEFAULT_KB=" + filepath.Join(root, "kb"), "STUDIO_LAUNCHER=" + filepath.Join(root, "bin", "activate-studio"),
				"STUDIO_PIKO_ADDED=STUDIO_LAUNCHER STUDIO_DEFAULT_KB ", "STUDIO_PIKO_COMMAND=activate-studio",
				// Opened by the window's Open in a terminal.
				"STUDIO_PIKO_FROM_WINDOW=1"}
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

// readsSeen is a reader that counts the reads asked of it.
type readsSeen struct {
	r     io.Reader
	reads int
}

func (s *readsSeen) Read(p []byte) (int, error) {
	s.reads++
	return s.r.Read(p)
}

// Opened by the window's Open in a terminal, whose terminal closes with the
// command, a refusal is followed by "Press Enter to close." and a wait for
// a line; opened by hand, it ends at once.
func TestPikoWaitsForEnterOnlyFromTheWindow(t *testing.T) {
	root := t.TempDir()
	t.Setenv("INDEX_BASE", filepath.Join(root, "never-opened"))
	t.Setenv("STUDIO_PROJECT_ROOT", root)
	t.Setenv("STUDIO_PIKO_TERMINAL_ENV", "")
	t.Setenv("STUDIO_PIKO_COMMAND", "")
	for _, c := range []struct {
		name   string
		window string
		wait   bool
	}{{"from the window", "1", true}, {"by hand", "", false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("STUDIO_PIKO_FROM_WINDOW", c.window)
			in := &readsSeen{r: strings.NewReader("\n")}
			var errOut strings.Builder
			if code := runPiko([]string{"-r", "s1"}, in, io.Discard, &errOut); code != 1 {
				t.Fatalf("exit %d: %s", code, errOut.String())
			}
			lines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
			if !strings.HasPrefix(lines[0], "The Studio has not been opened on this account yet") {
				t.Errorf("the refusal: %q", lines)
			}
			if got := len(lines) == 2 && lines[1] == "Press Enter to close."; got != c.wait {
				t.Errorf("Press Enter to close.: %v, want %v (%q)", got, c.wait, lines)
			}
			if (in.reads > 0) != c.wait {
				t.Errorf("read the terminal %d times", in.reads)
			}
			if _, set := os.LookupEnv("STUDIO_PIKO_FROM_WINDOW"); set {
				t.Error("STUDIO_PIKO_FROM_WINDOW was left in the environment")
			}
		})
	}
}

// The Linux launcher names itself by the path it was started by, with an
// install's links kept (STUDIO_LAUNCHER), and passes piko what it added
// (STUDIO_PIKO_ADDED), so neither reaches piko's terminal.
func TestTheLinuxLauncherNamesItselfAndWhatItAdds(t *testing.T) {
	launcher, err := os.ReadFile("../../../desktop/linux/activate-studio")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	v1 := filepath.Join(home, ".local", "share", "activate-studio", "v1")
	for _, d := range []string{filepath.Join(v1, "bin"), filepath.Join(home, ".local", "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(home, "out")
	if err := os.WriteFile(filepath.Join(v1, "bin", "activate-studio"), launcher, 0o755); err != nil {
		t.Fatal(err)
	}
	run := "#!/bin/bash\nprintf '%s\\n' \"launcher=$STUDIO_LAUNCHER\" \"added=$STUDIO_PIKO_ADDED\" \"command=$STUDIO_PIKO_COMMAND\" \"args=$*\" > '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(v1, "studio-run.sh"), []byte(run), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("v1", filepath.Join(home, ".local", "share", "activate-studio", "current")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".local", "bin", "activate-studio")
	if err := os.Symlink("../share/activate-studio/current/bin/activate-studio", link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/bash", link, "piko", "-r", "s1")
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		k, v, _ := strings.Cut(line, "=")
		got[k] = v
	}
	if got["launcher"] != link {
		t.Errorf("STUDIO_LAUNCHER %q, want the path it was started by, %q", got["launcher"], link)
	}
	if added := strings.Fields(got["added"]); !slices.Contains(added, "STUDIO_LAUNCHER") || !slices.Contains(added, "STUDIO_DEFAULT_KB") {
		t.Errorf("STUDIO_PIKO_ADDED %q, want STUDIO_LAUNCHER and STUDIO_DEFAULT_KB", got["added"])
	}
	if !strings.HasPrefix(got["args"], "--piko ") || !strings.HasSuffix(got["args"], " -r s1") {
		t.Errorf("studio-run.sh got %q", got["args"])
	}

	// STUDIO_DEFAULT_KB the person set is theirs, and stays.
	again := exec.Command("/bin/bash", link, "piko", "-r", "s1")
	again.Env = append(cmd.Env, "STUDIO_DEFAULT_KB="+filepath.Join(home, "Docs"))
	if b, err := again.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	b, _ = os.ReadFile(out)
	if strings.Contains(string(b), "STUDIO_DEFAULT_KB") {
		t.Errorf("the person's STUDIO_DEFAULT_KB is named as the launcher's: %s", b)
	}
}
