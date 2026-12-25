// Package logappend appends one line to a log file that several processes share. On Windows
// opening a file that another process holds without sharing it, as a virus scanner does for a
// moment, fails; there the open is tried again for a short, bounded time.
package logappend

import "os"

// Line appends line, which ends in a line break, to the file at path, created with mode 0600 when
// it is missing. It is one write, so that the lines of concurrent hooks do not interleave.
func Line(path string, line []byte) error {
	return appendRetrying(path, line, nil)
}

// appendRetrying is Line with onRetry, called with the number of the attempt whose open just
// failed transiently; nil outside tests.
func appendRetrying(path string, line []byte, onRetry func(attempt int)) error {
	f, err := open(path, onRetry)
	if err != nil {
		return err
	}
	_, err = f.Write(line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func openOnce(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}
