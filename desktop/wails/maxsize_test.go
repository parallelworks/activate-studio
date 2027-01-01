package main

import "testing"

// On Linux, Wails takes a maximum of 0 as the size of the monitor the window
// opened on, so the window could not be maximized past a 1280 x 800 screen it
// started on after a 1920 x 1080 one took its place. The shell names a
// maximum past any screen there, and leaves the other systems as they were.
func TestTheLinuxWindowIsNotCappedAtItsFirstScreen(t *testing.T) {
	w, h := windowMaxSize("linux")
	if w < 7680*2 || h < 4320*2 {
		t.Errorf("Linux maximum %d x %d: a window could not fill two 8K screens side by side", w, h)
	}
	if w < windowMinW || h < windowMinH {
		t.Errorf("Linux maximum %d x %d is below the minimum %d x %d", w, h, windowMinW, windowMinH)
	}
	for _, goos := range []string{"darwin", "windows"} {
		if w, h := windowMaxSize(goos); w != 0 || h != 0 {
			t.Errorf("%s maximum %d x %d, want none (0 x 0)", goos, w, h)
		}
	}
}
