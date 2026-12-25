//go:build windows

package proctree

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

// TestAfterExitWindows: an exit status carries no signal on Windows, so AfterExit waits only with
// anyFailure and a non-zero code (a child that handled a console Ctrl-C itself and exited).
func TestAfterExitWindows(t *testing.T) {
	exit3 := exec.CommandContext(t.Context(), "cmd", "/c", "exit 3").Run()
	var exit *exec.ExitError
	if !errors.As(exit3, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("cmd /c exit 3 = %v, want exit status 3", exit3)
	}
	for _, c := range []struct {
		name       string
		anyFailure bool
		ctx        func(t *testing.T) context.Context
		min, max   time.Duration
		wantErr    error
	}{
		{"without anyFailure returns at once", false, live, 0, 200 * time.Millisecond, nil},
		{"with anyFailure waits for the cancel", true, cancelledAfter100ms, 50 * time.Millisecond, 400 * time.Millisecond, context.Canceled},
		{"with anyFailure and no cancel waits the grace", true, live, 400 * time.Millisecond, 1500 * time.Millisecond, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := c.ctx(t)
			t0 := time.Now()
			AfterExit(ctx, exit3, c.anyFailure)
			if d := time.Since(t0); d < c.min || d > c.max {
				t.Errorf("AfterExit took %v, want between %v and %v", d, c.min, c.max)
			}
			if err := ctx.Err(); !errors.Is(err, c.wantErr) {
				t.Errorf("ctx.Err() after AfterExit = %v, want %v", err, c.wantErr)
			}
		})
	}
}
