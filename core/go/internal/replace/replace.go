// Package replace is the atomic "write a temp file, rename it over the target" step of every state and
// rule file the hooks write (Write; File for the rename alone) and the removal of old state files
// (Prune). On POSIX the rename is os.Rename. On Windows a rename over a file that another
// process or thread is renaming or reading at that moment fails with ERROR_ACCESS_DENIED or a sharing
// violation, although a moment later it would succeed (two hooks of one session run at once), so
// File retries those errors a bounded number of times (windows.go).
package replace

// File renames from over to, replacing to. The result is the last error once the retries are used up.
func File(from, to string) error {
	return rename(from, to)
}
