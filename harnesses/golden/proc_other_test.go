//go:build !unix

package golden

import "os/exec"

// confine: the golden cases skip themselves off POSIX (TestGolden); the context kills the process
// and WaitDelay closes pipes a grandchild still holds.
func confine(cmd *exec.Cmd) { cmd.WaitDelay = waitDelay }
