//go:build !windows

package remote

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// loginShells is each login shell a host account may have that is
// installed here, by name and path. One that is missing is skipped, or
// fails the test when STUDIO_TEST_SHELLS=all (CI's go job installs them).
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

// awkward is every kind of argument a command carries that a login shell
// might read for itself: quotes, $, `, !, history and brace forms, a
// newline, a backslash and glob characters.
var awkward = []string{"plain", "it's", `say "hi"`, "a b", "$HOME", "$(id)", "`id`", "wow!", "!!", "!$", "two\nlines", `back\slash`, `end\`, "{a,b}", "*", "~", "a;b", "%1", "^x^y", ""}

// Every way the Studio reaches a host goes through that host's login
// shell, as sshd and pw ssh run it: <login shell> -c <line>. Over each
// login shell, a session's commands, a direct call with input, and Sh all
// get every argument as it was sent.
func TestEveryCallThroughEachLoginShell(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash for the session loop")
	}
	want := ""
	for _, a := range awkward {
		want += "[" + a + "]"
	}
	show := `for a in "$@"; do printf '[%s]' "$a"; done`
	type login struct{ name, path, home string }
	var logins []login
	for _, sh := range loginShells(t) {
		logins = append(logins, login{sh[0], sh[1], "/nowhere"})
		if sh[0] == "tcsh" {
			// A tcsh whose ~/.tcshrc sets backslash_quote reads a
			// backslash even inside single quotes.
			home := t.TempDir()
			os.WriteFile(home+"/.tcshrc", []byte("set backslash_quote\n"), 0o644)
			logins = append(logins, login{"tcsh-backslash_quote", sh[1], home})
		}
	}
	for _, l := range logins {
		name, path, home := l.name, l.path, l.home
		t.Run(name, func(t *testing.T) {
			p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
				cmd := exec.Command(path, "-c", command)
				cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "SHELL=" + path}
				return cmd
			}})
			defer p.Close()
			ctx := context.Background()
			argv := append([]string{"bash", "-c", show, "_"}, awkward...)

			r, err := p.Run(ctx, "cluster", "k", argv, 30*time.Second)
			if err != nil || r.Code != 0 || r.Stdout != want {
				t.Errorf("session: %v %d %q %q", err, r.Code, r.Stdout, r.Stderr)
			}
			r, err = p.RunOnce(ctx, "cluster", "k", argv, 30*time.Second, nil)
			if err != nil || r.Code != 0 || r.Stdout != want {
				t.Errorf("direct call: %v %d %q %q", err, r.Code, r.Stdout, r.Stderr)
			}
			// Backslashes with no newline or ! to make the line encoded.
			slashed := []string{`back\slash`, `end\`, `x\"y`, "it's", `\\`}
			r, err = p.RunOnce(ctx, "cluster", "k", append([]string{"printf", "[%s]"}, slashed...), 30*time.Second, nil)
			if err != nil || r.Code != 0 || r.Stdout != "["+strings.Join(slashed, "][")+"]" {
				t.Errorf("direct call with backslashes: %v %d %q %q", err, r.Code, r.Stdout, r.Stderr)
			}
			in := "input, it's\nwow!\n"
			r, err = p.RunOnce(ctx, "cluster", "k", []string{"sh", "-c", "cat; printf '%s' \"$1\"", "_", "a!\nb"}, 30*time.Second, strings.NewReader(in))
			if err != nil || r.Code != 0 || r.Stdout != in+"a!\nb" {
				t.Errorf("direct call with input: %v %d %q %q", err, r.Code, r.Stdout, r.Stderr)
			}
			for _, script := range []string{show, "set -e\n" + show + "\n", "! false && " + show, `x=$(printf '%s' "\\"); [ "$x" = '\' ] && ` + show} {
				line := Sh(script, awkward...)
				if strings.ContainsAny(line, "\n!") {
					t.Errorf("Sh gives a line with a newline or !: %q", line)
				}
				cmd := exec.Command(path, "-c", line)
				cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home}
				out, err := cmd.CombinedOutput()
				if err != nil || string(out) != want {
					t.Errorf("Sh %q: %v\n got %q\nwant %q", script, err, out, want)
				}
			}
		})
	}
}

// A line that needs no encoding stays readable, and ShellWord's '\” reads
// back as one quote in every login shell.
func TestShStaysReadable(t *testing.T) {
	if got := Sh(`mkdir -p -- "$1" && cd -- "$1" && pwd`, "/tmp/it's here"); got != `sh -c 'mkdir -p -- "$1" && cd -- "$1" && pwd' studio '/tmp/it'\''s here'` {
		t.Errorf("readable: %q", got)
	}
	for _, sh := range loginShells(t) {
		out, err := exec.Command(sh[1], "-c", "printf '%s' "+ShellWord("it's 'quoted'")).CombinedOutput()
		if err != nil || string(out) != "it's 'quoted'" {
			t.Errorf("%s: %v %q", sh[0], err, out)
		}
	}
}
