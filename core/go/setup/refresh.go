package setup

import (
	"cmp"
	"context"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// A Pinner is how a stack pins the playbook where buenzli.toml has no `ref`.
type Pinner interface {
	refreshplan.Source
	// Pinned returns the version the project at root uses, "" when none can be read. Unlike Pin it
	// also knows one that no file of the project names, such as that of a fetched checkout.
	Pinned(root string) (string, error)
}

// Refresh is what an item says about a pin that is older than this binary.
type Refresh struct {
	To    string // the release tag the pin is to move to
	Minor string // the minor version of To, the one a no holds for (Result.DeclineFor)
	Fix   string // the item's fix; it may name {buenzli} and {root}
	// Waiting is whether all there is to do is to take in a refresh that is there, on its branch or on
	// the default branch.
	Waiting bool
}

// upgrade is the way of a pin to this binary's release.
type upgrade struct {
	pin    string
	from   versions.V
	to     versions.V
	tag    string // the release tag of to
	inside bool   // the pin is inside the supported range, so it still works
	auto   bool   // [refresh] auto is set
	onNo   string // what the fix says about a no, where it asks
}

// asks reports whether the command needs a yes first.
func (u upgrade) asks() bool { return u.inside && !u.auto }

// upgrade returns the way of pin, a version the project at root pins; ok is false for a binary
// that is no release, a pin that is no older one, and a buenzli.toml that fetch-rules refuses.
func (p Probe) upgrade(root, pin string) (u upgrade, ok bool) {
	to, tag, ok := versions.Release(cmp.Or(p.binary, version.String()))
	if !ok {
		return upgrade{}, false
	}
	from, err := versions.Parse(pin)
	if err != nil || from.Compare(to) >= 0 {
		return upgrade{}, false
	}
	if _, err := elixirlist.Load(root); err != nil {
		return upgrade{}, false
	}
	read, _ := readConfig(p, root) // Load accepted the file; no answer leaves auto off
	auto, _ := read.parsed.RefreshAuto()
	return upgrade{pin: pin, from: from, to: to, tag: tag, inside: versions.Check(from) == versions.InRange, auto: auto}, true
}

// Refresh says what to do about pin, the version an item names for the project at root; false for
// nothing. What that is comes from the plan of the project (package refreshplan); here is only
// whether to speak.
//
// A pin inside the supported range still works, so there it is silent for a pre-release pin and in
// a linked Git worktree, a checkout for other work. Without [refresh] auto = true the fix is a
// question there, and it is also silent when only the patch is older, when a refresh branch of the
// same minor version is there already and when a look-up failed. Outside the range a look-up that
// failed keeps the command as the fix: it looks again.
func (p Probe) Refresh(ctx context.Context, root, pin string) (Refresh, bool) {
	u, ok := p.upgrade(root, pin)
	if !ok || u.inside && u.from.Pre != "" || u.asks() && u.from.Major == u.to.Major && u.from.Minor == u.to.Minor {
		return Refresh{}, false
	}
	if u.inside {
		linked, err := project.LinkedWorktree(p.Top)
		if err != nil {
			skipFile(p, filepath.Join(p.Top, ".git"), err) // cannot tell: no offer
		}
		if linked || err != nil {
			return Refresh{}, false
		}
		u.onNo = " On a no run this item's decline command: a no holds for " + u.to.MinorTag() + "."
	}
	plan, ok := p.plan(ctx, root, u)
	if !ok {
		return Refresh{}, false
	}
	there := plan.State == refreshplan.Waiting || plan.State == refreshplan.Merged || plan.State == refreshplan.LeftOver || plan.Earlier != ""
	if u.asks() && (there || plan.Err != nil) {
		return Refresh{}, false
	}
	return Refresh{To: u.tag, Minor: u.to.MinorTag(), Fix: refreshFix(plan, u), Waiting: plan.State == refreshplan.Waiting || plan.State == refreshplan.Merged}, true
}

// plan is the plan for the project at root, computed once per run; false for a root outside the Git
// top and for a plan in which nothing older is left to move.
func (p Probe) plan(ctx context.Context, root string, u upgrade) (refreshplan.Plan, bool) {
	// Git names the branch's folder with links resolved, as `git rev-parse --show-prefix` does.
	rel, ok := project.Rel(p.Top, fileio.Lenient(root))
	if !ok {
		return refreshplan.Plan{}, false
	}
	v, _ := p.Memo("refreshplan\x00"+root, func() (any, error) {
		sources := map[string]refreshplan.Source{}
		for stack, pinner := range p.pinners {
			sources[stack] = pinner
		}
		request := refreshplan.Request{Top: p.Top, Rel: rel, To: u.tag, WorkTree: root, Local: true, Sources: sources}
		plan := refreshplan.Make(ctx, request).InDefaultBranch(ctx, request)
		if plan.Err != nil {
			skipFile(p, root, plan.Err)
		}
		return plan, nil
	})
	plan := v.(refreshplan.Plan)
	return plan, plan.State != refreshplan.Current && plan.State != refreshplan.Newer
}

const (
	// ifRefused follows the command in every fix that names it.
	ifRefused = " If the command refuses or fails, give the user its reason and steps and do not run it again in this session."
	// slowRun follows the command where the move runs the project's own tools.
	slowRun = " The refresh can take up to 20 minutes: run it in the background; a `Branch:` line means the branch is made."
)

// tellUser is a fix that begins with a sentence for the user.
func tellUser(text string) string { return "Tell the user: \"" + Literal(text) + "\"." }

// refreshFix words plan for the agent: the one text for each state in which something is to do.
func refreshFix(plan refreshplan.Plan, u upgrade) string {
	move := "Ask the user one question: move the rules to " + plan.To + "?"
	command := " {buenzli} refresh --root {root}: it moves the pin to " + plan.To +
		" and commits it with the rules on a new branch; the merge is the user's decision." + ifRefused
	if plan.Pin.Slow {
		command += slowRun
	}
	switch plan.State {
	case refreshplan.Waiting:
		text := "the branch " + plan.Branch + " waits for your merge"
		if plan.Into != "" {
			text = "the branch " + plan.Branch + " is merged into " + plan.Into + " already; this branch gets it by taking " + plan.Into + " in"
		}
		return tellUser(text) + " Do not run the refresh again."
	case refreshplan.Merged:
		return tellUser(plan.Into+" pins "+plan.To+" or newer already; this branch gets it by taking "+plan.Into+" in") + " Do not run the refresh again."
	case refreshplan.LeftOver: // with auto too: that setting allows no deletion
		// The look-up saw the remote's branch as last fetched, so it is fetched before the deletion.
		return tellUser("this branch holds the commit of "+plan.Branch+" already, but the pin here is "+u.pin) +
			" Ask the user one question: delete the branch " + plan.Branch + ", here and on the remote, and move the rules to " + plan.To +
			"? On a yes look again where a remote has the branch too: `git fetch <remote>`, then `git log HEAD..<remote>/" + plan.Branch +
			"`; if that shows a commit, stop and tell the user. Else delete the branch with `git branch -d " + plan.Branch +
			"` (never -D), then on the remote, and run" + command + u.onNo
	case refreshplan.Blocked:
		if file := plan.Obstacle.File; file != "" {
			return tellUser("the file "+file+" is a ref that Git cannot read, and it keeps Git from making the branch "+plan.Branch) +
				" Do not run the refresh before they deleted that file."
		}
		return tellUser(plan.Obstacle.Ref+" keeps Git from making the branch "+plan.Branch) +
			" Do not run the refresh before they renamed that branch (`git branch -m <old name> <new name>`) or deleted it."
	case refreshplan.Uncommitted:
		return tellUser(uncommitted(plan.Change)) + " Do not run the refresh before they commit or undo that change: it starts from HEAD."
	case refreshplan.LockBehind:
		return tellUser(plan.Refused.Reason) + " Ask whether to finish that; on a yes" + byHand(plan.Refused.Steps) + u.onNo
	case refreshplan.ByHand:
		text := move + " `buenzli refresh` cannot do it here: " + Literal(oneLine(plan.Refused.Reason)) + ". On a yes, by hand:" + byHand(plan.Refused.Steps)
		if plan.Twice {
			text += " Each of the two pins can have an item here: ask once for both."
		}
		return text + u.onNo
	}
	switch {
	case u.auto:
		return "[refresh] auto is set: without asking first, run" + command + " Tell the user that it ran."
	case u.inside:
		return move + " On a yes run" + command + u.onNo
	}
	return "Run" + command
}

// uncommitted is the sentence about a pin that HEAD does not hold. A pin that is no version is text of
// the project, so it is not repeated.
func uncommitted(c refreshplan.Change) string {
	for _, v := range []*string{&c.Here, &c.Head} {
		if _, err := versions.Parse(*v); err != nil && *v != "" {
			*v = "another one"
		}
	}
	switch {
	case c.Head == "" && c.Here == "":
		return "the change of " + c.File + " is not committed yet, and what HEAD holds of it cannot be used"
	case c.Head == "":
		return "the pin " + c.Here + " in " + c.File + " is not committed yet"
	case c.Here == "":
		return "the pin in " + c.File + " is an uncommitted change, HEAD holds " + c.Head
	}
	return "the pin " + c.Here + " is an uncommitted change of " + c.File + ", HEAD holds " + c.Head
}

// byHand is steps as the end of a sentence.
func byHand(steps []string) string {
	return " " + Literal(oneLine(strings.Join(steps, "; "))) + "."
}
