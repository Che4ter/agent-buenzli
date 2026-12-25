//go:build !windows

package logappend

import "os"

// open is openOnce: no other process can keep a file from being opened here.
func open(path string, _ func(attempt int)) (*os.File, error) { return openOnce(path) }
