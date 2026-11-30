// Package testshells is, for tests, the login shells a remote host may give
// a person: a command the Studio runs there is read by one of them, as sshd
// runs it (<login shell> -c <line>). CI installs them all and sets
// STUDIO_TEST_SHELLS=all, and then none may be missing; elsewhere a shell
// that is not installed is skipped.
package testshells

import (
	"os"
	"os/exec"
	"testing"
)

// Names are the login shells tested: the Bourne family and the C shells,
// which read quotes, newlines, ! and $ differently.
var Names = []string{"sh", "bash", "dash", "zsh", "csh", "tcsh"}

// All reports whether every shell must be there (STUDIO_TEST_SHELLS=all).
func All() bool { return os.Getenv("STUDIO_TEST_SHELLS") == "all" }

// Path is the shell's path, or "" when it is not installed here; with
// STUDIO_TEST_SHELLS=all a missing shell fails the test.
func Path(t testing.TB, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		if All() {
			t.Fatalf("%s is not installed, and STUDIO_TEST_SHELLS=all", name)
		}
		return ""
	}
	return p
}

// Each runs fn as a subtest for each shell in Names that is installed.
func Each(t *testing.T, fn func(t *testing.T, name, path string)) {
	t.Helper()
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			p := Path(t, name)
			if p == "" {
				t.Skipf("%s is not installed here", name)
			}
			fn(t, name, p)
		})
	}
}
