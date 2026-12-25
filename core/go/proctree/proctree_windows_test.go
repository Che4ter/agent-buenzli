//go:build windows

package proctree

import "syscall"

// alive reports whether the process pid exists and has not ended (a process whose handle somebody
// still holds exists after its end).
func alive(pid int) bool {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = syscall.CloseHandle(h) }() // a close error changes nothing in the answer
	event, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && event == syscall.WAIT_TIMEOUT
}
