package main

// Windows ends a session by sending WM_QUERYENDSESSION, then WM_ENDSESSION,
// to every top-level window. A message-only window (HWND_MESSAGE) gets
// neither, so each process that has a part in the server's stop (the
// background server, and the window) makes a top-level window that is never
// shown, with a thread and a message loop of its own: the stop's wait then
// freezes neither the page nor anything Wails does, and a Wails update
// cannot take the messages away.
//
// At the query the window answers yes and sets a reason Windows shows while
// it waits (ShutdownBlockReasonCreate). The stop begins only at
// WM_ENDSESSION with wParam TRUE: another program can still cancel the
// sign-out after the query (WM_ENDSESSION FALSE), and a server stopped at
// the query would leave the person signed in with no Studio. The handler
// returns once the stop is done or the limit has passed, since Windows may
// end the process as soon as it returns; meanwhile it keeps the reason up to
// date with the server's stage.

import (
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sessionEnd is one process's part when the session ends.
type sessionEnd struct {
	// reason is the text Windows shows while it waits (sessionReason).
	reason func() string
	// end stops the server, or waits for its end, and returns when that is
	// done; the handler gives it sessionEndLimit at most.
	end func()
	// log takes a line for the server's log; nil: none.
	log func(string)
}

// sessionWatch is the hidden window of one sessionEnd.
type sessionWatch struct {
	hwnd uintptr
	s    sessionEnd
	done chan struct{}
}

// wmClose and wmDestroy, and the window calls it shares with the popup, are
// in popup_windows.go.
const (
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wsOverlapped      = 0x00000000
)

var (
	procGetMessageW                = user32.NewProc("GetMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procShutdownBlockReasonCreate  = user32.NewProc("ShutdownBlockReasonCreate")
	procShutdownBlockReasonDestroy = user32.NewProc("ShutdownBlockReasonDestroy")
	procShutdownBlockReasonQuery   = user32.NewProc("ShutdownBlockReasonQuery")
	procGetModuleHandleW           = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
	Private uint32
}

var (
	sessionClassOnce sync.Once
	sessionClassName *uint16
	sessionClassErr  error
	sessionProcPtr   = windows.NewCallback(sessionProc)
	sessionWatches   sync.Map // hwnd -> *sessionWatch
)

func registerSessionClass() {
	sessionClassName, _ = windows.UTF16PtrFromString("ActivateStudioSessionEnd")
	inst, _, _ := procGetModuleHandleW.Call(0)
	wc := wndClassEx{WndProc: sessionProcPtr, Instance: inst, ClassName: sessionClassName}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		sessionClassErr = fmt.Errorf("RegisterClassExW: %w", err)
	}
}

// watchSessionEnd makes the hidden window for s and runs its loop on a
// thread of its own until close.
func watchSessionEnd(s sessionEnd) (*sessionWatch, error) {
	sessionClassOnce.Do(registerSessionClass)
	if sessionClassErr != nil {
		return nil, sessionClassErr
	}
	w := &sessionWatch{s: s, done: make(chan struct{})}
	made := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer close(w.done)
		title, _ := windows.UTF16PtrFromString("ACTIVATE Studio")
		inst, _, _ := procGetModuleHandleW.Call(0)
		// Top-level (no parent), never shown: Windows sends the session's
		// messages to it all the same.
		hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(sessionClassName)), uintptr(unsafe.Pointer(title)),
			wsOverlapped, 0, 0, 0, 0, 0, 0, inst, 0)
		if hwnd == 0 {
			made <- fmt.Errorf("CreateWindowExW: %w", err)
			return
		}
		w.hwnd = hwnd
		sessionWatches.Store(hwnd, w)
		defer sessionWatches.Delete(hwnd)
		made <- nil
		var m winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	if err := <-made; err != nil {
		return nil, err
	}
	return w, nil
}

// close ends the window and its loop.
func (w *sessionWatch) close() {
	procPostMessageW.Call(w.hwnd, wmClose, 0, 0)
	<-w.done
}

func (w *sessionWatch) logf(format string, args ...any) {
	if w.s.log != nil {
		w.s.log(fmt.Sprintf(format, args...))
	}
}

func blockReason(hwnd uintptr, text string) {
	p, _ := windows.UTF16PtrFromString(text)
	procShutdownBlockReasonCreate.Call(hwnd, uintptr(unsafe.Pointer(p)))
}

// blockReasonOf is the reason set on hwnd, "" when none (the tests).
func blockReasonOf(hwnd uintptr) string {
	buf := make([]uint16, 512)
	n := uint32(len(buf))
	if r, _, _ := procShutdownBlockReasonQuery.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

func sessionProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	v, _ := sessionWatches.Load(hwnd)
	w, _ := v.(*sessionWatch)
	switch {
	case w != nil && msg == wmQueryEndSession:
		blockReason(hwnd, w.s.reason())
		w.logf("Windows asks whether the session may end; the server is stopped if it does")
		return 1
	case w != nil && msg == wmEndSession && wparam == 0:
		procShutdownBlockReasonDestroy.Call(hwnd)
		w.logf("the session goes on (its end was cancelled); the server keeps running")
		return 0
	case w != nil && msg == wmEndSession:
		w.logf("the session ends: the server's stop")
		w.endSession(hwnd)
		procShutdownBlockReasonDestroy.Call(hwnd)
		return 0
	case msg == wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

// endSession runs the stop and waits for it on the window's thread, which
// is the only one that may set the window's reason.
func (w *sessionWatch) endSession(hwnd uintptr) {
	done := make(chan struct{})
	go func() { w.s.end(); close(done) }()
	limit := time.NewTimer(sessionEndLimit)
	defer limit.Stop()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	last := ""
	for {
		select {
		case <-done:
			w.logf("the server's stop is done; the session may end")
			return
		case <-limit.C:
			w.logf("the server's stop took longer than %v; the session ends without waiting more", sessionEndLimit)
			return
		case <-tick.C:
			if r := w.s.reason(); r != last {
				blockReason(hwnd, r)
				last = r
			}
		}
	}
}

// shutDownFirst puts the background server before the window and the server
// in the order Windows ends programs at sign-out (SetProcessShutdownParameters:
// higher levels first; 0x280 is the default the window keeps, and the server
// takes 0x100, the lowest). The background server owns the server and stops
// it; the window then finds it gone.
func shutDownFirst() error {
	return windows.SetProcessShutdownParameters(shutdownLevelHost, 0)
}

const shutdownLevelHost = 0x300
