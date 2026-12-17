package memlimit

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// studioJob is the job adopt put the server in, 0 for none.
var studioJob windows.Handle

// Job messages a job's completion port receives (winnt.h).
const (
	jobMsgNewProcess     = 6
	jobMsgJobMemoryLimit = 10
)

// associateCompletionPort is JOBOBJECT_ASSOCIATE_COMPLETION_PORT.
type associateCompletionPort struct {
	CompletionKey  uintptr
	CompletionPort windows.Handle
}

// adopt puts the server in a job whose memory the kernel caps at limit:
// every process the server starts joins it, whatever it does to its
// parent, and together they can never commit more than limit, which is
// the hard line no account-level setting gives on Linux or macOS. The
// Governor stops programs below that line (Govern), and a program the
// kernel refuses memory all the same is stopped whole and its owner told,
// as if the Governor had stopped it. It reports whether the line is set.
func adopt(ctx context.Context, limit uint64, log *slog.Logger) bool {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		log.Warn("memory limit: no job for the Studio; only the Governor keeps it to its limit", "err", err.Error())
		return false
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_JOB_MEMORY
	info.JobMemoryLimit = uintptr(limit)
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		log.Warn("memory limit: the Studio's job takes no memory limit; only the Governor keeps it to its limit", "err", err.Error())
		return false
	}
	port, err := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err == nil {
		acp := associateCompletionPort{CompletionPort: port}
		if _, err = windows.SetInformationJobObject(job, windows.JobObjectAssociateCompletionPortInformation, uintptr(unsafe.Pointer(&acp)), uint32(unsafe.Sizeof(acp))); err != nil {
			windows.CloseHandle(port)
			port = 0
		}
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		windows.CloseHandle(job)
		if port != 0 {
			windows.CloseHandle(port)
		}
		log.Warn("memory limit: the server cannot join a job; only the Governor keeps it to its limit", "err", err.Error())
		return false
	}
	studioJob = job
	jobMembers = func() map[int]bool { return members(job) }
	log.Info("memory limit: the server and what it starts run in a job the system caps", "limit", Bytes(limit))
	if port != 0 {
		go refusals(ctx, port, limit, log)
	}
	// The job lives as long as the server: its handle closes with it, and
	// the processes left in it keep running, as on Linux.
	return true
}

// refusals stops the program whose request for memory the job refused,
// with everything below it, and tells its owner, until ctx ends.
func refusals(ctx context.Context, port windows.Handle, limit uint64, log *slog.Logger) {
	defer windows.CloseHandle(port)
	self := windows.GetCurrentProcessId()
	for ctx.Err() == nil {
		var msg uint32
		var key uintptr
		var ov *windows.Overlapped
		if err := windows.GetQueuedCompletionStatus(port, &msg, &key, &ov, 500); err != nil {
			continue
		}
		if msg != jobMsgJobMemoryLimit {
			continue
		}
		// For this message the overlapped pointer is the process id.
		pid := int(uintptr(unsafe.Pointer(ov)))
		if pid == int(self) {
			log.Warn("memory limit: the system refused the server itself memory at the Studio's limit", "limit", Bytes(limit))
			continue
		}
		selfMem, below, ok := Snapshot(int(self))
		if !ok {
			continue
		}
		total := selfMem
		var hit *unit
		us := units(int(self), below)
		for i := range us {
			total += us[i].RSS
			for _, p := range us[i].Procs {
				if p.PID == pid {
					hit = &us[i]
				}
			}
		}
		if hit == nil || stop(*hit, owner()) != nil {
			continue
		}
		noteStop(Stop{PID: hit.PID, Name: hit.Name, Class: hit.Class, RSS: hit.RSS, Total: total, Limit: limit, At: time.Now()})
		log.Warn("memory limit: the system refused memory at the Studio's limit; stopped the program", "program", hit.Name, "class", hit.Class.String(), "pid", hit.PID, "rss", Bytes(hit.RSS), "studio", Bytes(total), "limit", Bytes(limit))
	}
}

// basicProcessIDList is JOBOBJECT_BASIC_PROCESS_ID_LIST, its ids following.
type basicProcessIDList struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIdsInList  uint32
}

// members is the processes in job.
func members(job windows.Handle) map[int]bool {
	n := 256
	for {
		buf := make([]byte, 8+n*int(unsafe.Sizeof(uintptr(0))))
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&buf[0])), uint32(len(buf)), nil)
		list := (*basicProcessIDList)(unsafe.Pointer(&buf[0]))
		if errors.Is(err, windows.ERROR_MORE_DATA) && int(list.NumberOfAssignedProcesses) > n {
			n = int(list.NumberOfAssignedProcesses) + 16
			continue
		}
		if err != nil {
			return nil
		}
		ids := unsafe.Slice((*uintptr)(unsafe.Pointer(&buf[8])), list.NumberOfProcessIdsInList)
		m := make(map[int]bool, len(ids))
		for _, id := range ids {
			m[int(id)] = true
		}
		return m
	}
}

// stop ends unit u: Windows has no process groups, so each process below
// the program, the program first.
func stop(u unit, uid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(u.PID))
	if err != nil {
		return err
	}
	err = windows.TerminateProcess(h, 1)
	windows.CloseHandle(h)
	if err != nil {
		return err
	}
	for _, p := range u.Procs {
		if p.PID == u.PID || p.UID == notOurs {
			continue
		}
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(p.PID)); err == nil {
			windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
	}
	return nil
}

// exited reports whether err says the process was already gone.
func exited(err error) bool { return errors.Is(err, windows.ERROR_INVALID_PARAMETER) }

// tender has nothing to wait for on Windows: a process's exit needs no
// one to wait for it.
func tender() func(int, []Proc, map[int]bool) { return func(int, []Proc, map[int]bool) {} }
