//go:build !linux && !darwin && !windows

package shell

import "io/fs"

// fingerprint on a platform without a stat shim here: ino and ctime_ns are 0, like Windows.
func fingerprint(info fs.FileInfo) [4]string {
	return format(0, info.Size(), info.ModTime().UnixNano(), 0)
}
