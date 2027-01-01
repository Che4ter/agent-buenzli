package fetchrules

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
)

// TestGitCallIsBoundedAndNamesTheStep: a git that stalls (a network stall, an SSH prompt) is killed
// after its timeout and the refusal names the step.
func TestGitCallIsBoundedAndNamesTheStep(t *testing.T) {
	fakegit.Install(t, fakegit.Rule{Sub: "ls-remote", Sleep: 30 * time.Second})
	start := time.Now()
	_, err := gitWithin(context.Background(), 300*time.Millisecond, t.TempDir(), gitEnv(), "-c", "x.y=z", "ls-remote", "origin")
	var e *Error
	if !errors.As(err, &e) || e.Error() != "git ls-remote timed out after 300ms" {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

// TestGitCallCancelIsNoTimeout: a caller that cancels its context stops the git, and the refusal
// says so (the binary cancels on Ctrl-C or SIGTERM through its signal context).
func TestGitCallCancelIsNoTimeout(t *testing.T) {
	fakegit.Install(t, fakegit.Rule{Sub: "ls-remote", Sleep: 30 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(300*time.Millisecond, cancel)
	defer timer.Stop()
	start := time.Now()
	_, err := git(ctx, t.TempDir(), "ls-remote", "origin")
	var e *Error
	if !errors.As(err, &e) || e.Error() != "git ls-remote was interrupted" {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}
