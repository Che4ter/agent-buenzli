//go:build windows

package proctree

// exitedBySignal is false on Windows: an exit status there carries no signal, only an exit code.
func exitedBySignal(error) bool { return false }
