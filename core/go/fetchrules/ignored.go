package fetchrules

import (
	"context"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// ignoreTimeout bounds the one git call of IgnoredPaths: the setup check runs it at session start.
const ignoreTimeout = 2 * time.Second

// UnignoreAdvice is the fix for generated rules that git ignores. git cannot re-include a file
// whose parent folder is excluded, so a `.claude/` or `.claude` line is first written as `.claude/*`.
const UnignoreAdvice = "add !.claude/rules/ after the ignoring line of .gitignore (write a .claude/ or .claude line as .claude/* first)"

// IgnoredPaths returns those of paths (slash-separated, relative to root) that git ignores and
// does not track, in the order given: such a file is not committed, so colleagues do not get it.
// It runs one `git check-ignore` in root, at most two seconds. A root outside a Git worktree, a
// missing git, a timeout or any other failure is no answer and returns nil, like "none ignored": the
// answer is advice, and every caller fails open on it. Paths with characters git
// quotes in its output are matched by their unquoted form and so are not reported (the generated
// names have none).
func IgnoredPaths(ctx context.Context, root string, paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	args := append([]string{"check-ignore", "--"}, paths...)
	out, _, code, err := project.RunGit(ctx, root, args, ignoreTimeout, false)
	if err != nil || code != 0 {
		return nil // exit 1: none ignored; 128: no repository or a git error; fail open
	}
	hit := make(map[string]bool)
	for line := range strings.SplitSeq(string(out), "\n") {
		hit[line] = true
	}
	var ignored []string
	for _, p := range paths {
		if hit[p] {
			ignored = append(ignored, p)
		}
	}
	return ignored
}
