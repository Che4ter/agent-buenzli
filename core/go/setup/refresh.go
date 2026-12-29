package setup

import (
	"cmp"
	"context"
	"path"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/refreshbranch"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// Refresh is what an item says about a pin that `buenzli refresh` can move.
type Refresh struct {
	// To is the release tag the refresh moves the pin to.
	To string
	// Minor is the minor version of To, the one a no holds for (Result.DeclineFor).
	Minor string
	// Fix is the item's fix: run the command, ask whether to run it, or wait for the merge of the
	// branch it made, or take in the branch that has it already. It may name {buenzli} and {root}.
	Fix string
	// Waiting is whether the refresh branch is there already and the current branch lacks its commit.
	Waiting bool
	// Moved is the tag the stack's own files hold already, To or newer, where only the lock is
	// behind: there is nothing for the refresh to move and Fix names the step instead. Set by the
	// stack (Options.PinRefreshes), "" otherwise.
	Moved string
	// Uncommitted is whether the pin is an uncommitted change, which the command, starting from HEAD,
	// does not see. Fix then says so and names no command (UncommittedPin).
	Uncommitted bool
	// ByHand is why the command would refuse and the steps by hand, one sentence each, "" when it
	// would not. Fix then asks and names these steps, not the command.
	ByHand string
	// consent is what Fix requires before the run.
	consent refreshConsent
	// ask is the question of runAsk up to the command.
	ask string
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
// the pin from the working tree and the command reads HEAD: where HEAD holds another `ref`, the answer
// is yes and Refresh.Uncommitted; for a pin that the stack's own files hold the stack looks itself
// (UncommittedPin). The command can still refuse, for one where HEAD holds no buenzli.toml. It only
// reads.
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
	var old there
	if found {
		old = p.branchThere(ctx, root, branch, pin)
	}
	out.Waiting = old.step != ""
	if !out.Waiting {
		out.ByHand = p.byHand(root)
	}
	out.ask = askMove(out.To) + " On a yes run"
	command := " {buenzli} refresh --root {root}: it moves the pin to " + out.To +
		" and commits it with the rules on a new branch; the merge is the user's decision." + refreshRefused
	switch {
	case out.Waiting:
		out.Fix = old.tell + " Do not run the refresh again."
	case out.ByHand != "":
		out.consent = runAsk
		out.Fix = askMove(out.To) + " " + out.ByHand
		if inside {
			out.Fix += noHolds
		}
	case found: // with auto too: that setting allows no deletion
		out.consent = runAsk
		// The look-up saw the remote's branch as last fetched, so it is fetched before the deletion.
		out.ask = old.tell + " Ask the user one question: delete the branch " + branch + ", here and on the remote, and move the rules to " + out.To +
			"? On a yes look again where a remote has the branch too: `git fetch <remote>`, then `git log HEAD..<remote>/" + branch +
			"`; if that shows a commit, stop and tell the user. Else delete the branch with `git branch -d " + branch + "` (never -D), then on the remote, and run"
		out.Fix = out.ask + command
		if inside {
			out.Fix += noHolds
		}
	case auto:
		out.consent = runAuto
		out.Fix = autoRun + "run {buenzli} refresh --root {root} and tell the user. " +
			"It moves the pin to " + out.To + " on a new branch; merging that branch needs their yes." + refreshRefused
	case asks:
		out.consent = runAsk
		out.Fix = out.ask + command + noHolds
	default:
		out.Fix = "Run" + command
	}
	if ref != "" && !out.Waiting && out.ByHand == "" {
		if fix := p.UncommittedPin(ctx, root, fetchrules.ConfigName, pin, refOf); fix != "" {
			out.Fix, out.Uncommitted = fix, true
		}
	}
	return out, true
}

// refOf is the `ref` in data, the text of a buenzli.toml.
func refOf(data []byte) (string, error) {
	var cfg struct {
		Ref string `toml:"ref"`
	}
	_, err := tomlfile.Decode(string(data), &cfg)
	return cfg.Ref, err
}

// UncommittedPin is the fix in place of a refresh where pin, read from file at root (a file name), is
// an uncommitted change: `buenzli refresh` starts from HEAD, so it would move another pin or have
// nothing to do. It is "" where HEAD holds the same version, no such file or no pin in it (the
// command says that itself), and where HEAD cannot be read. read returns the pin in the text of the
// file, "" for none. It starts Git, so ask only where a refresh is the fix.
func (p Probe) UncommittedPin(ctx context.Context, root, file, pin string, read func(data []byte) (string, error)) string {
	rel, ok := project.Rel(p.Top, fileio.Lenient(root))
	if !ok {
		return ""
	}
	data, found, err := refreshbranch.HeadFile(ctx, p.Top, path.Join(rel, file), MaxFileBytes)
	var head string
	if err == nil && found {
		head, err = read(data)
	}
	if err != nil {
		skipFile(p, filepath.Join(root, file), err) // the command looks again
		return ""
	}
	if head == "" || head == pin {
		return ""
	}
	holds := "another one"
	if v, err := versions.Parse(head); err == nil {
		if have, err := versions.Parse(pin); err == nil && have.Compare(v) == 0 {
			return ""
		}
		holds = head
	}
	return "Tell the user: \"the pin " + pin + " is an uncommitted change of " + file + ", HEAD holds " + holds +
		"\". Do not run the refresh before they commit or undo that change: it starts from HEAD."
}

// there is what every item says of a refresh branch that is there for a project.
type there struct {
	tell string // the sentence for the user
	// step brings the branch's commit to the current branch; "" where that holds it already, so
	// nothing waits and the branch is only in the way of the next refresh.
	step string
}

// branchThere is there for the refresh branch of the project at root, which pins pin. A look-up that
// fails is logged, and the branch then waits for its merge.
func (p Probe) branchThere(ctx context.Context, root, branch, pin string) there {
	merge, err := refreshbranch.Merged(ctx, p.Top, branch)
	if err != nil {
		skipFile(p, root, err)
	}
	switch {
	case merge.Here: // by a reverted merge, an edit or something else: Git does not say which
		return there{tell: "Tell the user: \"this branch holds the commit of " + branch + " already, but the pin here is " + escapeBraces(pin) + "\"."}
	case merge.Into != "":
		into := escapeBraces(merge.Into)
		return there{
			tell: "Tell the user: \"the branch " + branch + " is merged into " + into + " already; this branch gets it by taking " + into + " in\".",
			step: "take " + into + " in",
		}
	}
	return there{tell: "Tell the user: \"the branch " + branch + " waits for your merge\".", step: "merge it"}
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
