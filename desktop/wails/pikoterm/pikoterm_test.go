package pikoterm

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The page's id is taken only in the form of a piko session id: nothing a
// shell or a terminal program's options would read.
func TestOnlyAChatsIDIsTaken(t *testing.T) {
	for _, id := range []string{"20261227-074855-d2ea105e", "s1", "a.b_c:d-e"} {
		if !ChatID.MatchString(id) {
			t.Errorf("%q refused", id)
		}
	}
	for _, id := range []string{"", "-r", "--help", "a b", "x;rm -rf ~", "a'b", `a"b`, "$(id)", "`id`", "a\nb", "a/b", "~", strings.Repeat("a", 129)} {
		if ChatID.MatchString(id) {
			t.Errorf("%q taken", id)
		}
	}
}

// Each terminal program is given the launcher, piko, -r and the id as words
// of their own, after the option that runs a program.
func TestEachTerminalRunsTheLauncherWithTheID(t *testing.T) {
	want := map[string][]string{
		"x-terminal-emulator": {"/usr/bin/x-terminal-emulator", "-e", "/L", "piko", "-r", "s1"},
		"gnome-terminal":      {"/usr/bin/gnome-terminal", "--", "/L", "piko", "-r", "s1"},
		"ptyxis":              {"/usr/bin/ptyxis", "--", "/L", "piko", "-r", "s1"},
		"konsole":             {"/usr/bin/konsole", "-e", "/L", "piko", "-r", "s1"},
		"xfce4-terminal":      {"/usr/bin/xfce4-terminal", "-x", "/L", "piko", "-r", "s1"},
		"xterm":               {"/usr/bin/xterm", "-e", "/L", "piko", "-r", "s1"},
	}
	var order []string
	for _, term := range LinuxTerminals {
		order = append(order, term.Name)
		if got := Argv(term.Name, "/usr/bin/"+term.Name, "/L", "s1"); !slices.Equal(got, want[term.Name]) {
			t.Errorf("%s: %q, want %q", term.Name, got, want[term.Name])
		}
	}
	if w := []string{"x-terminal-emulator", "gnome-terminal", "ptyxis", "konsole", "xfce4-terminal", "xterm"}; !slices.Equal(order, w) {
		t.Errorf("order %q, want %q", order, w)
	}
	if Argv("tilix", "/usr/bin/tilix", "/L", "s1") != nil {
		t.Error("a program not in the list is run")
	}
}

