//go:build unix

package fetchrules

import "syscall"

// processUmask reads the umask of the process (the call sets it, so it sets it back).
func processUmask() int {
	old := syscall.Umask(0)
	syscall.Umask(old)
	return old
}
