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
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// ignoreTimeout bounds the one git call of IgnoredPaths: the setup check runs it at session start.
const ignoreTimeout = 2 * time.Second

// UnignoreAdvice is the fix for generated rules that git ignores. The last line that matches decides,
// and the project's .gitignore comes after the user's own ignore file; git cannot re-include a file
// whose parent folder is excluded, and a .gitignore nearer to the file goes before (gitignore(5)).
const UnignoreAdvice = "add !.claude/rules/ at the end of the project's .gitignore" +
	" (where .claude itself is ignored, the lines !.claude/ and .claude/* before it;" +
	" where a pattern such as *.md or .claude/rules/* ignores the files, !.claude/rules/*.md and !.claude/rules/glob-table.json after it;" +
	" where a .gitignore in .claude ignores them, !rules/ and !rules/** at the end of that file instead)"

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

// warnMissingFolders tells on stderr the apps whose folder below lib/ has another name than the app:
// the playbook's globs name a folder that is not there, so their rules load never. An app whose
// real folder the config names in an override is settled.
func warnMissingFolders(root string, cfg *projconfig.Config, req *rulerequest.Request, stderr io.Writer) {
	folder := ""
	if cfg.OTPApp != nil {
		folder = *cfg.OTPApp
	}
	for _, m := range req.MissingFolders(root, folder) {
		if slices.ContainsFunc(cfg.OverrideNames, func(name string) bool {
			o := cfg.Overrides[name]
			return slices.ContainsFunc(slices.Concat(o.Paths, o.AddPaths), func(g string) bool { return strings.HasPrefix(g, m.Lib+"/"+m.Other+"/") })
		}) {
			continue
		}
		fix := "give the rules for it `paths` in [overrides]"
		if len(req.Apps) == 0 {
			fix = fmt.Sprintf("set `otp_app = %q` if that is the app's code", m.Other)
		}
		fmt.Fprintf(stderr, "fetch-rules: warning: %s has no folder %s but %s, so the rules for the app's own code load for no file: %s in %s\n", m.Lib, m.Want, m.Other, fix, projconfig.Name)
	}
}

// projectFilesTimeout bounds each git call of warnDeadGlobs.
const projectFilesTimeout = 10 * time.Second

// warnDeadGlobs tells on stderr the globs written in the config ([code], [overrides]) that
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
		for _, g := range slices.Concat(cfg.Overrides[name].Paths, cfg.Overrides[name].AddPaths) {
			if g == projconfig.ObanWorkers {
				continue // told where it is expanded
			}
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
