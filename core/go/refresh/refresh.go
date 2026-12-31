package refresh

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refreshbranch"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// Move is one move of a project's pin.
type Move struct {
	Root     string // the project's folder in the temporary worktree; the only one a mover writes to
	UserRoot string // the project's folder in the user's working tree; what a relative path in the config means
	Old, New string // the pin as the project writes it, and the release tag that replaces it
}

// Moved is what a mover did.
type Moved struct {
	Paths     []string // files written and removed, or a folder for all that changed in it; slash-separated and relative to Move.Root
	Notes     []Note   // what the user should know
	Changelog []byte   // the playbook's CHANGELOG.md at Move.New; nil when it could not be read (then a note says why)
}

// Note is one thing a move tells the user.
type Note struct {
	Text string // one sentence; it goes into the report and the commit message
	Err  error  // why, or nil; for the report only, since it can name local paths
}

func (n Note) String() string {
	if n.Err == nil {
		return n.Text
	}
	return n.Text + ": " + n.Err.Error()
}

// A Mover moves one kind of pin. Both methods get a folder of the temporary worktree, which holds
// the commit HEAD and nothing uncommitted.
type Mover interface {
	// Pin returns the version pinned at root, or found false when the project has no pin of this
	// kind. A pin the refresh cannot move is a *Refused, whose steps name the release tag to.
	Pin(root, to string) (version string, found bool, err error)
	// Move changes the pin and writes the rules of the new version below m.Root.
	Move(ctx context.Context, m Move, stderr io.Writer) (Moved, error)
}

// moveError is a Mover.Move that failed or refused while nobody stopped the refresh.
type moveError struct {
	to  string // the release tag
	err error
}

func (e *moveError) Error() string { return e.err.Error() }
func (e *moveError) Unwrap() error { return e.err }

// Step is a point a refresh has passed.
type Step string

// The steps in their order. A refresh that is refused, has nothing to do or fails passes only the
// first ones.
const (
	StepLooked          Step = "looked"
	StepWorktreeAdded   Step = "worktree added"
	StepPinRead         Step = "pin read"
	StepMoved           Step = "moved"
	StepCommitted       Step = "committed"
	StepWorktreeRemoved Step = "worktree removed"
	StepBranchMade      Step = "branch made"
)

// Options are the parts of a refresh; the zero value refreshes a project that pins the playbook in
// buenzli.toml.
type Options struct {
	Rules   fetchrules.Options
	Movers  map[string]Mover // by stack, beside the one for buenzli.toml
	Version string           // the version to move to; "" is this binary's own
	TempDir string           // where the temporary worktree goes; "" is the system's folder
	After   func(Step)       // called after each step; nil for none
}

// Result is what a refresh did.
type Result struct {
	Branch      string   // the new branch; "" when the pin was at New already
	Base        string   // the commit it starts from, HEAD of the project
	BaseBranch  string   // the branch HEAD is on; "" when it is detached
	Old, New    string   // the pin before and after
	Files       []string // changed files, as `git diff --name-only` names them (from the Git top)
	Dirty       []string // those of Files with uncommitted changes in the working tree; they are not in the branch
	DirtyConfig string   // an uncommitted buenzli.toml that is not one of Files, from the Git top; else ""
	ByRef       bool     // the pin moved is the ref of buenzli.toml
	Notes       []string // what the user should know, the mover's notes first
	Changelog   []byte   // see Moved
	Rules       RuleChanges
	Replaced    []Replaced // rules that own rules of the project replace, and that are not what they were
	CI          []string   // lines of the project's workflows that install another version, or do not say which
	CIUnread    bool       // a workflow could not be read, so CI may lack lines; Notes says so
	Auto        bool       // [refresh] auto is set
}

// place is a project in its repository.
type place struct {
	root string // the project's folder, absolute
	top  string // the Git top
	rel  string // root below top, slash-separated; "" for the top itself
	head string // the commit HEAD
	on   string // the branch of HEAD; "" when it is detached
}

