package transfers

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

type exitCode int

func (e exitCode) Error() string { return "exit status" }
func (e exitCode) ExitCode() int { return int(e) }

// endedCmd is a read command whose output has ended, and that ended as
// wait says.
type endedCmd struct{ wait error }

func (c *endedCmd) StdinPipe() (io.WriteCloser, error) { return nil, nil }
func (c *endedCmd) StdoutPipe() (io.ReadCloser, error) { return nil, nil }
func (c *endedCmd) SetStderr(io.Writer)                {}
func (c *endedCmd) Start() error                       { return nil }
func (c *endedCmd) Wait() error                        { return c.wait }
func (c *endedCmd) Kill()                              {}

// A read whose stream ends early says why by how its command ended: cat's
// own end (the file was shorter than listed, it changed) says nothing, and
// copyOne's words stand; ssh's end (255, or a signal) with nothing said is
// a connection lost.
func TestAReadThatEndsEarlySaysWhy(t *testing.T) {
	for _, c := range []struct {
		wait   error
		stderr string
		want   string
	}{
		{nil, "", ""},
		{exitCode(255), "", "the connection to Lab disk was lost before the file was read to its end"},
		{exitCode(-1), "", "the connection to Lab disk was lost before the file was read to its end"},
		{exitCode(1), "cat: ./a: Input/output error", "cat: ./a: Input/output error"},
		{exitCode(1), "", ""},
	} {
		rc := &readCloser{Reader: strings.NewReader("abc"), cmd: &endedCmd{wait: c.wait}, stderr: bytes.NewBufferString(c.stderr), where: "Lab disk", out: io.NopCloser(nil)}
		io.Copy(io.Discard, rc)
		err := rc.Close()
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("ended %v, said %q: %q, want %q", c.wait, c.stderr, got, c.want)
		}
	}
}
