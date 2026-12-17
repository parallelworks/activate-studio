package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPlaceRoundTrip(t *testing.T) {
	data := t.TempDir()
	if _, ok := readPlace(data); ok {
		t.Fatal("a place with no file")
	}
	want := place{Normal: winRect{Left: -1200, Top: 40, Right: -100, Bottom: 840}, Maximized: true}
	if err := os.MkdirAll(filepath.Join(data, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(placeFile(data), []byte(want.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := readPlace(data)
	if !ok || got != want {
		t.Fatalf("%+v %v, want %+v", got, ok, want)
	}
	for _, bad := range []string{"", "1 2 3", "0 0 50 900 0", "0 0 900 50 0", "a b c d e"} {
		if p, ok := parsePlace(bad); ok {
			t.Errorf("parsePlace(%q) = %+v", bad, p)
		}
	}
	if p, ok := parsePlace("10 20 810 620 0\n"); !ok || p.Maximized || p.Normal != (winRect{10, 20, 810, 620}) {
		t.Errorf("%+v %v", p, ok)
	}
}

// What window_windows.go and titlebar_windows.go reach in Wails' frontend,
// on a stand-in of the same shape (fieldof_test.go): the window's handle and
// its Invoke.
type fakeHandleWindow struct {
	fakeControl
	hwnd uintptr
}

func (w *fakeHandleWindow) Handle() uintptr { return w.hwnd }

type fakeHandleFrontend struct{ mainWindow *fakeHandleWindow }

func TestWailsWindow(t *testing.T) {
	win := &fakeHandleWindow{hwnd: 0x1234}
	ctx := context.WithValue(context.Background(), "frontend", &fakeHandleFrontend{mainWindow: win})
	h, invoke, ok := wailsWindow(ctx)
	if !ok || h != 0x1234 || invoke == nil {
		t.Fatalf("%#x %v", h, ok)
	}
	ran := false
	if !onWindowThreadWait(ctx, func() { ran = true }) || !ran || win.ran != 1 {
		t.Errorf("ran %v, invoked %d", ran, win.ran)
	}
	// No frontend, or a window without a handle: nothing runs.
	for _, c := range []context.Context{nil, context.Background(), context.WithValue(context.Background(), "frontend", &fakeFrontend{mainWindow: &fakeWindow{}})} {
		if onWindowThread(c, func() { t.Error("ran") }) {
			t.Error("reached a window")
		}
	}
}

func TestSetFieldNil(t *testing.T) {
	state := 1
	type chromium struct {
		globalPermission *int
		permissions      map[int]int
		count            int
	}
	c := &chromium{globalPermission: &state, permissions: map[int]int{1: 1}}
	if !setFieldNil(c, "globalPermission") || c.globalPermission != nil {
		t.Error("globalPermission not cleared")
	}
	if c.permissions == nil {
		t.Error("another field changed")
	}
	if setFieldNil(c, "count") || setFieldNil(c, "missing") || setFieldNil(*c, "permissions") || setFieldNil(nil, "x") {
		t.Error("cleared what it must not")
	}
}

func TestBarColors(t *testing.T) {
	// The dark theme's ground: white ink, dimmed toward the bar.
	caption, text, dim, dark := barColors("#0f1216")
	if caption != 0x16120f || text != 0xffffff || !dark {
		t.Errorf("dark: %#06x %#06x %v", caption, text, dark)
	}
	if dim != 0xa2a09f {
		t.Errorf("dark inactive text %#06x", dim)
	}
	// The light theme's ground: dark ink.
	caption, text, _, dark = barColors("#f3f4f6")
	if caption != 0xf6f4f3 || text != 0x1a1a1a || dark {
		t.Errorf("light: %#06x %#06x %v", caption, text, dark)
	}
}

// A place left on a monitor that is gone opens centred on the nearest one,
// its size kept; one larger than the work area starts at its top left.
func TestCentredIn(t *testing.T) {
	work := winRect{0, 0, 1440, 860}
	if got, want := centredIn(winRect{2000, 300, 3400, 1200}, work), (winRect{20, 0, 1420, 900}); got != want {
		t.Errorf("larger than tall: got %v, want %v", got, want)
	}
	if got, want := centredIn(winRect{2000, 300, 2800, 900}, work), (winRect{320, 130, 1120, 730}); got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	second := winRect{-1920, 40, 0, 1080}
	if got, want := centredIn(winRect{0, 0, 2400, 600}, second), (winRect{-1920, 260, 480, 860}); got != want {
		t.Errorf("wider than the work area: got %v, want %v", got, want)
	}
	if got, want := (winRect{1, 2, 3, 4}).shift(10, -2), (winRect{11, 0, 13, 2}); got != want {
		t.Errorf("shift: got %v, want %v", got, want)
	}
}

// A place partly off its monitor comes back wholly onto it, shrunk where it
// is the larger, and stays on that monitor.
func TestPulledInto(t *testing.T) {
	work := winRect{1920, 0, 3840, 1040}
	for _, c := range []struct{ in, want winRect }{
		{winRect{2000, 100, 2800, 700}, winRect{2000, 100, 2800, 700}},
		{winRect{3500, 900, 4300, 1500}, winRect{3040, 440, 3840, 1040}},
		{winRect{1800, -20, 2600, 580}, winRect{1920, 0, 2720, 600}},
		{winRect{1900, 0, 4000, 1200}, winRect{1920, 0, 3840, 1040}},
	} {
		if got := pulledInto(c.in, work); got != c.want {
			t.Errorf("pulledInto(%v): got %v, want %v", c.in, got, c.want)
		}
	}
}
