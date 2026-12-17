//go:build windows

package project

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

// jobTree is the process tree of one started command: kill ends all of it, close frees what the OS
// holds for it. Each build has its own concrete type; project.go calls only these two methods.
type jobTree struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	job  syscall.Handle // 0: no job, kill falls back to the process alone
	done bool
	// killed is set when the timeout kill ran. It ended the whole tree only when a job object exists (job != 0);
	// without one only the process was killed. close keeps kill-on-close then.
	killed bool
}

// startTree starts cmd, puts it into a job object that kills its members when closed, and sets cmd.Cancel
// (the timeout) to terminate that job: git on Windows is a launcher whose real work and whose hook or alias
// children a plain Process.Kill leaves running. A failing job call is logged once and the tree is then
// just the process. The lock is taken before Start, so a Cancel that fires right after it waits for the
// assignment (and never logs a false fallback).
//
// Race window: a child the launcher spawns before AssignProcessToJobObject completes is outside the job
// (os/exec gives no CREATE_SUSPENDED plus resume); only children spawned later are caught.
func startTree(ctx context.Context, cmd *exec.Cmd) (*jobTree, error) {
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
			hooklog.Event(ctx, map[string]any{"outcome": "job_object_unavailable", "error": err.Error()}, "project")
		})
		return t, nil
	}
	t.job = job
	return t, nil
}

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
	if t.job != 0 && !t.done {
		_, _, _ = procTerminateJobObject.Call(uintptr(t.job), 1) // the job may be gone already; Process.Kill reports the lead process
	}
	return t.cmd.Process.Kill()
}

// close releases the job handle. After a timeout kill-on-close stays (and ends any member still running);
// after a normal exit the limit is cleared first, so a daemon git meant to leave running (fsmonitor)
// survives. If our own process dies, the OS closes the handle and kill-on-close applies.
func (t *jobTree) close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 || t.done {
		return nil
	}
	t.done = true
	if !t.killed {
		var info jobExtendedLimits // LimitFlags 0: no kill-on-close
		// Best effort: if the limit stays, the job is killed when its handle closes.
		_, _, _ = procSetInformationJob.Call(uintptr(t.job), jobObjectExtendedLimitInfoClass, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	}
	return syscall.CloseHandle(t.job)
}
