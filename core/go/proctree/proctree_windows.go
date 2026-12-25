//go:build windows

package proctree

import (
	"context"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObject    = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJob  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJob = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject = kernel32.NewProc("TerminateJobObject")
	jobFallbackLogged      sync.Once // only dedupes the fallback log line per process; nothing reads it
)

const (
	processSetQuota                 = 0x0100
	processTerminate                = 0x0001
	jobObjectExtendedLimitInfoClass = 9
	jobObjectLimitKillOnJobClose    = 0x2000
)

// jobExtendedLimits mirrors JOBOBJECT_EXTENDED_LIMIT_INFORMATION (basic limits, I/O counters, memory limits).
type jobExtendedLimits struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
	IoCounters              [6]uint64
	ProcessMemoryLimit      uintptr
	JobMemoryLimit          uintptr
	PeakProcessMemoryUsed   uintptr
	PeakJobMemoryUsed       uintptr
}

// jobTree is the process tree of one started command: kill ends all of it, close frees its job object.
type jobTree struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	job    syscall.Handle // 0: no job, kill ends the process alone
	closed bool
	killed bool // kill ran: close keeps kill-on-close
}

// start starts cmd, puts it into a job object that kills its members when closed, and sets
// cmd.Cancel to terminate that job; the scope is not read (see Scope). A process started by a member
// is a member too (https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects, "Managing
// Processes in Jobs"). When a job call fails, that is logged once and the kill ends the process alone.
// The lock is taken before Start, so a Cancel that fires right after it waits for the assignment.
//
// Race window: a child that cmd starts before AssignProcessToJobObject completes is outside the job
// (os/exec gives no CREATE_SUSPENDED plus resume); only children started later are caught.
func start(ctx context.Context, cmd *exec.Cmd, _ Scope) (release func(), err error) {
	t := &jobTree{cmd: cmd}
	cmd.Cancel = t.kill
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	job, err := assignJob(cmd.Process.Pid)
	if err != nil {
		jobFallbackLogged.Do(func() {
			hooklog.Event(ctx, map[string]any{"outcome": "job_object_unavailable", "error": err.Error()}, "proctree")
		})
	}
	t.job = job
	return t.close, nil
}

// assignJob is a new kill-on-close job object that holds the process pid; 0 with the error of the
// call that failed.
func assignJob(pid int) (syscall.Handle, error) {
	job, _, err := procCreateJobObject.Call(0, 0)
	if job == 0 {
		return 0, err
	}
	h := syscall.Handle(job)
	info := jobExtendedLimits{LimitFlags: jobObjectLimitKillOnJobClose}
	if r, _, err := procSetInformationJob.Call(job, jobObjectExtendedLimitInfoClass, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r == 0 {
		_ = syscall.CloseHandle(h) // the error returned is the failed call's; a close error adds nothing
		return 0, err
	}
	proc, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(pid))
	if err != nil {
		_ = syscall.CloseHandle(h) // the error returned is the failed call's; a close error adds nothing
		return 0, err
	}
	defer func() { _ = syscall.CloseHandle(proc) }() // the handle only serves the assignment; a close error adds nothing
	if r, _, err := procAssignProcessToJob.Call(job, uintptr(proc)); r == 0 {
		_ = syscall.CloseHandle(h) // the error returned is the failed call's; a close error adds nothing
		return 0, err
	}
	return h, nil
}

func (t *jobTree) kill() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.killed = true
	if t.job != 0 && !t.closed {
		_, _, _ = procTerminateJobObject.Call(uintptr(t.job), 1) // the job may be gone already; Process.Kill reports the lead process
	}
	return t.cmd.Process.Kill()
}

// close releases the job handle. After a kill, kill-on-close stays and ends any member still
// running; after an exit of the child itself the limit is cleared first, so a daemon it meant to
// leave running (git's fsmonitor) survives. If our own process dies, the OS closes the handle and
// kill-on-close applies.
func (t *jobTree) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 || t.closed {
		return
	}
	t.closed = true
	if !t.killed {
		var info jobExtendedLimits // LimitFlags 0: no kill-on-close
		// Best effort: if the limit stays, the job is killed when its handle closes.
		_, _, _ = procSetInformationJob.Call(uintptr(t.job), jobObjectExtendedLimitInfoClass, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	}
	_ = syscall.CloseHandle(t.job) // the child has ended; a close error changes nothing for the caller
}
