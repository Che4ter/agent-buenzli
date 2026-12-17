//go:build !windows

package credochanged

import "os/exec"

// confine leaves the Credo run in the caller's process group, so a harness that kills the hook's
// group ends Mise, the BEAM and anything they started. The timeout keeps exec.CommandContext's
// default Cancel, which kills the started process: Mise and the Elixir launcher exec into the BEAM,
// so that process is the BEAM. A process the BEAM started is not killed with it and ends by itself;
// WaitDelay closes the pipes it still holds after killWait, so it cannot hang the hook.
func confine(cmd *exec.Cmd) {
	cmd.WaitDelay = killWait
}
