package replace

import (
	"os"
	"path/filepath"
	"time"
)

// Prune removes the files of dir that were last written more than maxAge ago, except those keep
// (nil: none) accepts by name; folders stay. The error is that of reading dir; a file that cannot
// be removed stays for the next call.
func Prune(dir string, maxAge time.Duration, keep func(name string) bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) <= maxAge { // TIME-01: file age is real-world time
			continue
		}
		if keep != nil && keep(e.Name()) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name())) // best effort
	}
	return nil
}
