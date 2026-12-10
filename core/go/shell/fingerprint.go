package shell

import "strconv"

// format writes a fingerprint (ino, size, mtime_ns, ctime_ns) as decimal numbers, the way the
// snapshot file holds them (an inode may exceed int64, so they stay text).
func format(ino uint64, size, mtime, ctime int64) [4]string {
	return [4]string{strconv.FormatUint(ino, 10), strconv.FormatInt(size, 10), strconv.FormatInt(mtime, 10), strconv.FormatInt(ctime, 10)}
}
