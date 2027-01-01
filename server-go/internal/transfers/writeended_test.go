//go:build !windows

package transfers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// endingHelpers are write helpers that stop reading a large file before
// its end, each as the helper or the connection can: what a person is told
// for each, whichever of the end and the write that waits comes first.
var endingHelpers = []struct {
	name, script string
	status       int
	says         string
}{
	{"the helper not there", "head -c 65536 >/dev/null; exit 40", 503, "Try again"},
	{"the helper not there, before it reads", "exit 40", 503, "Try again"},
	{"the helper not there, ending a while after it stops reading", "exec 0<&-; sleep 0.5; exit 40", 503, "Try again"},
	{"a refusal with a message", "head -c 65536 >/dev/null; echo 'notes.txt is there already' >&2; exit 10", 409, "notes.txt is there already"},
	{"an exit with nothing said", "head -c 65536 >/dev/null; exit 1", 502, "The connection to space ended before the file was written."},
	{"an end with nothing said, before it reads", "exit 0", 502, "The connection to space ended before the file was written."},
}

func endingHelper(t *testing.T, script string) (func(context.Context) WriteTool, *int) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "studio-write")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	lost := 0
	return func(context.Context) WriteTool { return WriteTool{Path: p, Missing: func() { lost++ }} }, &lost
}

func errStatus(err error) (int, string) {
	var e *apierr.Error
	if errors.As(err, &e) {
		return e.Status, e.Error()
	}
	if err == nil {
		return 0, ""
	}
	return 0, err.Error()
}

// TestAWriteTheHelperStopsReading: a large file whose helper stops reading
// it says what the helper said, the 503 to try again where it was not
// there, or in words that the connection ended; never the pipe's own error.
func TestAWriteTheHelperStopsReading(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<19) // 8 MB
	for _, c := range endingHelpers {
		t.Run(c.name, func(t *testing.T) {
			w, lost := endingHelper(t, c.script)
			fs := &RemoteFS{R: &localRunner{}, SiteID: "h", Dir: t.TempDir(), Name: "space", Writer: w}
			for round := 0; round < 5; round++ {
				_, err := fs.Write(context.Background(), "notes.txt", bytes.NewReader(big), 0, 0o644)
				status, msg := errStatus(err)
				if status != c.status || !strings.Contains(msg, c.says) {
					t.Errorf("round %d: %d %q, want %d saying %q", round, status, msg, c.status, c.says)
				}
				if strings.Contains(msg, "broken pipe") || strings.Contains(msg, "|1") {
					t.Errorf("round %d: the pipe's own error reached the person: %q", round, msg)
				}
			}
			if c.status == 503 && *lost == 0 {
				t.Error("the helper was not noted as gone, to be sent again")
			}
		})
	}
}

// TestAPartTheHelperStopsReading: a part answers a stop midway as a
// whole write does.
func TestAPartTheHelperStopsReading(t *testing.T) {
	part := bytes.Repeat([]byte("0123456789abcdef"), mb/16)
	for _, c := range endingHelpers {
		t.Run(c.name, func(t *testing.T) {
			w, _ := endingHelper(t, c.script)
			fs := &RemoteFS{R: &localRunner{}, SiteID: "h", Dir: t.TempDir(), Name: "space", Writer: w}
			for round := 0; round < 5; round++ {
				err := fs.WritePart(context.Background(), PartsPrefix+"x", 0, int64(len(part)), bytes.NewReader(part))
				status, msg := errStatus(err)
				if status != c.status || !strings.Contains(msg, c.says) {
					t.Errorf("round %d: %d %q, want %d saying %q", round, status, msg, c.status, c.says)
				}
			}
		})
	}
}

// cutAfter gives n bytes of the file, then cuts the connection, then the
// rest.
type cutAfter struct {
	r    io.Reader
	n    int
	cut  func()
	done bool
}

func (c *cutAfter) Read(p []byte) (int, error) {
	if !c.done && c.n <= 0 {
		c.done = true
		c.cut()
	}
	if !c.done && len(p) > c.n {
		p = p[:c.n]
	}
	k, err := c.r.Read(p)
	c.n -= k
	return k, err
}

// TestAnSFTPWriteWhoseConnectionEnds: a write over SFTP whose connection
// ends midway says so in words, as a write through the helper does.
func TestAnSFTPWriteWhoseConnectionEnds(t *testing.T) {
	fs, run, _ := sftpFS(t)
	ctx := context.Background()
	if _, err := fs.Write(ctx, "first.txt", strings.NewReader("x"), 0, 0o644); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<19)
	src := &cutAfter{r: bytes.NewReader(big), n: 1 << 20, cut: func() { run.last.Load().Kill() }}
	_, err := fs.Write(ctx, "notes.txt", src, 0, 0o644)
	status, msg := errStatus(err)
	if status != 502 || !strings.Contains(msg, "The connection to Drop ended before the file was written.") {
		t.Errorf("%d %q, want 502 saying the connection to Drop ended", status, msg)
	}
}
