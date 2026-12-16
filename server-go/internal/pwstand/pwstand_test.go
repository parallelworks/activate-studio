//go:build !windows

package pwstand

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func platform(t *testing.T) *Config {
	t.Helper()
	dir := t.TempDir()
	for _, a := range []string{"olivia", "bob", "eve"} {
		os.MkdirAll(filepath.Join(dir, "home", a), 0o755)
	}
	return &Config{
		Accounts: []Account{
			{Name: "olivia", Key: "key-olivia"},
			{Name: "bob", Key: "key-bob", Shell: "/bin/sh"},
			{Name: "eve", Key: "key-eve"},
			{Name: "old", Key: "key-old", Refused: true},
		},
		Clusters: []Cluster{
			{Owner: "olivia", Name: "team-cluster", Shared: []string{"bob"}, Homes: filepath.Join(dir, "home")},
			{Owner: "eve", Name: "eve-box", Homes: filepath.Join(dir, "home")},
		},
		Log: filepath.Join(dir, "pw.log"),
	}
}

func run(c *Config, key string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := c.Run(args, key, Stdio{In: strings.NewReader(""), Out: &out, Err: &errb})
	return code, out.String(), errb.String()
}

// pw ssh as the platform answers it: a bare name among the key's own
// clusters, a full name when owned or shared, nothing else.
func TestResolvesAsThePlatformDoes(t *testing.T) {
	c := platform(t)
	for _, k := range []struct {
		key, site string
		ok        bool
		as        string
	}{
		{"key-olivia", "team-cluster", true, "olivia"},
		{"key-olivia", "pw://olivia/team-cluster", true, "olivia"},
		{"key-bob", "pw://olivia/team-cluster", true, "bob"},
		{"key-bob", "team-cluster", false, ""},
		{"key-eve", "pw://olivia/team-cluster", false, ""},
		{"key-eve", "team-cluster", false, ""},
		{"key-bob", "pw://eve/eve-box", false, ""},
		{"key-eve", "eve-box", true, "eve"},
	} {
		code, out, errb := run(c, k.key, "ssh", "--platform-host", "platform.test", k.site, "echo $USER")
		if k.ok {
			if code != 0 || strings.TrimSpace(out) != k.as {
				t.Errorf("%s %s: %d %q %q", k.key, k.site, code, out, errb)
			}
			continue
		}
		if code != 1 || !strings.HasSuffix(strings.TrimSpace(errb), "[ERROR] "+NotFound) || out != "" {
			t.Errorf("%s %s: want Cluster not found, got %d %q %q", k.key, k.site, code, out, errb)
		}
	}
	for _, key := range []string{"key-old", "key-nobody", ""} {
		code, _, errb := run(c, key, "ssh", "pw://olivia/team-cluster", "true")
		if code != 1 || !strings.Contains(errb, "[ERROR] "+Expired) {
			t.Errorf("%q: %d %q", key, code, errb)
		}
	}
	got := ReadLog(c.Log)
	if len(got) != 11 || got[0].As != "olivia" || got[2].Full != "pw://olivia/team-cluster" || got[3].Full != "pw://bob/team-cluster" || got[3].Said != NotFound {
		t.Errorf("log: %+v", got)
	}
}

func TestClusterListIsOwnAndShared(t *testing.T) {
	c := platform(t)
	_, out, _ := run(c, "key-bob", "cluster", "ls", "-o", "json")
	if !strings.Contains(out, `"user": "olivia"`) || strings.Contains(out, "eve-box") {
		t.Errorf("bob: %s", out)
	}
	_, out, errb := run(c, "key-olivia", "clusters", "ls", "-o", "json")
	if !strings.Contains(out, `"name": "team-cluster"`) || errb != "" {
		t.Errorf("olivia: %s %s", out, errb)
	}
	c.Clusters = nil
	code, out, errb := run(c, "key-olivia", "clusters", "ls", "-o", "json")
	if code != 0 || out != "" || !strings.Contains(errb, "No clusters found") {
		t.Errorf("none: %d %q %q", code, out, errb)
	}
	_, out, _ = run(c, "key-bob", "auth", "whoami")
	if out != "bob\n" {
		t.Errorf("whoami: %q", out)
	}
}

// The command runs as sshd runs it: the login shell's -c, in the home,
// with a forced command in place of the one asked for.
func TestRunsThroughTheLoginShell(t *testing.T) {
	c := platform(t)
	// sh -c does not know bash's arrays.
	code, _, _ := run(c, "key-bob", "ssh", "pw://olivia/team-cluster", "a=(1 2); echo ${a[1]}")
	if code == 0 {
		t.Error("bob's login is sh, which has no arrays")
	}
	_, out, _ := run(c, "key-olivia", "ssh", "team-cluster", "pwd; echo $SSH_CLIENT")
	if !strings.HasSuffix(strings.Fields(out)[0], "/home/olivia") || !strings.Contains(out, "127.0.0.1") {
		t.Errorf("olivia: %q", out)
	}
	c.Accounts[0].Force = `case "$SSH_ORIGINAL_COMMAND" in gufi_query*) echo ran ;; *) echo "This account runs only gufi_query." >&2; exit 1 ;; esac`
	code, _, errb := run(c, "key-olivia", "ssh", "team-cluster", "bash -c 'echo hi'")
	if code != 1 || !strings.Contains(errb, "only gufi_query") {
		t.Errorf("forced: %d %q", code, errb)
	}
	if _, out, _ := run(c, "key-olivia", "ssh", "team-cluster", "gufi_query", "-d", "x"); out != "ran\n" {
		t.Errorf("forced gufi_query: %q", out)
	}
}

func TestSSHArgs(t *testing.T) {
	for _, c := range []struct {
		in        []string
		site, cmd string
	}{
		{[]string{"--platform-host", "h", "pw://a/b", "echo", "hi"}, "pw://a/b", "echo hi"},
		{[]string{"--platform-host=h", "b"}, "b", ""},
		{[]string{"b", "bash -c 'x'"}, "b", "bash -c 'x'"},
	} {
		s, cmd, ok := sshArgs(c.in)
		if !ok || s != c.site || cmd != c.cmd {
			t.Errorf("%v: %q %q", c.in, s, cmd)
		}
	}
}

// Global flags before the command, and the bucket listing (empty).
func TestGlobalFlagsAndBuckets(t *testing.T) {
	c := &Config{Accounts: []Account{{Name: "ada", Key: "k-ada"}}}
	var out, errb strings.Builder
	if code := c.Run([]string{"--context", "studio", "--platform-host", "h", "buckets", "ls", "-o", "json"}, "k-ada", Stdio{Out: &out, Err: &errb}); code != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("%d %q %q", code, out.String(), errb.String())
	}
}
