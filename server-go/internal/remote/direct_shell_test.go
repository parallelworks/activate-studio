//go:build !windows

package remote

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A direct call's command line is read by the login shell on the host, as
// sshd runs it: <login shell> -c <line>. Each login shell that is installed
// here (CI installs them all, STUDIO_TEST_SHELLS=all) passes the words
// through as they were, scripts of several lines and ! included.
func TestDirectCommandThroughEachLoginShell(t *testing.T) {
	script := "set -e\nprintf '%s\\n' \"$@\" | od -c | head -n 1 >/dev/null\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done\n"
	cases := [][]string{
		{"sh", "-c", script, "_", "plain", "it's", "a b", "$HOME", "wow!", "two\nlines", "!!", "`x`", "{a,b}", "*"},
		{"bash", "-c", "trap 'echo done' EXIT\necho \"$1\"", "_", "one!"},
		{"printf", "%s|", "no newline here", "$(id)"},
		// A transfer's helper runs to tens of KB encoded: BSD csh said
		// "Word too long." when it went as one word.
		{"sh", "-c", "# " + strings.Repeat("a helper script line\n# ", 2000) + "\nprintf '%s' \"$1\"", "_", "long!"},
	}
	want := []string{
		"[plain][it's][a b][$HOME][wow!][two\nlines][!!][`x`][{a,b}][*]",
		"one!\ndone\n",
		"no newline here|$(id)|",
		"long!",
	}
	for _, login := range []string{"sh", "bash", "dash", "zsh", "csh", "tcsh"} {
		p, err := exec.LookPath(login)
		if err != nil {
			if os.Getenv("STUDIO_TEST_SHELLS") == "all" {
				t.Fatalf("%s is not installed, and STUDIO_TEST_SHELLS=all", login)
			}
			t.Logf("%s is not installed here", login)
			continue
		}
		for i, argv := range cases {
			line := DirectCommand(argv)
			cmd := exec.Command(p, "-c", line)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nowhere"}
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != want[i] {
				t.Errorf("%s -c %q: %v\n got %q\nwant %q", login, line, err, out, want[i])
			}
		}
	}
}

// A line with nothing csh refuses, and any query tool's line, is sent as
// it is: a forced command that runs only gufi_query matches its start.
func TestDirectCommandEncodesOnlyWhatCshRefuses(t *testing.T) {
	if got := DirectCommand([]string{"gufi_query", "-S", "SELECT 1;\nSELECT 2!"}); !strings.HasPrefix(got, "gufi_query ") {
		t.Errorf("query tool: %q", got)
	}
	if got := DirectCommand([]string{"sh", "-c", "echo hi", "_", "a b"}); got != "sh -c 'echo hi' _ 'a b'" {
		t.Errorf("plain: %q", got)
	}
	got := DirectCommand([]string{"sh", "-c", "a\nb"})
	if !strings.HasPrefix(got, "sh -c 'eval \"$(printf %s \"$@\" | ") || strings.ContainsAny(got, "\n!") {
		t.Errorf("encoded: %q", got)
	}
	if strings.Count(got, "'") != 2 {
		t.Errorf("one single-quoted word for the login shell: %q", got)
	}
	// A long script goes as words BSD csh takes: none of 8 KB or more.
	long := DirectCommand([]string{"sh", "-c", strings.Repeat("echo a long helper\n", 4000)})
	for _, w := range strings.Fields(long) {
		if len(w) > directWord {
			t.Fatalf("a word of %d bytes", len(w))
		}
	}
}
