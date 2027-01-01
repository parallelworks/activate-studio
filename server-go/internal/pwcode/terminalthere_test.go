package pwcode

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The Studio's terminal on a chat a cluster's daemon holds runs pw code
// -r there with the same pw and the same flags the bridge starts that
// daemon with, so piko's screen joins the session; over the person's own
// pw ssh, with a terminal. It is given only once the Studio has read how
// the daemon is started, and only for a route id, quoted.
func TestTerminalThereTakesTheBridgesPWAndFlags(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}
	at := daemonAt{resource: "pw://me/cluster-a", key: "k"}
	s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
	if _, ok := s.TerminalThere(at.resource, at.key, "ses_abc12"); ok {
		t.Fatal("given before the Studio read how the daemon there is started")
	}
	cluster(t, s, "/bin/sh", []string{theirsJSON, mineJSON})
	start, err := s.target(context.Background(), at)
	if err != nil || start.flags == "" {
		t.Fatalf("target: %q %v", start.flags, err)
	}
	cmd, ok := s.TerminalThere(at.resource, at.key, "ses_abc12")
	if !ok {
		t.Fatal("not given once the target is read")
	}
	bridge := s.bridges.pwSSH(at.resource, at.key, remoteCode("daemon proxy --ensure", start), false)
	there, ran := cmd.Args[len(cmd.Args)-1], bridge.Args[len(bridge.Args)-1]
	want := "pw code -r 'ses_abc12'" + start.flags
	if there != want || ran != "pw code daemon proxy --ensure"+start.flags {
		t.Fatalf("terminal %q, bridge %q", there, ran)
	}
	// Up to the remote command, the same pw ssh as the bridge's, with a
	// terminal: the same program, flags, resource and environment.
	if cmd.Path != bridge.Path || strings.Join(cmd.Args[:len(cmd.Args)-2], " ") != strings.Join(bridge.Args[:len(bridge.Args)-2], " ")+" -t" ||
		cmd.Args[len(cmd.Args)-2] != at.resource || !slices.Equal(sorted(cmd.Env), sorted(bridge.Env)) {
		t.Fatalf("terminal %q, bridge %q", cmd.Args, bridge.Args)
	}
	// Another person's key has not been read; nor has an id with a shell
	// character any place in a command.
	for _, c := range [][2]string{{"k2", "ses_abc12"}, {"k", "a;b"}, {"k", "$(x)"}, {"k", "a b"}, {"", "ses_abc12"}} {
		if _, ok := s.TerminalThere(at.resource, c[0], c[1]); ok {
			t.Errorf("given for key %q id %q", c[0], c[1])
		}
	}
	// pw there signed in to another platform only: nothing.
	s2 := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
	cluster(t, s2, "/bin/sh", []string{theirsJSON})
	if st, err := s2.target(context.Background(), at); err != nil || st.other == "" {
		t.Fatalf("target: %+v %v", st, err)
	}
	if _, ok := s2.TerminalThere(at.resource, at.key, "ses_abc12"); ok {
		t.Fatal("given where pw there is on another platform")
	}
}

// sorted is a copy of env in order: an environment is built from a map.
func sorted(env []string) []string {
	out := slices.Clone(env)
	slices.Sort(out)
	return out
}
