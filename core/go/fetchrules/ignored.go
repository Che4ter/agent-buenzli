package fetchrules

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/globs"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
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
	out, _, code, err := gitrun.Run(ctx, root, args, ignoreTimeout, false)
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

// projectFilesTimeout bounds each git call of warnDeadGlobs.
const projectFilesTimeout = 10 * time.Second

// warnDeadGlobs tells on stderr the globs written in the config ([code], [overrides] paths) that
// match no file of the project, tracked or new and not ignored. Such a rule loads never, and the
// config looks right. Outside Git, or on any git failure, it says nothing.
func warnDeadGlobs(ctx context.Context, root string, cfg *projconfig.Config, stderr io.Writer) {
	type entry struct{ where, glob string }
	var entries []entry
	for _, stack := range cfg.CodeNames {
		for _, g := range cfg.Code[stack] {
			entries = append(entries, entry{"[code] " + stack, g})
		}
	}
	for _, name := range cfg.OverrideNames {
		for _, g := range cfg.Overrides[name].Paths {
			entries = append(entries, entry{fmt.Sprintf("[overrides.%q]", name), g})
		}
	}
	if len(entries) == 0 {
		return
	}
	// The second listing, only for globs without a file so far, reads the submodules: the first one
	// lists each as one entry, and git cannot list new files and submodules in one call.
	for _, args := range [][]string{{"--cached", "--others", "--exclude-standard"}, {"--cached", "--recurse-submodules"}} {
		if len(entries) == 0 {
			return
		}
		out, _, code, err := gitrun.Run(ctx, root, append([]string{"ls-files", "-z"}, args...), projectFilesTimeout, false)
		if err != nil || code != 0 {
			return
		}
		files := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		entries = slices.DeleteFunc(entries, func(e entry) bool { return slices.ContainsFunc(files, globs.Compile(e.glob).Match) })
	}
	var dead []string
	for _, e := range entries {
		dead = append(dead, fmt.Sprintf("%s %q", e.where, e.glob))
	}
	if len(dead) > 0 {
		fmt.Fprintf(stderr, "fetch-rules: warning: no file of the project matches these globs of %s, so they load no rule: %s\n", projconfig.Name, strings.Join(dead, ", "))
	}
}
