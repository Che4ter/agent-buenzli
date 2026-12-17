//go:build windows

package credochanged

import (
	"os/exec"

	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

// confine makes the timeout kill the whole process tree (proctree.Confine: taskkill /T /F). It runs
// on the Windows CI runner only, no real-user Windows run yet; see stacks/elixir/hooks/README.md.
func confine(cmd *exec.Cmd) {
	proctree.Confine(cmd)
	cmd.WaitDelay = killWait
}
