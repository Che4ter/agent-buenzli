//go:build windows

package proctree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// Confine sets cmd.Cancel to kill the whole process tree: `taskkill /T /F /PID <pid>` from
// %SystemRoot%\System32, then the process itself. It runs on the Windows CI runner only; set
// cmd.WaitDelay yourself.
func Confine(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		kill := exec.Command(filepath.Join(root, "System32", "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		_ = kill.Run() // best effort: Process.Kill below reports the lead process
		return cmd.Process.Kill()
	}
}
