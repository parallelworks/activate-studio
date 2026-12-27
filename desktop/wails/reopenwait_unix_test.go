//go:build !windows

package main

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The launch a Reopen starts waits for the old window's process with the
// small window after noticeAfter, and takes it away once that ends.
func TestTheReopenedLaunchShowsTheSmallWindowWhileItWaits(t *testing.T) {
	shortNotice(t, 200*time.Millisecond)
	old := exec.Command("sleep", "30")
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { old.Wait(); close(ended) }()
	go func() { time.Sleep(700 * time.Millisecond); old.Process.Kill() }()
	f := &fakeNotice{}
	was := noticeWindowFor
	noticeWindowFor = func() noticeWindow { return f }
	defer func() { noticeWindowFor = was }()
	t0 := time.Now()
	// The old process is reaped by its Wait above; a zombie would count as
	// running until then, as one another parent reaps does.
	waitForPID(strconv.Itoa(old.Process.Pid), t.TempDir())
	<-ended
	if took := time.Since(t0); took > 5*time.Second {
		t.Errorf("waited %v", took)
	}
	did, texts := f.got()
	if strings.Join(did, " ") != "open show close" {
		t.Errorf("the small window: %v", did)
	}
	if len(texts) != 1 || texts[0] != "ACTIVATE Studio is still closing its last window.\n\nWaiting for the last window to close." {
		t.Errorf("it said %q", texts)
	}
}
