//go:build !windows

package proctree

import (
	"context"
	"errors"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// TestAfterExit: AfterExit waits for the caller's cancel only for a child that a Ctrl-C may have
// ended (by a signal; with anyFailure also by a non-zero code) while ctx is live, at most signalGrace.
func TestAfterExit(t *testing.T) {
	if signal.Ignored(syscall.SIGINT) {
		t.Skip("SIGINT is ignored in this process (a background job of a shell without job control): the child inherits that and cannot end by SIGINT")
	}
	run := func(script string) error { return exec.CommandContext(t.Context(), "sh", "-c", script).Run() }
	exit1, signalled := run("exit 1"), run("kill -INT $$")
	done, cancelDone := context.WithCancel(t.Context())
	cancelDone()
	for _, c := range []struct {
		name       string
		runErr     error
		anyFailure bool
		ctx        func(t *testing.T) context.Context
		min, max   time.Duration
		wantErr    error
	}{
		{"a non-zero exit without anyFailure returns at once", exit1, false, live, 0, 200 * time.Millisecond, nil},
		{"a clean exit returns at once", nil, true, live, 0, 200 * time.Millisecond, nil},
		{"a done ctx returns at once", exit1, true, func(*testing.T) context.Context { return done }, 0, 200 * time.Millisecond, context.Canceled},
		{"a non-zero exit with anyFailure waits for the cancel", exit1, true, cancelledAfter100ms, 50 * time.Millisecond, 400 * time.Millisecond, context.Canceled},
		{"a non-zero exit with anyFailure and no cancel waits the grace", exit1, true, live, 400 * time.Millisecond, 1500 * time.Millisecond, nil},
		{"a signalled exit without anyFailure waits the grace", signalled, false, live, 400 * time.Millisecond, 1500 * time.Millisecond, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := c.ctx(t)
			t0 := time.Now()
			AfterExit(ctx, c.runErr, c.anyFailure)
			if d := time.Since(t0); d < c.min || d > c.max {
				t.Errorf("AfterExit took %v, want between %v and %v", d, c.min, c.max)
			}
			if err := ctx.Err(); !errors.Is(err, c.wantErr) {
				t.Errorf("ctx.Err() after AfterExit = %v, want %v", err, c.wantErr)
			}
		})
	}
}
