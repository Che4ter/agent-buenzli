package fetchrules

import (
	"errors"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
)

// TestGitCallIsBoundedAndNamesTheStep: a git that stalls (a network stall, an SSH prompt) is killed
// after gitTimeout and the refusal names the step (GO-12: runGit waited forever).
func TestGitCallIsBoundedAndNamesTheStep(t *testing.T) {
	old := gitTimeout
	gitTimeout = 300 * time.Millisecond
	defer func() { gitTimeout = old }()
	fakegit.Install(t, fakegit.Rule{Sub: "ls-remote", Sleep: 30 * time.Second})
	start := time.Now()
	_, err := git(t.TempDir(), "-c", "x.y=z", "ls-remote", "origin")
	var e *Error
	if !errors.As(err, &e) || e.Error() != "git ls-remote timed out after 300ms" {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestGitStep(t *testing.T) {
	for args, want := range map[string][]string{
		"fetch":     {"-C", "/x", "fetch", "-q"},
		"add":       {"-c", "core.autocrlf=false", "add", "-A"},
		"rev-parse": {"rev-parse", "HEAD"},
	} {
		if got := gitStep(want); got != args {
			t.Errorf("gitStep(%v) = %q", want, got)
		}
	}
}
