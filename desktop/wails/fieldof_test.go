package main

import "testing"

// What zoom_windows.go reaches in Wails' Windows frontend, on a stand-in
// with the same shape: unexported pointer fields, one of them a window whose
// Invoke comes from a type it embeds, as Wails' Window gets it from winc.
type fakeControl struct{ ran int }

func (c *fakeControl) Invoke(f func()) bool { f(); c.ran++; return true }

type fakeWindow struct {
	fakeControl
	title string
}

type fakeView struct{ zoom float64 }

type fakeFrontend struct {
	chromium   *fakeView
	mainWindow *fakeWindow
	other      int
}

func TestFieldOf(t *testing.T) {
	view, win := &fakeView{}, &fakeWindow{title: "x"}
	fe := &fakeFrontend{chromium: view, mainWindow: win}
	c, ok := fieldOf(fe, "chromium")
	if got, _ := c.(*fakeView); !ok || got != view {
		t.Fatalf("chromium: %v %v", c, ok)
	}
	w, _ := fieldOf(fe, "mainWindow")
	inv, ok := w.(interface{ Invoke(func()) bool })
	if !ok {
		t.Fatalf("mainWindow %T has no Invoke", w)
	}
	inv.Invoke(func() { view.zoom = 1.5 })
	if view.zoom != 1.5 || win.ran != 1 {
		t.Errorf("Invoke did not run on the frontend's own window: zoom %v, ran %d", view.zoom, win.ran)
	}
	// A field that is nil, one that is missing, and what is no struct pointer.
	if v, ok := fieldOf(&fakeFrontend{}, "chromium"); v != nil || !ok {
		t.Errorf("nil field: %v %v", v, ok)
	}
	for _, v := range []any{nil, fakeFrontend{}, (*fakeFrontend)(nil), 3} {
		if got, ok := fieldOf(v, "chromium"); got != nil || ok {
			t.Errorf("fieldOf(%T): %v %v", v, got, ok)
		}
	}
	if _, ok := fieldOf(fe, "missing"); ok {
		t.Error("a missing field was found")
	}
	if v, _ := fieldOf(fe, "other"); v != 0 {
		t.Errorf("other: %v", v)
	}
}
