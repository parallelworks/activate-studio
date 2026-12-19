package main

// The menu bar (File, View, Help) in the page's colors when the page is
// dark. Windows draws a window's menu bar light whatever the theme, and
// offers no setting for it: the messages it sends before drawing it,
// WM_UAHDRAWMENU and WM_UAHDRAWMENUITEM, let a window draw it itself, as
// Notepad++ and Windows' own dark apps do. Its menus follow
// SetPreferredAppMode, uxtheme's (also undocumented) switch for them.
//
// A light page leaves all of it to Windows, which draws it light already.

import (
	"context"
	"sync"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	wmNcPaint         = 0x0085
	wmNcActivate      = 0x0086
	wmUahDrawMenu     = 0x0091
	wmUahDrawMenuItem = 0x0092
	objidMenu         = ^uintptr(2) // OBJID_MENU, -3
	odsSelected       = 0x0001
	odsGrayed         = 0x0002
	odsDisabled       = 0x0004
	odsHotlight       = 0x0040
	odsInactive       = 0x0080
	odsNoAccel        = 0x0100
	dtCenter          = 0x0001
	dtVCenter         = 0x0004
	dtSingleLine      = 0x0020
	dtHidePrefix      = 0x00100000
	miimString        = 0x0040
	bkTransparent     = 1
	appModeForceDark  = 2
	appModeForceLight = 3
)