// Run moves the pin of the project at root to the version of the options, writes that version's
// rules and commits both on a new branch that starts at HEAD. All of it happens in a temporary
// worktree; the user's working tree, index, stash, current branch and existing branches stay as
// they are, and nothing is merged or pushed.
//
// A state that does not allow the refresh is a *Refused. After any error, a cancelled ctx included,
// there is no branch and no temporary worktree.
func (o Options) Run(ctx context.Context, root string, stderr io.Writer) (Result, error) {
	target, err := o.target()
	if err != nil {
		return Result{}, err
	}
	at, err := look(ctx, root)
	if err != nil {
		return Result{}, err
	}
	branch := refreshbranch.Name(target.New, at.rel)
	if err := o.passed(ctx, StepLooked); err != nil {
		return Result{}, err
	}
	res, commit, err := o.commit(ctx, at, target, branch, stderr)
	if err != nil || commit == "" {
		return res, err
	}
	if err := o.passed(ctx, StepWorktreeRemoved); err != nil {
		return Result{}, err
	}
	if err := makeBranch(ctx, at.top, branch, commit); err != nil {
		return Result{}, err
	}
	res.Branch = branch
	if o.After != nil {
		o.After(StepBranchMade)
	}
	return res, nil
}

// passed reports step s and returns the error of a ctx that ended meanwhile.
func (o Options) passed(ctx context.Context, s Step) error {
	if o.After != nil {
		o.After(s)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("refresh stopped: %w", err)
	}
	return nil
}

// goal is the version a refresh moves to.
type goal struct {
	New string // its release tag
	v   versions.V
}

func (o Options) target() (goal, error) {
	binary := cmp.Or(o.Version, version.String())
	v, tag, ok := versions.Release(binary)
	if !ok {
		return goal{}, &Refused{
			Reason: fmt.Sprintf("this binary is %q, not a final release", binary),
			Steps:  []string{"update the agent-buenzli plugin to a final release", "run `buenzli refresh` again"},
		}
	}
	return goal{New: tag, v: v}, nil
}

// look finds the project at root in its repository.
func look(ctx context.Context, root string) (place, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return place{}, fmt.Errorf("find the project's folder: %w", err)
	}
	line := func(args ...string) (string, error) {
		out, err := git(ctx, root, args...)
		return strings.TrimSuffix(out, "\n"), err
	}
	at := place{root: root}
	if at.top, err = line("rev-parse", "--show-toplevel"); err != nil {
		return place{}, fmt.Errorf("find the Git repository of %s: %w", root, err)
	}
	if at.rel, err = line("rev-parse", "--show-prefix"); err != nil {
		return place{}, fmt.Errorf("find %s in its Git repository: %w", root, err)
	}
	at.rel = strings.TrimSuffix(at.rel, "/")
	if at.head, err = line("rev-parse", "HEAD"); err != nil {
		return place{}, fmt.Errorf("find the commit to start from (is there one yet?): %w", err)
	}
	if at.on, err = line("branch", "--show-current"); err != nil {
		return place{}, fmt.Errorf("find the branch of HEAD: %w", err)
	}
	return at, nil
}

// again is the last step of a refusal that the user can clear away.
const again = "run `buenzli refresh` again"

// refuseTaken is a *Refused when Git could not make the refresh branch: it is there already, local or
// remote, or another ref is in its way.
func refuseTaken(ctx context.Context, top, branch string) error {
	found, err := refreshbranch.Exists(ctx, top, branch)
	if err != nil {
		return fmt.Errorf("look for the branch %s: %w", branch, err)
	}
	if found {
		return refuseThere(ctx, top, branch)
	}
	obstacle, err := refreshbranch.InTheWay(ctx, top, branch)
	if err != nil {
		return fmt.Errorf("look for refs in the way of the branch %s: %w", branch, err)
	}
	return refuseObstacle(ctx, top, branch, obstacle)
}

// refuseThere is the *Refused for a refresh branch that is there already.
func refuseThere(ctx context.Context, top, branch string) error {
	const pruned = "if the remote has deleted it already, `git fetch --prune <remote>` removes what is left of it here"
	there := "the branch " + branch + " is there already"
	// a look-up that fails says no more than that the branch is there
	switch merge, _ := refreshbranch.Merged(ctx, top, branch); {
	case merge.Here:
		return &Refused{
			Reason: there + ", and this branch holds its commit, but the pin here is older",
			Steps: []string{
				"where a remote has the branch too, look again: `git fetch <remote>`, then `git log HEAD..<remote>/" + branch +
					"`; if that shows a commit, stop, since the next step would lose it",
				"delete the branch with `git branch -d " + branch + "` (never -D), then on the remote",
				pruned, again,
			},
		}
	case merge.Into != "":
		return &Refused{
			Reason: there + ", and it is merged into " + merge.Into,
			Steps:  []string{"take " + merge.Into + " into this branch: that brings the refresh"},
		}
	}
	return &Refused{Reason: there, Steps: []string{
		"read it and merge it, or keep it for later",
		"to start afresh, delete it, on the remote too, and " + again + "; its commits that are merged nowhere are lost",
		pruned,
	}}
}

