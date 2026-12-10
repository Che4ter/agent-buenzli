//go:build windows

package credochanged

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// confine makes the timeout kill the whole process tree: `taskkill /T /F /PID <pid>` from
// %SystemRoot%\System32, then the process itself. Untested on Windows until P0b (0.4.0 never ran
// there: it imported fcntl); see stacks/elixir/hooks/README.md.
func confine(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		kill := exec.Command(filepath.Join(root, "System32", "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		_ = kill.Run()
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
			if err != nil {
				return nil, err
			}
			return func() { _ = f.Close(); _ = os.Remove(path) }, nil
		},
		age: func() (time.Duration, error) {
			st, err := os.Stat(path)
			if err != nil {
				return 0, err
			}
			// TIME-01: a lock file's age is real-world time (file mtime), not session time
			return time.Since(st.ModTime()), nil
		},
		remove: func() error { return os.Remove(path) },
	}, totalBudget)
}