var (
	gdi32                  = windows.NewLazySystemDLL("gdi32.dll")
	procCreateSolidBrush   = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procSetTextColor       = gdi32.NewProc("SetTextColor")
	procSetBkMode          = gdi32.NewProc("SetBkMode")
	procFillRect           = user32.NewProc("FillRect")
	procDrawTextW          = user32.NewProc("DrawTextW")
	procGetMenuBarInfo     = user32.NewProc("GetMenuBarInfo")
	procGetMenuItemInfoW   = user32.NewProc("GetMenuItemInfoW")
	procGetClientRect      = user32.NewProc("GetClientRect")
	procMapWindowPoints    = user32.NewProc("MapWindowPoints")
	procGetWindowDC        = user32.NewProc("GetWindowDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procDrawMenuBar        = user32.NewProc("DrawMenuBar")
	procGetWindowLongPtr   = user32.NewProc("GetWindowLongPtrW")
	menuBarProcPtr         = windows.NewCallback(menuBarProc)
	setPreferredAppMode    uintptr // uxtheme #135, Windows 10 1903 on
	flushMenuThemes        uintptr // uxtheme #136
	menuBarLoadUxthemeOnce sync.Once
)

// darkMenu is the main window's, read on its thread (the window procedure)
// and set by paintBar.
var darkMenu = struct {
	mu                sync.Mutex
	hwnd, orig        uintptr
	chrome            *edge.Chromium // the main window's web view, for focus
	dark              bool
	bg, hot           uintptr // brushes, while dark
	inkColor, grayInk int32   // COLORREF, while dark
}{}

type drawItemStruct struct {
	CtlType, CtlID, ItemID, ItemAction, ItemState uint32
	_                                             uint32
	HwndItem, HDC                                 uintptr
	RcItem                                        winRect
	ItemData                                      uintptr
}

type uahMenu struct {
	HMenu, HDC uintptr
	Flags      uint32
	_          uint32
}

type uahDrawMenuItem struct {
	Dis       drawItemStruct
	Um        uahMenu
	IPosition int32
}

type menuBarInfo struct {
	CbSize          uint32
	RcBar           winRect
	_               uint32
	HMenu, HwndMenu uintptr
	Flags           uint32
	_               uint32
}

type menuItemInfo struct {
	CbSize, FMask, FType, FState, WID uint32
	_                                 uint32
	HSubMenu, HbmpChecked, HbmpUnchk  uintptr
	DwItemData, DwTypeData            uintptr
	Cch                               uint32
	_                                 uint32
	HbmpItem                          uintptr
}

// attachMenuBar puts menuBarProc in front of the main window's procedure,
// on its thread, once.
func attachMenuBar(ctx context.Context) {
	hwnd, invoke, ok := wailsWindow(ctx)
	if !ok {
		return
	}
	invoke(func() {
		darkMenu.mu.Lock()
		if darkMenu.hwnd != 0 {
			darkMenu.mu.Unlock()
			return
		}
		// orig is set before the procedure is swapped in: the swap can
		// deliver a message to menuBarProc at once.
		darkMenu.orig, _, _ = procGetWindowLongPtr.Call(hwnd, gwlpWndProc)
		old, _, _ := procSetWindowLongPtr.Call(hwnd, gwlpWndProc, menuBarProcPtr)
		if old == 0 {
			darkMenu.orig = 0
			darkMenu.mu.Unlock()
			return
		}
		darkMenu.hwnd, darkMenu.orig = hwnd, old
		c, _ := fieldOf(ctx.Value("frontend"), "chromium")
		darkMenu.chrome, _ = c.(*edge.Chromium)
		darkMenu.mu.Unlock()
		// Unlocked: DrawMenuBar paints through menuBarProc, which takes the lock.
		procDrawMenuBar.Call(hwnd) // in the colors paintBar may have set already
	})
}

var procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")

// highContrast: a high contrast theme is on, whose colors are the person's
// to keep: the menu bar and the pop-ups' captions are left to Windows then,
// as Wails leaves the main caption (SPI_GETHIGHCONTRAST, HCF_HIGHCONTRASTON).
func highContrast() bool {
	hc := struct {
		size, flags uint32
		scheme      uintptr
	}{}
	hc.size = uint32(unsafe.Sizeof(hc))
	r, _, _ := procSystemParametersInfoW.Call(0x0042, uintptr(hc.size), uintptr(unsafe.Pointer(&hc)), 0)
	return r != 0 && hc.flags&0x1 != 0
}

// paintMenuBar takes the caption's colors: dark draws the bar itself, light
// leaves it to Windows, as does a high contrast theme. Runs on any goroutine.
func paintMenuBar(ctx context.Context, caption, text, dim int32, dark bool) {
	menuBarLoadUxthemeOnce.Do(loadUxtheme)
	if highContrast() {
		dark = false
	}
	set := func() {
		darkMenu.mu.Lock()
		for _, b := range []*uintptr{&darkMenu.bg, &darkMenu.hot} {
			if *b != 0 {
				procDeleteObject.Call(*b)
				*b = 0
			}
		}
		darkMenu.dark = dark
		if dark {
			darkMenu.bg, _, _ = procCreateSolidBrush.Call(uintptr(uint32(caption)))
			darkMenu.hot, _, _ = procCreateSolidBrush.Call(uintptr(uint32(lighten(caption, 0.12))))
			darkMenu.inkColor, darkMenu.grayInk = text, dim
		}
		hwnd := darkMenu.hwnd
		darkMenu.mu.Unlock()
		if setPreferredAppMode != 0 {
			mode := uintptr(appModeForceLight)
			if dark {
				mode = appModeForceDark
			}
			_, _, _ = syscall.SyscallN(setPreferredAppMode, mode)
			if flushMenuThemes != 0 {
				_, _, _ = syscall.SyscallN(flushMenuThemes)
			}
		}
		if hwnd != 0 {
			procDrawMenuBar.Call(hwnd)
		}
	}
	if ctx == nil || !onWindowThread(ctx, set) {
		set()
	}
}

func loadUxtheme() {
	h, err := windows.LoadLibraryEx("uxtheme.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return
	}
	// By ordinal: they have no names. Windows 10 1903 (build 18362) is the
	// first where #135 is SetPreferredAppMode; the app needs newer anyway.
	if windows.RtlGetVersion().BuildNumber < 18362 {
		return
	}
	setPreferredAppMode, _ = windows.GetProcAddressByOrdinal(h, 135)
	flushMenuThemes, _ = windows.GetProcAddressByOrdinal(h, 136)
}

// lighten moves a COLORREF a share of the way to white.
func lighten(c int32, by float64) int32 {
	ch := func(shift uint) int32 {
		v := float64((c >> shift) & 0xff)
		return int32(v+(255-v)*by+0.5) << shift
	}
	return ch(0) | ch(8) | ch(16)
}

func menuBarProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	darkMenu.mu.Lock()
	dark, orig, chrome := darkMenu.dark, darkMenu.orig, darkMenu.chrome
	bg, hot, ink, gray := darkMenu.bg, darkMenu.hot, darkMenu.inkColor, darkMenu.grayInk
	darkMenu.mu.Unlock()
	// Wails answers WM_SETFOCUS with the web view's MoveFocus and ends the
	// process when that fails (go-webview2's errorCallback calls os.Exit). It
	// can fail as a pop-up's web view closes and the window takes the focus
	// back, so the focus is given here and a failure only leaves it unmoved.
	if msg == wmSetFocus && chrome != nil {
		if ctl := chrome.GetController(); ctl != nil {
			_ = ctl.MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC)
		}
		return 0
	}
	if dark && bg != 0 {
		switch msg {
		case wmUahDrawMenu:
			// lparam is a pointer Windows owns for the call; read through
			// its address so vet sees no uintptr turned into a pointer.
			um := *(**uahMenu)(unsafe.Pointer(&lparam))
			if r, ok := menuBarRect(hwnd); ok {
				procFillRect.Call(um.HDC, uintptr(unsafe.Pointer(&r)), bg)
			}
			return 0
		case wmUahDrawMenuItem:
			drawMenuItem(*(**uahDrawMenuItem)(unsafe.Pointer(&lparam)), bg, hot, ink, gray)
			return 0
		case wmNcPaint, wmNcActivate:
			r, _, _ := procCallWindowProc.Call(orig, hwnd, msg, wparam, lparam)
			coverMenuLine(hwnd, bg)
			return r
		}
	}
	r, _, _ := procCallWindowProc.Call(orig, hwnd, msg, wparam, lparam)
	return r
}

