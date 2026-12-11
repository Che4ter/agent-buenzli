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
	_, err := gitWithin(context.Background(), 300*time.Millisecond, t.TempDir(), "-c", "x.y=z", "ls-remote", "origin")
	var e *Error
	if !errors.As(err, &e) || e.Error() != "git ls-remote timed out after 300ms" {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

// TestGitCallCancelTakesTheTimeoutBranch: a caller that cancels its context stops the git and gets
// the timeout refusal (the binary cancels on Ctrl-C or SIGTERM through its signal context).
func TestGitCallCancelTakesTheTimeoutBranch(t *testing.T) {
	fakegit.Install(t, fakegit.Rule{Sub: "ls-remote", Sleep: 30 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(300*time.Millisecond, cancel)
	defer timer.Stop()
	start := time.Now()
	_, err := git(ctx, t.TempDir(), "ls-remote", "origin")
	var e *Error
	if !errors.As(err, &e) || e.Error() != "git ls-remote timed out after "+gitTimeout.String() {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestGitStep(t *testing.T) {
	for want, args := range map[string][]string{
		"fetch":     {"-C", "/x", "fetch", "-q"},
		"add":       {"-c", "core.autocrlf=false", "add", "-A"},
		"rev-parse": {"rev-parse", "HEAD"},
	} {
		t.Run(want, func(t *testing.T) {
			if got := gitStep(args); got != want {
				t.Errorf("gitStep(%v) = %q, want %q", args, got, want)
			}
		})
	}
}
