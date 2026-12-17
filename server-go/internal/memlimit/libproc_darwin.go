package memlimit

import (
	"syscall"
	"unsafe"
)

// procPidRusage calls libproc's proc_pid_rusage, which x/sys does not
// wrap, through libSystem as x/sys calls the rest of it, so the server
// stays free of cgo.
func procPidRusage(pid, flavor int, buf unsafe.Pointer) error {
	r, _, e := syscall_syscall(libc_proc_pid_rusage_trampoline_addr, uintptr(pid), uintptr(flavor), uintptr(buf))
	if int32(r) != 0 {
		if e != 0 {
			return e
		}
		return syscall.EINVAL
	}
	return nil
}

var libc_proc_pid_rusage_trampoline_addr uintptr

//go:cgo_import_dynamic libc_proc_pid_rusage proc_pid_rusage "/usr/lib/libSystem.B.dylib"

//go:linkname syscall_syscall syscall.syscall
func syscall_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)
