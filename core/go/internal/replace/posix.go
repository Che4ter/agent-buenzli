//go:build !windows

package replace

import "os"

func rename(from, to string) error { return os.Rename(from, to) }
