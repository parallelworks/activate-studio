package main

// The window's place as the Windows window keeps it between launches
// (window_windows.go): run\window-place holds the normal position, in
// Windows' workspace coordinates and the monitor's pixels, and whether the
// window was maximized.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type winRect struct{ Left, Top, Right, Bottom int32 }

func placeFile(dataDir string) string { return filepath.Join(dataDir, "run", "window-place") }

// place is a saved window place.
type place struct {
	Normal    winRect
	Maximized bool
}

func (p place) String() string {
	max := 0
	if p.Maximized {
		max = 1
	}
	return fmt.Sprintf("%d %d %d %d %d\n", p.Normal.Left, p.Normal.Top, p.Normal.Right, p.Normal.Bottom, max)
}

// parsePlace reads a saved place; false for none, or one with no size.
func parsePlace(s string) (place, bool) {
	var p place
	var max int
	if n, _ := fmt.Sscan(strings.TrimSpace(s), &p.Normal.Left, &p.Normal.Top, &p.Normal.Right, &p.Normal.Bottom, &max); n != 5 {
		return place{}, false
	}
	if p.Normal.Right-p.Normal.Left < 100 || p.Normal.Bottom-p.Normal.Top < 100 {
		return place{}, false
	}
	p.Maximized = max == 1
	return p, true
}

func readPlace(dataDir string) (place, bool) {
	b, err := os.ReadFile(placeFile(dataDir))
	if err != nil {
		return place{}, false
	}
	return parsePlace(string(b))
}

// shift is r moved by dx, dy.
func (r winRect) shift(dx, dy int32) winRect {
	return winRect{r.Left + dx, r.Top + dy, r.Right + dx, r.Bottom + dy}
}

// pulledInto is r moved, and shrunk where it is larger, so all of it is in
// work: a saved place partly off the monitor it is on (a monitor that got
// smaller or changed its scale) comes back onto it, not onto another one.
func pulledInto(r, work winRect) winRect {
	w, h := min(r.Right-r.Left, work.Right-work.Left), min(r.Bottom-r.Top, work.Bottom-work.Top)
	left := min(max(r.Left, work.Left), work.Right-w)
	top := min(max(r.Top, work.Top), work.Bottom-h)
	return winRect{left, top, left + w, top + h}
}

// centredIn is r, its size kept, centred in work, or at work's top left
// where it is the larger: a saved place whose title bar is on no monitor any
// more (a monitor unplugged, a laptop undocked) opens there instead, on the
// monitor nearest to it (then pulledInto it, if it is the larger).
func centredIn(r, work winRect) winRect {
	w, h := r.Right-r.Left, r.Bottom-r.Top
	left := work.Left + max(0, (work.Right-work.Left-w)/2)
	top := work.Top + max(0, (work.Bottom-work.Top-h)/2)
	return winRect{left, top, left + w, top + h}
}
