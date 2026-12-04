package remote

import (
	"bufio"
	"encoding/base64"
	"io"
	"os/exec"
	"strings"
	"testing"
)

// outsideSingleQuotes is what a login shell reads unquoted in cmd: the
// characters outside '...'.
func outsideSingleQuotes(cmd string) string {
	var b strings.Builder
	in := false
	for _, r := range cmd {
		if r == '\'' {
			in = !in
			continue
		}
		if !in {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// A login shell of csh or tcsh refuses $( with "Illegal variable name", so
// the bootstrap leaves the login shell nothing to expand.
func TestBootstrapLeavesTheLoginShellNothingToExpand(t *testing.T) {
	for _, site := range []string{"ssh://me@box", "cluster"} {
		bare := outsideSingleQuotes(BootstrapCommand(site))
		if strings.ContainsAny(bare, "$`\"\\!") {
			t.Fatalf("%s: the login shell would expand %q", site, bare)
		}
	}
}

// The bootstrap still starts the loop: it says it is ready, and a command
// sent to it runs.
func TestBootstrapStartsTheLoop(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	for _, site := range []string{"ssh://me@box", "cluster"} {
		cmd := exec.Command("sh", "-c", BootstrapCommand(site))
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		w := func(s string) string { return "x" + base64.StdEncoding.EncodeToString([]byte(s)) }
		io.WriteString(in, w("echo")+" "+w("hi")+"\n")
		rd := bufio.NewReader(out)
		if ready, _ := rd.ReadString('\n'); ready != readyLine+"\n" {
			t.Fatalf("%s: the loop said %q first, want %q", site, ready, readyLine)
		}
		line, _ := rd.ReadString('\n')
		in.Close()
		cmd.Wait()
		want := "0 o" + base64.StdEncoding.EncodeToString([]byte("hi\n")) + " e"
		if !strings.HasPrefix(line, want) {
			t.Fatalf("%s: the loop answered %q, want %q", site, line, want)
		}
	}
}
