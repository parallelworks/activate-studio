package memlimit

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// studioJob is the job adopt runs what the server starts in, 0 for none.
var studioJob windows.Handle

// capped is the hard line retune last gave studioJob.
var capped atomic.Uint64

// nudge wakes the Governor the moment the programs pass its line, which
// the job reports, before the system's own line refuses one of them.
var nudge = make(chan struct{}, 1)

// noted is set once the job reported its programs past the line; the
// report is then set again on the Governor's next look (retune), at most
// as often as it looks.
var noted atomic.Bool

// Job messages a job's completion port receives (winnt.h), and the keys
// adopt tells its two jobs apart by.
const (
	jobMsgNewProcess        = 6
	jobMsgJobMemoryLimit    = 10
	jobMsgNotificationLimit = 11

	jobObjectNotificationLimitInformation = 12

	keyServer   = 1
	keyPrograms = 2
)

// associateCompletionPort is JOBOBJECT_ASSOCIATE_COMPLETION_PORT.
type associateCompletionPort struct {
	CompletionKey  uintptr
	CompletionPort windows.Handle
}

// leastCap is the smallest hard line retune gives the programs, so a
// server that outgrew the whole limit still leaves them room to start.
const leastCap = 64 << 20

// adopt runs every process the server starts in a job whose memory the
// system caps: together they can never commit more than the limit leaves
// after the server (retune), whatever they do to their parents, which is
// the hard line no account-level setting gives on Linux or macOS. The
// server itself stays out of that job, so the system never refuses the
// server memory for what its programs hold. It sits in a job of its own
// with no limit, which reports each process started below it at once;
// adopt moves each into the capped job, the processes they start included.
// The Governor stops programs below the line (Govern), and a program the
// system refuses memory all the same is stopped whole and its owner told,
// as if the Governor had stopped it. It reports whether the line is set.
func adopt(ctx context.Context, limit uint64, log *slog.Logger) bool {
	fail := func(what string, err error) bool {
		log.Warn("memory limit: "+what+"; only the Governor keeps the Studio to its limit", "err", err.Error())
		return false
	}
	port, err := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err != nil {
		return fail("no completion port for the Studio's jobs", err)
	}
	newJob := func(key uintptr) (windows.Handle, error) {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return 0, err
		}
		acp := associateCompletionPort{CompletionKey: key, CompletionPort: port}
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectAssociateCompletionPortInformation, uintptr(unsafe.Pointer(&acp)), uint32(unsafe.Sizeof(acp))); err != nil {
			windows.CloseHandle(job)
			return 0, err
		}
		return job, nil
	}
	programs, err := newJob(keyPrograms)
	if err != nil {
		windows.CloseHandle(port)
		return fail("no job for the Studio's programs", err)
	}
	if err := setCap(programs, max(leastCap, limit-SelfRSS())); err != nil {
		windows.CloseHandle(programs)
		windows.CloseHandle(port)
		return fail("the Studio's programs' job takes no memory limit", err)
	}
	server, err := newJob(keyServer)
	if err == nil {
		err = windows.AssignProcessToJobObject(server, windows.CurrentProcess())
	}
	if err != nil {
		windows.CloseHandle(programs)
		windows.CloseHandle(port)
		if server != 0 {
			windows.CloseHandle(server)
		}
		return fail("the server cannot join a job", err)
	}
	studioJob = programs
	jobMembers = func() map[int]bool { return members(server) }
	log.Info("memory limit: what the server starts runs in a job the system caps", "limit", Bytes(limit))
	go messages(ctx, port, programs, limit, log)
	// The jobs live as long as the server: their handles close with it, and
	// the processes left in them keep running, as on Linux.
	return true
}

// notificationLimit is JOBOBJECT_NOTIFICATION_LIMIT_INFORMATION.
type notificationLimit struct {
	IoReadBytesLimit, IoWriteBytesLimit uint64
	PerJobUserTimeLimit                 int64
	JobMemoryLimit                      uint64
	RateControlTolerance                int32
	RateControlToleranceInterval        int32
	LimitFlags                          uint32
}

