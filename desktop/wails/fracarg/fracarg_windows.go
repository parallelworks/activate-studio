// Package fracarg calls a Windows function that takes a fraction (a double)
// as its second argument, as the WebView2 controller's put_ZoomFactor does.
//
// Go's syscall passes every argument as a whole number. On x64 it copies the
// first four into the floating point registers too, where Windows looks for a
// fraction. On ARM it does not (asmstdcall in Go's asm_windows_arm64.s), so
// the function called reads whatever the last computation left in that
// register. That was most often the same number, since Go's own calls pass it
// there, and now and then another: the window opened at another zoom, or
// Windows refused the number and go-webview2 ended the process.
package fracarg

// Call calls fn(first, second) and returns its result.
func Call(fn, first uintptr, second float64) uintptr { return call(fn, first, second) }
