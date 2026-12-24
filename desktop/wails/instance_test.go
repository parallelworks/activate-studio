package main

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// One shell per data folder: a second launch shows the first's window, and
// once the first has gone (its lock dropped while the second waited, as
// Windows can take a moment to drop it) the second becomes the first.
// Where there are no Unix-domain sockets (Wine), the first still opens and
// holds the folder, and the second says the first did not answer.
func TestOneShellPerDataFolder(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	data := t.TempDir()
	shown := make(chan struct{}, 4)
	first, other, err := acquireInstance(data, func() { shown <- struct{}{} })
	if err != nil || other || first == nil {
		t.Fatalf("first: %v %v %v", first, other, err)
	}
	if first.sock == nil {
		second, other, err := acquireInstance(data, func() {})
		if second != nil || other || err == nil || !strings.Contains(err.Error(), "did not answer") {
			t.Fatalf("second, with no socket to reach the first: %v %v %v", second, other, err)
		}
		first.Release()
		t.Skip("no Unix-domain sockets here: the bring-forward is not tested")
	}
	second, other, err := acquireInstance(data, func() {})
	if err != nil || !other || second != nil {
		t.Fatalf("second while the first runs: %v %v %v", second, other, err)
	}
	select {
	case <-shown:
	case <-time.After(5 * time.Second):
		t.Fatal("the first was not asked to show its window")
	}

	// The first stops answering but keeps its lock a moment longer.
	_ = first.sock.Close()
	go func() {
		time.Sleep(500 * time.Millisecond)
		first.Release()
	}()
	third, other, err := acquireInstance(data, func() {})
	if err != nil || other || third == nil {
		t.Fatalf("after the first went: %v %v %v", third, other, err)
	}
	third.Release()
}

// A shell whose window has closed holds the folder until its process ends.
// A launch in that time is not told that the gone window was brought
// forward: it waits for the shell to end and becomes the first, and where
// the shell does not end it says so.
func TestALaunchWhileTheWindowClosesWaitsAndOpens(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	data := t.TempDir()
	shown := make(chan struct{}, 4)
	first, _, err := acquireInstance(data, func() { shown <- struct{}{} })
	if err != nil || first == nil {
		t.Fatalf("first: %v %v", first, err)
	}
	if first.sock == nil {
		first.Release()
		t.Skip("no Unix-domain sockets here")
	}
	first.MarkClosing()
	start := time.Now()
	go func() {
		time.Sleep(700 * time.Millisecond)
		first.Release()
	}()
	second, other, err := acquireInstance(data, func() {})
	if err != nil || other || second == nil {
		t.Fatalf("a launch while the first closes: %v %v %v", second, other, err)
	}
	if waited := time.Since(start); waited < 600*time.Millisecond {
		t.Fatalf("the launch opened after %v, while the first still held the folder", waited)
	}
	select {
	case <-shown:
		t.Fatal("the closing shell was asked to show its window")
	default:
	}

	// Two launches while the second closes, as a double click: one opens,
	// and the other finds that one's window, not the closing message.
	second.MarkClosing()
	type got struct {
		inst  *instance
		other bool
		err   error
	}
	results := make(chan got, 2)
	for n := 0; n < 2; n++ {
		go func() {
			i, o, e := acquireInstance(data, func() {})
			results <- got{i, o, e}
		}()
	}
	time.Sleep(500 * time.Millisecond)
	second.Release()
	var opened *instance
	for n := 0; n < 2; n++ {
		select {
		case r := <-results:
			switch {
			case r.err != nil:
				t.Fatalf("a launch of the double click: %v", r.err)
			case r.inst != nil && opened == nil:
				opened = r.inst
			case r.inst != nil || !r.other:
				t.Fatalf("a launch of the double click opened a second window: %v %v", r.inst, r.other)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a launch of the double click still waits after the first opened")
		}
	}
	if opened == nil {
		t.Fatal("neither launch of the double click opened")
	}
	second = opened

	// The second is closing too, and does not end in time.
	second.MarkClosing()
	defer second.Release()
	was := closingWait
	closingWait = 300 * time.Millisecond
	defer func() { closingWait = was }()
	third, other, err := acquireInstance(data, func() {})
	if third != nil || other || err != errClosing {
		t.Fatalf("a launch while a shell that does not end holds the folder: %v %v %v", third, other, err)
	}
}

// A shell that holds the folder and takes a launch's request, but neither
// answers nor ends the connection, is stuck: the launch says so in words
// rather than that its window was brought forward.
func TestALaunchSaysWhenTheShellThereIsStuck(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("macOS and Windows take a shell that does not answer as shown, as before")
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(data, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(data, "run", "shell.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil || !lockFile(f) {
		t.Fatalf("the stuck shell's lock: %v", err)
	}
	defer f.Close()
	l, err := net.Listen("unix", socketPath(data))
	if err != nil {
		t.Skip("no Unix-domain sockets here")
	}
	defer l.Close()
	held := make(chan net.Conn, 1)
	go func() {
		if c, err := l.Accept(); err == nil {
			held <- c
		}
	}()
	was := answerWait
	answerWait = 300 * time.Millisecond
	defer func() { answerWait = was }()
	inst, other, err := acquireInstance(data, func() {})
	if inst != nil || other || err != errStuck {
		t.Fatalf("a launch while a stuck shell holds the folder: %v %v %v", inst, other, err)
	}
	(<-held).Close()
}
