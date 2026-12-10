//go:build windows

package shell

import "io/fs"

// fingerprint on Windows: the standard library's syscall.Win32FileAttributeData has no inode and no
// change time, so ino and ctime_ns are 0 and only a size or mtime change shows (core/hooks/README.md).
func fingerprint(info fs.FileInfo) [4]string {
	return format(0, info.Size(), info.ModTime().UnixNano(), 0)
}
