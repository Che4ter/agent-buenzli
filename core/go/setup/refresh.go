package setup

import (
	"cmp"
	"context"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/refreshbranch"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// Refresh is what an item says about a pin that `buenzli refresh` can move.
type Refresh struct {
	// To is the release tag the refresh moves the pin to.
	To string
	// Minor is the minor version of To, the one a no holds for (Result.DeclineFor).
	Minor string
	// Fix is the item's fix: run the command, ask whether to run it, or wait for the merge of the
	// branch it made. It may name {buenzli} and {root}.
	Fix string
	// Waiting is whether the refresh branch is there already.
	Waiting bool
	// Moved is the tag the stack's own files hold already, To or newer, where only the lock is
	// behind: there is nothing for the refresh to move and Fix names the step instead. Set by the
	// stack (Options.PinRefreshes), "" otherwise.
	Moved string
	// ByHand is why the command would refuse and the steps by hand, one sentence each, "" when it
	// would not. Fix then asks and names these steps, not the command.
	ByHand string
	// consent is what Fix requires before the run.
	consent refreshConsent
}

// refreshConsent is what a fix that names the command requires before the run.
type refreshConsent int

const (
	runNow  refreshConsent = iota // a pin outside the range: run it
	runAuto                       // [refresh] auto is set: run it without asking and say so
	runAsk                        // a pin inside the range: ask first
)

// autoRun names the setting that lets the command run without a question.
const autoRun = "[refresh] auto is set: without asking first, "

// refreshRefused follows the command in every fix that names it.
const refreshRefused = " If the command refuses or fails, give the user its reason and steps and do not run it again in this session."

// Refresh says whether this binary's `buenzli refresh` can move pin, the version the project at
// root pins, and what to tell then. ref is the `ref` the buenzli.toml at root must hold: pin
// where the config pins the playbook, "" where the stack's own files do.
//
// A pin inside the supported range still works, so there it answers no for a pre-release pin and in
// a linked Git worktree, a checkout for other work. Without [refresh] auto = true the fix is a
// question there, and it also answers no when only the patch is older, when a refresh branch of the
// same minor version is there already and when the branches cannot be read.
//
// It answers no for a binary or a pin the command cannot move from or to, a root outside a Git
// repository, and a buenzli.toml fetch-rules does not accept or with another `ref`. Where the command
// would refuse the pin (Options.RefreshRefusal) the answer is yes with the steps by hand. It reads
// the pin from the working tree and the command reads HEAD, so the command can still refuse, for
// one where HEAD holds no buenzli.toml. It only reads.
func (p Probe) Refresh(ctx context.Context, root, pin, ref string) (Refresh, bool) {
	to, tag, ok := versions.Release(cmp.Or(p.binary, version.String()))
	if !ok {
		return Refresh{}, false
	}
	from, err := versions.Parse(pin)
	if err != nil || from.Compare(to) >= 0 {
		return Refresh{}, false
	}
	inside := versions.Check(from) == versions.InRange
	if inside && from.Pre != "" {
		return Refresh{}, false
	}
	cfg, err := fetchrules.Load(root)
	if err != nil || cfg.Ref != ref {
		return Refresh{}, false
	}
	read, _ := readConfig(p, root) // Load accepted the file; no answer leaves auto off
	auto, _ := read.parsed.RefreshAuto()
	asks := inside && !auto
	if asks && from.Major == to.Major && from.Minor == to.Minor {
		return Refresh{}, false
	}
	// Git names the branch's folder with links resolved, as `git rev-parse --show-prefix` does.
	rel, ok := project.Rel(p.Top, fileio.Lenient(root))
	if !ok {
		return Refresh{}, false
	}
	if inside {
		linked, err := project.LinkedWorktree(p.Top)
		if err != nil {
			skipFile(p, filepath.Join(p.Top, ".git"), err) // cannot tell: no offer
		}
		if linked || err != nil {
			return Refresh{}, false
		}
	}
	out := Refresh{To: tag, Minor: to.MinorTag()}
	branch := refreshbranch.Name(out.To, rel)
	var found bool
	if asks {
		var waiting string
		waiting, err = refreshbranch.FindMinor(ctx, p.Top, out.To, rel)
		found = waiting != ""
	} else {
		found, err = refreshbranch.Exists(ctx, p.Top, branch)
	}
	if err != nil {
		skipFile(p, root, err) // the command looks again, and refuses when the branch is there
	}
	if asks && (found || err != nil) {
		return Refresh{}, false
	}
	noHolds := " On a no run this item's decline command: a no holds for " + out.Minor + "."
	if !found {
		out.ByHand = p.byHand(root)
	}
	command := " {buenzli} refresh --root {root}: it moves the pin to " + out.To +
		" and commits it with the rules on a new branch; the merge is the user's decision." + refreshRefused
	switch {
	case found:
		out.Waiting = true
		out.Fix = "Tell the user: \"the branch " + branch + " waits for your merge\". Do not run the refresh again."
	case out.ByHand != "":
		out.consent = runAsk
		out.Fix = askMove(out.To) + " " + out.ByHand
		if inside {
			out.Fix += noHolds
		}
	case auto:
		out.consent = runAuto
		out.Fix = autoRun + "run {buenzli} refresh --root {root} and tell the user. " +
			"It moves the pin to " + out.To + " on a new branch; merging that branch needs their yes." + refreshRefused
	case asks:
		out.consent = runAsk
		out.Fix = askMove(out.To) + " On a yes run" + command + noHolds
	default:
		out.Fix = "Run" + command
	}
	return out, true
}

// byHand is Refresh.ByHand for the project at root.
func (p Probe) byHand(root string) string {
	if p.refreshRefusal == nil {
		return ""
	}
	reason, steps, err := p.refreshRefusal(root)
	if err != nil {
		skipFile(p, root, err) // the command looks again
	}
	if err != nil || reason == "" {
		return ""
	}
	text := "`buenzli refresh` cannot do it here: " + reason + ". On a yes, by hand: " + strings.Join(steps, "; ") + "."
	return escapeBraces(strings.Join(strings.Fields(text), " "))
}

// askMove is the one question before a refresh of a pin inside the range.
func askMove(to string) string {
	return "Ask the user one question: move the rules to " + to + "?"
}

// refreshBranch names the refresh branch that waits in the way of an edit of pin, a version older
// than this binary's release, "" for none: after Refresh's no too, which looks in fewer cases. A pin
// of an older minor version waits for a branch of any patch of the binary's; one of its own minor
// version only for the branch of exactly this release, as the merged branch that brought the pin may
// still be there.
func (p Probe) refreshBranch(ctx context.Context, root, pin string) (string, error) {
	to, tag, _ := versions.Release(cmp.Or(p.binary, version.String()))
	from, err := versions.Parse(pin)
	if err != nil {
		return "", err
	}
	rel, ok := project.Rel(p.Top, fileio.Lenient(root))
	if !ok {
		return "", nil
	}
	if from.Major != to.Major || from.Minor != to.Minor {
		return refreshbranch.FindMinor(ctx, p.Top, tag, rel)
	}
	name := refreshbranch.Name(tag, rel)
	if found, err := refreshbranch.Exists(ctx, p.Top, name); err != nil || !found {
		return "", err
	}
	return name, nil
}
