package proctree

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// signalGrace bounds how long AfterExit waits for the caller's ctx to be cancelled after a child
// ended: a terminal Ctrl-C reaches the child and the binary at once, and the binary's cancel may come
// after the child's exit (unit: time.Duration).
const signalGrace = 500 * time.Millisecond

// AfterExit waits up to signalGrace for ctx to end when ctx is still live and runErr is the exit
// of a child that a terminal or console Ctrl-C may have ended before the caller's ctx was
// cancelled: a child ended by SIGINT or SIGTERM (Unix; an exit status on Windows carries no
// signal), and, when anyFailure is true, also one that exited with a non-zero code (a child that
// handles the interrupt itself and exits, on every OS). The caller reads ctx.Err() after it.
func AfterExit(ctx context.Context, runErr error, anyFailure bool) {
	var exit *exec.ExitError
	failed := anyFailure && errors.As(runErr, &exit) && exit.ExitCode() != 0
	if ctx.Err() != nil || !(exitedBySignal(runErr) || failed) {
		return
	}
	grace := time.NewTimer(signalGrace)
	defer grace.Stop()
	select {
	case <-ctx.Done():
	case <-grace.C:
	}
}
