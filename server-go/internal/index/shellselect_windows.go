package index

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32                        = windows.NewLazySystemDLL("shell32.dll")
	ole32                          = windows.NewLazySystemDLL("ole32.dll")
	procILCreateFromPathW          = shell32.NewProc("ILCreateFromPathW")
	procILFree                     = shell32.NewProc("ILFree")
	procSHOpenFolderAndSelectItems = shell32.NewProc("SHOpenFolderAndSelectItems")
	procCoInitializeEx             = ole32.NewProc("CoInitializeEx")
	procCoUninitialize             = ole32.NewProc("CoUninitialize")
)

// shellSelect opens the folder holding path in Explorer with the file
// selected, through the shell's own call for it. explorer.exe /select, only
// puts the focus on the file on Windows 11's Explorer: nothing is selected,
// where the Finder's reveal on a Mac selects it.
func shellSelect(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// COINIT_APARTMENTTHREADED; S_FALSE (already set up) is fine too.
	if hr, _, _ := procCoInitializeEx.Call(0, 0x2); int32(hr) >= 0 {
		defer procCoUninitialize.Call()
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	pidl, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(p)))
	if pidl == 0 {
		return fmt.Errorf("the shell cannot find %s", path)
	}
	defer procILFree.Call(pidl)
	// One item, given as the full path of the file: the shell opens its
	// parent and selects it.
	if hr, _, _ := procSHOpenFolderAndSelectItems.Call(pidl, 0, 0, 0); int32(hr) < 0 {
		return fmt.Errorf("SHOpenFolderAndSelectItems: 0x%08x", uint32(hr))
	}
	return nil
}
