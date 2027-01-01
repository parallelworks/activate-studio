package fracarg

import (
	"math"
	"syscall"
)

// trampolineAddr is the address of trampoline (call_windows_arm64.s).
var trampolineAddr uintptr

func call(fn, first uintptr, second float64) uintptr {
	r, _, _ := syscall.SyscallN(trampolineAddr, first, uintptr(math.Float64bits(second)), fn)
	return r
}
