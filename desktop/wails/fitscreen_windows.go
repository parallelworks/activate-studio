//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// The work area of the monitor the window opens on: the screen less the
// taskbar, in logical pixels (96 dpi), which is what Wails' window calls take.
// Wails' own ScreenGetAll reports a size for the wrong surface under a remote
// desktop session, so the fit reads the monitor itself.

type fitRect struct {
	Left, Top, Right, Bottom int32
}

type fitMonitorInfo struct {
	Size    uint32
	Monitor fitRect
	Work    fitRect
	Flags   uint32
}

var (
	fitUser32           = windows.NewLazySystemDLL("user32.dll")
	fitMonitorFromPoint = fitUser32.NewProc("MonitorFromPoint")
	fitGetMonitorInfoW  = fitUser32.NewProc("GetMonitorInfoW")
	fitGetDpiForSystem  = fitUser32.NewProc("GetDpiForSystem")
)

func workArea() (x, y, w, h int, ok bool) {
	// The primary monitor's work area. MonitorFromPoint with
	// MONITOR_DEFAULTTOPRIMARY answers the primary for any point it cannot
	// attribute, so the origin is enough.
	var pt struct{ X, Y int32 }
	mon, _, _ := fitMonitorFromPoint.Call(uintptr(unsafe.Pointer(&pt)), 1)
	if mon == 0 {
		return 0, 0, 0, 0, false
	}
	mi := fitMonitorInfo{Size: uint32(unsafe.Sizeof(fitMonitorInfo{}))}
	if r, _, _ := fitGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); r == 0 {
		return 0, 0, 0, 0, false
	}
	dpi := uintptr(96)
	if err := fitGetDpiForSystem.Find(); err == nil {
		if d, _, _ := fitGetDpiForSystem.Call(); d > 0 {
			dpi = d
		}
	}
	scale := func(v int32) int { return int(int64(v) * 96 / int64(dpi)) }
	return scale(mi.Work.Left), scale(mi.Work.Top),
		scale(mi.Work.Right - mi.Work.Left), scale(mi.Work.Bottom - mi.Work.Top), true
}