// refuseObstacle is a *Refused for what refreshbranch.InTheWay found, nil for nothing.
func refuseObstacle(ctx context.Context, top, branch string, obstacle refreshbranch.Obstacle) error {
	switch {
	case obstacle.Ref == "":
		return nil
	case obstacle.File != "":
		return &Refused{
			Reason: obstacle.Ref + ", a ref that Git cannot read, is in the way of the branch " + branch,
			Steps:  []string{"delete the file " + obstacle.File, again},
		}
	case obstacle.Ref == "refs/heads/"+branch:
		return refuseThere(ctx, top, branch)
	}
	return &Refused{
		Reason: obstacle.Ref + " is in the way of the branch " + branch,
		Steps:  []string{"rename that branch (`git branch -m <old name> <new name>`), or delete it if nobody needs it", again},
	}
}

// commit does everything that needs the temporary worktree and removes it on every way out. The
// commit is on no branch yet; "" with a nil error is a pin that is at the target already. A pin that
// has to move is a *Refused when branch cannot be made (refuseTaken), before the mover runs.
func (o Options) commit(ctx context.Context, at place, to goal, branch string, stderr io.Writer) (res Result, commit string, err error) {
	wt, err := addWorktree(ctx, at.top, at.head, o.TempDir)
	if err != nil {
		return Result{}, "", err
	}
	defer func() {
		if rerr := wt.remove(ctx); rerr != nil {
			if err != nil {
				rerr = fmt.Errorf("%v; then %w", err, rerr)
			}
			res, commit, err = Result{}, "", rerr
		}
	}()
	if err := wt.checkOut(ctx); err != nil {
		return Result{}, "", err
	}
	if err := o.passed(ctx, StepWorktreeAdded); err != nil {
		return Result{}, "", err
	}
	if err := wt.requireFolder(ctx, at.rel); err != nil {
		return Result{}, "", err
	}
	root := filepath.Join(wt.dir, filepath.FromSlash(at.rel))
	mover, old, err := o.findPin(root, to)
	if err != nil {
		return Result{}, "", err
	}
	res = Result{Base: at.head, BaseBranch: at.on, Old: old, New: to.New}
	if mover == nil {
		return res, "", nil
	}
	if err := refuseTaken(ctx, at.top, branch); err != nil {
		return Result{}, "", err
	}
	if err := o.passed(ctx, StepPinRead); err != nil {
		return Result{}, "", err
	}
	_, res.ByRef = mover.(rulesMover)
	before, beforeErr := ruleItems(root)
	moved, err := mover.Move(ctx, Move{Root: root, UserRoot: at.root, Old: old, New: to.New}, stderr)
	if err != nil {
		if ctx.Err() == nil { // else the user stopped it
			err = &moveError{to: to.New, err: err}
		}
		return Result{}, "", err
	}
	for _, n := range moved.Notes {
		res.Notes = append(res.Notes, n.String())
	}
	res.Changelog = moved.Changelog
	after, afterErr := ruleItems(root)
	if err := cmp.Or(beforeErr, afterErr); err != nil {
		res.Notes = append(res.Notes, fmt.Sprintf("The rule ids could not be compared: %v", err))
	} else {
		res.Rules = compareRules(before, after)
		own, err := ownRules(root)
		if err != nil {
			res.Notes = append(res.Notes, fmt.Sprintf("Which own rules replace a rule of the playbook is not known: %v", err))
		}
		res.Replaced = replacedRules(own, before, after)
	}
	ci, ciNotes, unread := ciLines(wt.dir, to.New)
	res.CIUnread = unread
	res.CI, res.Notes = ci, append(res.Notes, ciNotes...)
	res.Auto = autoSet(root)
	if err := o.passed(ctx, StepMoved); err != nil {
		return Result{}, "", err
	}
	commit, err = wt.commit(ctx, root, moved.Paths, commitMessage(old, to.New, moved.Notes))
	if err != nil {
		return Result{}, "", err
	}
	if res.Files, err = wt.changed(ctx, commit); err != nil {
		return Result{}, "", err
	}
	if res.Dirty, err = uncommitted(ctx, at.top, res.Files); err != nil {
		return Result{}, "", err
	}
	// A pin outside buenzli.toml leaves that file out of the commit, and it still says which rules
	// are written.
	if config := path.Join(at.rel, projconfig.Name); !slices.Contains(res.Files, config) {
		dirty, err := uncommitted(ctx, at.top, []string{config})
		if err != nil {
			return Result{}, "", err
		}
		if len(dirty) > 0 {
			res.DirtyConfig = config
		}
	}
	if err := o.passed(ctx, StepCommitted); err != nil {
		return Result{}, "", err
	}
	return res, commit, nil
}

