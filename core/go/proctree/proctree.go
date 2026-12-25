package proctree

import (
	"context"
	"os/exec"
)

// A Scope is what the end of the context kills on Unix. On Windows it is always the whole tree: git
// and mix are launchers there, whose real work runs in a child.
type Scope int

const (
	// Process kills the started process alone and leaves it in the caller's process group, so a
	// harness that kills the hook's group reaches it and everything it started. For git, Mise and
	// Credo: git does its own work, Mise and the Elixir launcher exec into the BEAM, and what they
	// leave in the background ends by itself.
	Process Scope = iota
	// Group starts the process in a group of its own and kills that group. For the Go and Rust tools, whose
	// work runs in children: the compilers of a `go vet`, the staticcheck of a `go tool`.
	Group
	// Session does what Group does in a session of its own, which has no terminal: a child that asks for
	// a passphrase there fails at once. In a group of its own it would be stopped at the question. For
	// Mix, whose ssh may ask.
	Session
)

// Run runs cmd, made with exec.CommandContext on ctx, and waits for it; when ctx ends it kills what
// scope says. It sets cmd.Cancel, and cmd.SysProcAttr for Group and Session. The caller sets
// cmd.WaitDelay, which bounds the wait for a killed child and for pipes that a process it started still holds. The error
// is that of cmd.Run; ask ctx.Err() whether ctx ended the run. What a child that exits by itself left
// in the background stays alive.
//
// On Windows a child whose job object cannot be made is killed alone, which writes one line to the
// hook log of ctx per process.
func Run(ctx context.Context, cmd *exec.Cmd, scope Scope) error {
	release, err := start(ctx, cmd, scope)
	if err != nil {
		return err
	}
	defer release()
	return cmd.Wait()
}
