//go:build windows

package credochanged

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// confine makes the timeout kill the whole process tree: `taskkill /T /F /PID <pid>` from
// %SystemRoot%\System32, then the process itself. It runs on the Windows CI runner only, no real-user Windows run yet; see
// stacks/elixir/hooks/README.md.
func confine(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		kill := exec.Command(filepath.Join(root, "System32", "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		_ = kill.Run() // best effort: Process.Kill below reports the lead process
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = killWait
}

// tryLock takes the per-project lock once by creating the lock file exclusively; the file is
// removed on release. The standard library has no LockFileEx and no module outside it is allowed,
// so a lock file older than totalBudget (a hook killed while holding it) is taken over; the
// decision, including a lost takeover race, is takeLock (lockdecide.go, tested on every OS).
func tryLock(path string) (release func(), got bool, err error) {
	return takeLock(lockOps{
		create: func() (func(), error) {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
			if errors.Is(err, fs.ErrExist) && fileio.IsDir(path) {
				// a folder at the lock path: the error Linux's open gives, never a held (or stale) lock
				return nil, &fs.PathError{Op: "open", Path: path, Err: syscall.EISDIR}
			}
			if err != nil {
				return nil, err
			}
			return func() { _ = f.Close(); _ = os.Remove(path) }, nil // release of the lock file; nothing waits on it
		},
		age: func() (time.Duration, error) {
			st, err := os.Stat(path)
			if err != nil {
				return 0, err
			}
			// TIME-01: a lock file's age is real-world time (file mtime), not session time
			return time.Since(st.ModTime()), nil
		},
		remove: func() error {
			if fileio.IsDir(path) { // a folder is never a stale lock file (os.Remove would delete an empty one)
				return &fs.PathError{Op: "remove", Path: path, Err: syscall.EISDIR}
			}
			return os.Remove(path)
		},
	}, totalBudget)
}