// autoSet reports whether the buenzli.toml at root sets [refresh] auto; no file or a file that
// cannot be read sets nothing.
func autoSet(root string) bool {
	cfg, err := projconfig.Read(root)
	if err != nil {
		return false
	}
	auto, err := cfg.RefreshAuto()
	return err == nil && auto
}

// Refusal says why Run would refuse the pin of the project at root, with the steps by hand; "" when
// it would not. It reads the files at root, where Run reads HEAD, and only what the pin needs: a
// link below deps, a changed branch or a missing commit is still Run's to refuse.
func (o Options) Refusal(root string) (reason string, steps []string, err error) {
	to, err := o.target()
	if err == nil {
		_, _, err = o.findPin(root, to)
	}
	var r *Refused
	if errors.As(err, &r) {
		return r.Reason, r.Steps, nil
	}
	return "", nil, err
}

// findPin returns the mover of the one pin at root and the pin, or a nil mover when the pin is at
// the target already.
func (o Options) findPin(root string, to goal) (Mover, string, error) {
	movers := []Mover{rulesMover{rules: o.Rules}}
	for _, stack := range slices.Sorted(maps.Keys(o.Movers)) {
		movers = append(movers, o.Movers[stack])
	}
	var mover Mover
	var pin string
	for _, m := range movers {
		p, found, err := m.Pin(root, to.New)
		if err != nil {
			return nil, "", err
		}
		if !found {
			continue
		}
		if mover != nil {
			return nil, "", &Refused{
				Reason: fmt.Sprintf("HEAD pins agent-buenzli twice in this folder (%q and %q)", pin, p),
				Steps:  []string{"move both pins to " + to.New + " and write the rules by hand, as the upgrading section of its CHANGELOG says"},
			}
		}
		mover, pin = m, p
	}
	if mover == nil {
		return nil, "", &Refused{Reason: "HEAD holds no agent-buenzli pin in this folder", Steps: []string{
			"commit the file that holds the pin, if it is not committed yet",
			"or name the folder that holds it: `buenzli refresh --root <folder>`",
		}}
	}
	v, err := versions.Parse(pin)
	if err != nil {
		return nil, "", fmt.Errorf("read the pin: %w", err)
	}
	switch v.Compare(to.v) {
	case 0:
		return nil, pin, nil
	case 1:
		return nil, "", &Refused{
			Reason: fmt.Sprintf("the pin %s is newer than this binary (%s)", pin, to.New),
			Steps:  []string{"update the agent-buenzli plugin instead of the pin"},
		}
	}
	return mover, pin, nil
}

// uncommitted returns those of files (from the Git top) that differ from HEAD in the user's index
// or working tree, untracked ones included. It writes nothing, the index's times included.
func uncommitted(ctx context.Context, top string, files []string) ([]string, error) {
	args := append([]string{"status", "-z", "--no-renames", "--untracked-files=all", "--"}, files...)
	out, err := git(ctx, top, gitrun.ReadOnly(args...)...)
	if err != nil {
		return nil, fmt.Errorf("look for uncommitted changes: %w", err)
	}
	var paths []string
	for entry := range strings.SplitSeq(out, "\x00") {
		if len(entry) > 3 { // "XY <path>" (git-status(1), -z and Short Format; Git 2.56.1, read 2026-12-24)
			paths = append(paths, entry[3:])
		}
	}
	return paths, nil
}

// makeBranch creates branch at commit and never changes one that exists: the empty old value means
// that the ref must not exist (git-update-ref(1), DESCRIPTION; Git 2.56.1, read 2026-12-24), so of
// two refreshes at the same time one is refused. A cancel does not interrupt it: the branch is made
// or not, and the answer says which.
func makeBranch(ctx context.Context, top, branch, commit string) error {
	ctx = context.WithoutCancel(ctx)
	_, err := git(ctx, top, "update-ref", "refs/heads/"+branch, commit, "")
	if err == nil {
		return nil
	}
	var refused *Refused
	if errors.As(refuseTaken(ctx, top, branch), &refused) {
		return refused
	}
	return fmt.Errorf("make the branch %s: %w", branch, err)
}
