//go:build windows

package terminal

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readUntil reads what the console draws until it holds want, for up to 30 s.
func readUntil(t *testing.T, p ptyProc, want string) string {
	t.Helper()
	got := make(chan string, 1)
	var buf bytes.Buffer
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := p.Read(b)
			buf.Write(b[:n])
			if strings.Contains(buf.String(), want) || err != nil {
				got <- buf.String()
				return
			}
		}
	}()
	select {
	case s := <-got:
		if !strings.Contains(s, want) {
			t.Fatalf("the console ended without %q: %q", want, s)
		}
		return s
	case <-time.After(30 * time.Second):
		t.Fatalf("no %q from the console in 30 s", want)
		return ""
	}
}

// A shell on a pseudo console, typed into as the page types: it reads the
// keys, its output comes back as terminal bytes, a resize is taken, and its
// exit status is the program's.
func TestConPTYRunsATypedCommand(t *testing.T) {
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/q", "/k", "prompt $g")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "STUDIO_CONPTY_TEST=typed-into-the-console")
	p, err := startPTY(withTerm(cmd), winsize{Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Resize(winsize{Cols: 120, Rows: 40}); err != nil {
		t.Errorf("resize: %v", err)
	}
	if _, err := p.Write([]byte("echo %STUDIO_CONPTY_TEST%\r")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, p, "typed-into-the-console")
	if _, err := p.Write([]byte("exit 7\r")); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { done <- p.Wait() }()
	select {
	case code := <-done:
		if code != 7 {
			t.Errorf("exit status %d, want 7", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the shell did not end after exit")
	}
}

// Closing the console, as a page that goes away does, ends the program.
func TestConPTYCloseEndsTheProgram(t *testing.T) {
	p, err := startPTY(localShell(), winsize{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { done <- p.Wait() }()
	_ = p.Close()
	p.Kill()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the shell outlived its console")
	}
}

// Resizes as the console closes, as a pane resized while its shell exits:
// none reaches a console Close has freed, and one after it does nothing.
func TestConPTYResizeWhileClosing(t *testing.T) {
	for i := 0; i < 20; i++ {
		p, err := startPTY(localShell(), winsize{Cols: 80, Rows: 24})
		if err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		resized := make(chan struct{})
		go func() {
			defer close(resized)
			for n := 0; ; n++ {
				select {
				case <-stop:
					return
				default:
				}
				_ = p.Resize(winsize{Cols: uint16(80 + n%40), Rows: 24})
			}
		}()
		_ = p.Close()
		p.Kill()
		_ = p.Wait()
		close(stop)
		<-resized
		if err := p.Resize(winsize{Cols: 100, Rows: 30}); err != nil {
			t.Fatalf("a resize after close: %v", err)
		}
	}
}

func TestEnvBlock(t *testing.T) {
	b := envBlock([]string{"A=1", "B=\x00x", "C=ü"})
	want := []uint16{'A', '=', '1', 0, 'C', '=', 'ü', 0, 0}
	if len(b) != len(want) {
		t.Fatalf("%v", b)
	}
	for i := range want {
		if b[i] != want[i] {
			t.Fatalf("%v, want %v", b, want)
		}
	}
	if b := envBlock(nil); len(b) != 2 || b[0] != 0 || b[1] != 0 {
		t.Errorf("empty: %v", b)
	}
}