// menuBarRect is the bar in the window's own coordinates, where the menu's
// device context draws.
func menuBarRect(hwnd uintptr) (winRect, bool) {
	mbi := menuBarInfo{CbSize: uint32(unsafe.Sizeof(menuBarInfo{}))}
	if ok, _, _ := procGetMenuBarInfo.Call(hwnd, objidMenu, 0, uintptr(unsafe.Pointer(&mbi))); ok == 0 {
		return winRect{}, false
	}
	var w winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&w)))
	r := mbi.RcBar
	r.Left -= w.Left
	r.Right -= w.Left
	r.Top -= w.Top
	r.Bottom -= w.Top
	return r, true
}

func drawMenuItem(it *uahDrawMenuItem, bg, hot uintptr, ink, gray int32) {
	buf := make([]uint16, 256)
	mii := menuItemInfo{FMask: miimString, DwTypeData: uintptr(unsafe.Pointer(&buf[0])), Cch: uint32(len(buf) - 1)}
	mii.CbSize = uint32(unsafe.Sizeof(mii))
	procGetMenuItemInfoW.Call(it.Um.HMenu, uintptr(it.IPosition), 1, uintptr(unsafe.Pointer(&mii)))
	state := it.Dis.ItemState
	brush, color := bg, ink
	if state&(odsHotlight|odsSelected) != 0 {
		brush = hot
	}
	if state&(odsInactive|odsGrayed|odsDisabled) != 0 {
		color = gray
	}
	flags := uintptr(dtCenter | dtVCenter | dtSingleLine)
	if state&odsNoAccel != 0 {
		flags |= dtHidePrefix
	}
	hdc := it.Dis.HDC
	r := it.Dis.RcItem
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), brush)
	procSetBkMode.Call(hdc, bkTransparent)
	procSetTextColor.Call(hdc, uintptr(uint32(color)))
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&buf[0])), uintptr(mii.Cch), uintptr(unsafe.Pointer(&r)), flags)
}

// coverMenuLine paints over the one-pixel light line Windows draws under
// the menu bar, outside what WM_UAHDRAWMENU covers.
func coverMenuLine(hwnd, bg uintptr) {
	var client, w winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
	procMapWindowPoints.Call(hwnd, 0, uintptr(unsafe.Pointer(&client)), 2)
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&w)))
	line := winRect{Left: client.Left - w.Left, Right: client.Right - w.Left, Top: client.Top - w.Top - 1, Bottom: client.Top - w.Top}
	hdc, _, _ := procGetWindowDC.Call(hwnd)
	if hdc == 0 {
		return
	}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&line)), bg)
	procReleaseDC.Call(hwnd, hdc)
}
