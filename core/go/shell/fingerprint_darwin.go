//go:build darwin

package shell

import (
	"io/fs"
	"syscall"
)

// fingerprint is (ino, size, mtime_ns, ctime_ns) of a stat result.
func fingerprint(info fs.FileInfo) [4]string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return format(0, info.Size(), info.ModTime().UnixNano(), 0)
	}
	return format(st.Ino, st.Size, st.Mtimespec.Nano(), st.Ctimespec.Nano())
}
