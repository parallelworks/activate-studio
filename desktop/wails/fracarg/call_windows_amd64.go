package fracarg

import (
	"math"
	"syscall"
)

func call(fn, first uintptr, second float64) uintptr {
	r, _, _ := syscall.SyscallN(fn, first, uintptr(math.Float64bits(second)))
	return r
}