// The terminal gets the window's starting environment without what the
// launcher added for the window (its list included) and the window's own
// variables, and with STUDIO_PIKO_FROM_WINDOW=1. What the person had,
// STUDIO_DATA_DIR they set included, stays.
func TestTheTerminalGetsThePersonsEnvironment(t *testing.T) {
	got := Env([]string{
		"HOME=/home/me", "PATH=/usr/bin:/bin", "TWO_LINES=first\nsecond", "STUDIO_DATA_DIR=/data/mine",
		"STUDIO_LAUNCHER=/home/me/.local/bin/activate-studio", "STUDIO_TREE=/home/me/.local/share/activate-studio/current",
		"STUDIO_DEFAULT_KB=/home/me/Documents/ACTIVATE Studio", "WEBKIT_DISABLE_DMABUF_RENDERER=1",
		"STUDIO_LAUNCHER_ADDED=STUDIO_LAUNCHER STUDIO_TREE STUDIO_DEFAULT_KB WEBKIT_DISABLE_DMABUF_RENDERER ",
		"STUDIO_WAIT_PID=12", "STUDIO_SHELL_TEST=1", "STUDIO_PIKO_FROM_WINDOW=0",
	})
	want := []string{"HOME=/home/me", "PATH=/usr/bin:/bin", "TWO_LINES=first\nsecond", "STUDIO_DATA_DIR=/data/mine", "STUDIO_PIKO_FROM_WINDOW=1"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// The Mac's .command file, run by bash: it removes its folder, then runs
// the app's command with piko -r and the id, and STUDIO_PIKO_FROM_WINDOW.
func TestTheCommandFileRemovesItselfAndRunsTheApp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash")
	}
	root := t.TempDir()
	app := filepath.Join(root, "ACTIVATE Studio.app", "Contents", "MacOS", "ACTIVATE Studio")
	os.MkdirAll(filepath.Dir(app), 0o755)
	if err := os.WriteFile(app, []byte("#!/bin/sh\nprintf '%s|' \"$@\" \"$STUDIO_PIKO_FROM_WINDOW\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(root, "studio-piko-")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "piko.command")
	if err := os.WriteFile(file, []byte(CommandFile(app, "20261227-074855-d2ea105e", dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/bin/bash", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if want := "piko|-r|20261227-074855-d2ea105e|1|"; string(out) != want {
		t.Errorf("the app got %q, want %q", out, want)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}

// More than one press in a second opens one terminal.
func TestOnePressASecond(t *testing.T) {
	var o OnePerSecond
	t0 := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		at   time.Duration
		want bool
	}{{0, true}, {100 * time.Millisecond, false}, {900 * time.Millisecond, false}, {1000 * time.Millisecond, true}, {1500 * time.Millisecond, false}, {2100 * time.Millisecond, true}} {
		if got := o.Allow(t0.Add(c.at)); got != c.want {
			t.Errorf("at %v: %v, want %v", c.at, got, c.want)
		}
	}
}

// Each terminal program is tried in order until one opens: one that ends
// at once with an error is passed over with what it said, and one still
// running after the grace, or ending with status 0, is opened. Where none
// opens, the error names each and what it said, and says to copy the
// command.
func TestATerminalThatFailsAtOnceIsPassedOver(t *testing.T) {
	const grace = 100 * time.Millisecond
	ending := func(e Ending) <-chan Ending {
		c := make(chan Ending, 1)
		c <- e
		return c
	}
	running := func() <-chan Ending { return make(chan Ending) }
	gone := Ending{Code: 1, Said: "# Error constructing proxy for org.gnome.Terminal: no session bus"}
	for _, c := range []struct {
		what  string
		ends  map[string]func() (<-chan Ending, error)
		tried []string
		err   string
	}{
		{"the first ends with an error, the next keeps running",
			map[string]func() (<-chan Ending, error){
				"gnome-terminal": func() (<-chan Ending, error) { return ending(gone), nil },
				"konsole":        func() (<-chan Ending, error) { return running(), nil },
				"xterm":          func() (<-chan Ending, error) { return running(), nil },
			}, []string{"gnome-terminal", "konsole"}, ""},
		{"the first ends with status 0 at once (it handed the window on)",
			map[string]func() (<-chan Ending, error){
				"gnome-terminal": func() (<-chan Ending, error) { return ending(Ending{}), nil },
				"konsole":        func() (<-chan Ending, error) { return running(), nil },
			}, []string{"gnome-terminal"}, ""},
		{"one cannot be started, one ends with no words, one opens",
			map[string]func() (<-chan Ending, error){
				"gnome-terminal": func() (<-chan Ending, error) { return nil, os.ErrPermission },
				"konsole":        func() (<-chan Ending, error) { return ending(Ending{Code: -1}), nil },
				"xterm":          func() (<-chan Ending, error) { return running(), nil },
			}, []string{"gnome-terminal", "konsole", "xterm"}, ""},
		{"none opens",
			map[string]func() (<-chan Ending, error){
				"gnome-terminal": func() (<-chan Ending, error) { return ending(gone), nil },
				"xterm":          func() (<-chan Ending, error) { return ending(Ending{Code: 2}), nil },
			}, []string{"gnome-terminal", "xterm"},
			"No terminal opened. gnome-terminal ended at once: # Error constructing proxy for org.gnome.Terminal: no session bus; xterm ended at once with status 2. Copy the command and run it in a terminal."},
	} {
		var names, tried []string
		for _, t := range LinuxTerminals {
			if c.ends[t.Name] != nil {
				names = append(names, t.Name)
			}
		}
		err := Open(names, func(name string) (<-chan Ending, error) {
			tried = append(tried, name)
			return c.ends[name]()
		}, grace)
		if !slices.Equal(tried, c.tried) {
			t.Errorf("%s: tried %v, want %v", c.what, tried, c.tried)
		}
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.err {
			t.Errorf("%s: %q, want %q", c.what, got, c.err)
		}
	}
	if err := Open(nil, nil, grace); err != ErrNoTerminal {
		t.Errorf("no terminal found: %v", err)
	}
}

// What a terminal program said is its last line that is not blank.
func TestLastLine(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"one\n":                  "one",
		"one\n  two  \n\n":       "two",
		strings.Repeat("é", 200): strings.Repeat("é", 150),
	} {
		if got := LastLine([]byte(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
