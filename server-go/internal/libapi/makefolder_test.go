//go:build !windows

package libapi

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// localSudo puts a sudo first on this process's PATH that logs what it is
// asked and, where unlock is given, runs it as this account, with unlock
// writable for a mkdir, as root could write there.
func localSudo(t *testing.T, unlock string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "sudo.log")
	body := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\n", log)
	if unlock == "" {
		body += "exit 1\n"
	} else {
		body += fmt.Sprintf("[ \"$1\" = -n ] && shift\nif [ \"$1\" = mkdir ]; then chmod u+w %q; \"$@\"; s=$?; chmod u-w %q; exit $s; fi\nexec \"$@\"\n", unlock, unlock)
	}
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return log
}

// A folder here that cannot be made: the check says why, and offers the
// folder one or two letters off; with sudo, it is made, closed, when the
// person confirms.
func TestLocalFolderMadeWithSudoOrNot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	f := newBuildFixture(t)
	locked := filepath.Join(f.dir, "locked")
	os.MkdirAll(filepath.Join(locked, "papers"), 0o755)
	os.Chmod(locked, 0o555)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	localSudo(t, "")
	_, c := f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": filepath.Join(locked, "paprs")})
	if c["ok"] != false || firstFailed(c) != filepath.Join(locked, "paprs")+" does not exist, and your account cannot make it: it cannot write in "+locked+". Did you mean "+filepath.Join(locked, "papers")+"?" {
		t.Fatalf("refused: %v", c)
	}
	if ch, _ := c["choices"].([]any); len(ch) != 1 || ch[0].(map[string]any)["path"] != filepath.Join(locked, "papers") {
		t.Fatalf("choices: %v", c["choices"])
	}

	log := localSudo(t, locked)
	src := filepath.Join(locked, "new", "notes")
	_, c = f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": src})
	if c["ok"] != true || fmt.Sprint(c["sudo"]) != "["+src+"]" || fmt.Sprint(c["create"]) != "["+src+"]" {
		t.Fatalf("check: %v", c)
	}
	if !strings.Contains(fmt.Sprint(c["steps"]), "When you confirm, the Studio makes it with sudo, owned by you and closed to other accounts.") {
		t.Fatalf("line: %v", c["steps"])
	}
	if code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "label": "Notes", "id": "notes", "depth": "names", "create": true}); code != 200 {
		t.Fatalf("build: %d %v", code, r)
	}
	f.waitReady("notes")
	if fi, err := os.Stat(src); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("made: %v %v", err, fi)
	}
	b, _ := os.ReadFile(log)
	var ran []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "-n true" {
			ran = append(ran, l)
		}
	}
	want := []string{"-n mkdir -p -- " + src, fmt.Sprintf("-n chown -- %d:%d %s", os.Getuid(), os.Getgid(), src), "-n chmod 700 -- " + src}
	if strings.Join(ran, "|") != strings.Join(want, "|") {
		t.Fatalf("under sudo: %q", ran)
	}
}