// setCap gives job a hard line of n bytes, and asks it to report when its
// programs pass the Governor's line, an eighth below.
func setCap(job windows.Handle, n uint64) error {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_JOB_MEMORY
	info.JobMemoryLimit = uintptr(n)
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		return err
	}
	capped.Store(n)
	// Without the report the Governor still looks ten times a second near
	// the line.
	note := notificationLimit{JobMemoryLimit: n - n/8, RateControlTolerance: 1, RateControlToleranceInterval: 1, LimitFlags: windows.JOB_OBJECT_LIMIT_JOB_MEMORY}
	windows.SetInformationJobObject(job, jobObjectNotificationLimitInformation, uintptr(unsafe.Pointer(&note)), uint32(unsafe.Sizeof(note)))
	return nil
}

// retune moves the programs' hard line to what the limit leaves after the
// server, as the server grows and shrinks, so the server and its programs
// together stay within the limit. A line under what the programs already
// hold refuses them more, not the server.
func retune(limit, server uint64) {
	if studioJob == 0 {
		return
	}
	n := leastCap
	if server+leastCap < limit {
		n = int(limit - server)
	}
	if d := int64(n) - int64(capped.Load()); d > 8<<20 || d < -8<<20 || noted.Swap(false) {
		setCap(studioJob, uint64(n))
	}
}

// messages reads the jobs' completion port until ctx ends: each process
// started below the server moves into the programs' job, and the program
// whose request for memory that job refused is stopped, with everything
// below it, and its owner told.
func messages(ctx context.Context, port, programs windows.Handle, limit uint64, log *slog.Logger) {
	defer windows.CloseHandle(port)
	self := int(windows.GetCurrentProcessId())
	for ctx.Err() == nil {
		var msg uint32
		var key uintptr
		var ov *windows.Overlapped
		if err := windows.GetQueuedCompletionStatus(port, &msg, &key, &ov, 500); err != nil {
			continue
		}
		// For these messages the overlapped pointer is the process id.
		pid := int(uintptr(unsafe.Pointer(ov)))
		switch {
		case key == keyServer && msg == jobMsgNewProcess && pid != self:
			h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
			if err != nil {
				continue
			}
			if err := windows.AssignProcessToJobObject(programs, h); err != nil {
				log.Warn("memory limit: a process the server started is outside the system's cap; the Governor still counts it", "pid", pid, "err", err.Error())
			}
			windows.CloseHandle(h)
		case key == keyPrograms && msg == jobMsgJobMemoryLimit:
			refused(self, pid, limit, log)
		case key == keyPrograms && msg == jobMsgNotificationLimit:
			noted.Store(true)
			select {
			case nudge <- struct{}{}:
			default:
			}
		}
	}
}

// refused stops the program whose request for memory the programs' job
// refused, with everything below it, and tells its owner.
func refused(self, pid int, limit uint64, log *slog.Logger) {
	selfMem, below, ok := Snapshot(self)
	if !ok {
		return
	}
	total := selfMem
	var hit *unit
	us := units(self, below)
	for i := range us {
		total += us[i].RSS
		for _, p := range us[i].Procs {
			if p.PID == pid {
				hit = &us[i]
			}
		}
	}
	if hit == nil || stop(*hit, owner()) != nil {
		return
	}
	noteStop(Stop{PID: hit.PID, Name: hit.Name, Class: hit.Class, RSS: hit.RSS, Total: total, Limit: limit, At: time.Now()})
	log.Warn("memory limit: the system refused memory at the Studio's limit; stopped the program", "program", hit.Name, "class", hit.Class.String(), "pid", hit.PID, "rss", Bytes(hit.RSS), "studio", Bytes(total), "limit", Bytes(limit))
}

// basicProcessIDList is JOBOBJECT_BASIC_PROCESS_ID_LIST, its ids following.
type basicProcessIDList struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIdsInList  uint32
}

// members is the processes in job, including those in jobs nested in it.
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
