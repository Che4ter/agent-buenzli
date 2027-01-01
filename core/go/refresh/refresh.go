package refresh

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/ownrules"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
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

// A Mover finds and moves one kind of pin.
type Mover interface {
	refreshplan.Source
	// Move changes the pin and writes the rules of the new version below m.Root, a folder of the
	// temporary worktree, which holds the commit HEAD and nothing uncommitted.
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
	StepPlanned         Step = "planned"
	StepWorktreeAdded   Step = "worktree added"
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
	if err := o.passed(ctx, StepLooked); err != nil {
		return Result{}, err
	}
	top, err := openRepository(ctx, at.top)
	if err != nil {
		return Result{}, err
	}
	plan, err := o.plan(ctx, top, at, target)
	if err != nil {
		return Result{}, err
	}
	res := Result{Base: at.head, BaseBranch: at.on, Old: plan.Pin.Version, New: target, ByRef: plan.By == ""}
	if plan.State == refreshplan.Current {
		res.ByRef = false
		return res, nil
	}
	if err := o.passed(ctx, StepPlanned); err != nil {
		return Result{}, err
	}
	commit, err := o.commit(ctx, top, at, plan, &res, stderr)
	if err != nil {
		return Result{}, err
	}
	if err := o.passed(ctx, StepWorktreeRemoved); err != nil {
		return Result{}, err
	}
	if err := makeBranch(ctx, at, plan, commit); err != nil {
		return Result{}, err
	}
	res.Branch = plan.Branch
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

// target is the release tag a refresh moves to.
func (o Options) target() (string, error) {
	binary := cmp.Or(o.Version, version.String())
	_, tag, ok := versions.Release(binary)
	if !ok {
		return "", &Refused{
			Reason: fmt.Sprintf("this binary is %q, not a final release", binary),
			Steps:  []string{"update the agent-buenzli plugin to a final release", again},
		}
	}
	return tag, nil
}

// look finds the project at root in its repository.
func look(ctx context.Context, root string) (place, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return place{}, fmt.Errorf("find the project's folder: %w", err)
	}
	line := func(args ...string) (string, error) {
		out, err := gitWhere(ctx, root, args...)
		return strings.TrimSuffix(out, "\n"), err
	}
	at := place{root: root}
	// One call for all four; where it fails, the calls one by one say what is missing.
	if out, err := line("rev-parse", "--show-toplevel", "--show-prefix", "HEAD", "--symbolic-full-name", "HEAD"); err == nil {
		// A folder's name can hold a line end: then these are more lines.
		if l := strings.Split(out, "\n"); len(l) == 4 {
			on, onBranch := strings.CutPrefix(l[3], "refs/heads/")
			if onBranch || l[3] == "HEAD" { // HEAD: detached
				at.top, at.rel, at.head = l[0], strings.TrimSuffix(l[1], "/"), l[2]
				if onBranch {
					at.on = on
				}
				return at, nil
			}
		}
	}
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

// requireFolder refuses a project whose folder is not in HEAD. Git's own tree is asked, not the disk,
// so a committed link never leads out of the worktree.
func (at place) requireFolder(ctx context.Context, top repository) error {
	if at.rel == "" {
		return nil
	}
	out, err := top.git(ctx, "ls-tree", "--full-tree", at.head, "--", at.rel)
	if err != nil {
		return fmt.Errorf("find the project's folder in HEAD: %w", err)
	}
	if !strings.HasPrefix(out, "040000 ") { // the mode of a folder; a submodule has another
		return &Refused{Reason: fmt.Sprintf("the folder %q is not in HEAD", at.rel), Steps: []string{
			"commit the folder with its agent-buenzli pin", again,
		}}
	}
	return nil
}

// again is the last step of a refusal that the user can clear away.
const again = "run `buenzli refresh` again"

// plan is what to do about the pin of the project at, Ready or Current; every other state is a *Refused.
func (o Options) plan(ctx context.Context, top repository, at place, to string) (refreshplan.Plan, error) {
	if err := at.requireFolder(ctx, top); err != nil {
		return refreshplan.Plan{}, err
	}
	sources := map[string]refreshplan.Source{}
	for stack, m := range o.Movers {
		sources[stack] = m
	}
	// It starts from HEAD whatever the working tree holds; the report names what is not committed.
	plan := refreshplan.Make(ctx, refreshplan.Request{Top: at.top, Rel: at.rel, Commit: at.head, To: to, Git: top.git, Sources: sources})
	return plan, refusal(plan)
}

// refusal says why the command does not carry out plan, nil when it does.
func refusal(plan refreshplan.Plan) error {
	there := "the branch " + plan.Branch + " is there already"
	const pruned = "if the remote has deleted it already, `git fetch --prune <remote>` removes what is left of it here"
	switch plan.State {
	case refreshplan.Current:
		return nil
	case refreshplan.Newer:
		return &Refused{
			Reason: fmt.Sprintf("the pin %s is newer than this binary (%s)", plan.Pin.Version, plan.To),
			Steps:  []string{"update the agent-buenzli plugin instead of the pin"},
		}
	case refreshplan.Waiting: // a look-up of its merge that failed says no less
		if plan.Into != "" {
			return &Refused{
				Reason: there + ", and it is merged into " + plan.Into,
				Steps:  []string{"take " + plan.Into + " into this branch: that brings the refresh"},
			}
		}
		return &Refused{Reason: there, Steps: []string{
			"read it and merge it, or keep it for later",
			"to start afresh, delete it, on the remote too, and " + again + "; its commits that are merged nowhere are lost",
			pruned,
		}}
	case refreshplan.LeftOver:
		return &Refused{
			Reason: there + ", and this branch holds its commit, but the pin here is older",
			Steps: []string{
				"where a remote has the branch too, look again: `git fetch <remote>`, then `git log HEAD..<remote>/" + plan.Branch +
					"`; if that shows a commit, stop, since the next step would lose it",
				"delete the branch with `git branch -d " + plan.Branch + "` (never -D), then on the remote",
				pruned, again,
			},
		}
	case refreshplan.Blocked:
		if plan.Obstacle.File != "" {
			return &Refused{
				Reason: plan.Obstacle.Ref + ", a ref that Git cannot read, is in the way of the branch " + plan.Branch,
				Steps:  []string{"delete the file " + plan.Obstacle.File, again},
			}
		}
		return &Refused{
			Reason: plan.Obstacle.Ref + " is in the way of the branch " + plan.Branch,
			Steps:  []string{"rename that branch (`git branch -m <old name> <new name>`), or delete it if nobody needs it", again},
		}
	case refreshplan.ByHand, refreshplan.LockBehind:
		return plan.Refused
	}
	return plan.Err
}

// commit does everything that needs the temporary worktree and removes it on every way out. It
// carries out plan and fills res; the commit is on no branch yet.
func (o Options) commit(ctx context.Context, top repository, at place, plan refreshplan.Plan, res *Result, stderr io.Writer) (commit string, err error) {
	wt, err := addWorktree(ctx, top, at.head, o.TempDir)
	if err != nil {
		return "", err
	}
	defer func() {
		if rerr := wt.remove(ctx); rerr != nil {
			if err != nil {
				rerr = fmt.Errorf("%v; then %w", err, rerr)
			}
			commit, err = "", rerr
		}
	}()
	if err := wt.open(ctx); err != nil {
		return "", err
	}
	if err := wt.checkOut(ctx); err != nil {
		return "", err
	}
	if err := o.passed(ctx, StepWorktreeAdded); err != nil {
		return "", err
	}
	root := filepath.Join(wt.dir, filepath.FromSlash(at.rel))
	move := rulesMover{rules: o.Rules}.Move
	if plan.By != "" {
		move = o.Movers[plan.By].Move
	}
	before, beforeErr := ruleItems(root)
	moved, err := move(ctx, Move{Root: root, UserRoot: at.root, Old: res.Old, New: res.New}, stderr)
	if err != nil {
		if ctx.Err() == nil { // else the user stopped it
			err = &moveError{to: res.New, err: err}
		}
		return "", err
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
		own, err := ownrules.Of(root)
		if err != nil {
			res.Notes = append(res.Notes, fmt.Sprintf("Which own rules replace a rule of the playbook is not known: %v", err))
		}
		res.Replaced = replacedRules(own, before, after)
	}
	ci, ciNotes, unread := ciLines(wt.dir, res.New)
	res.CIUnread = unread
	res.CI, res.Notes = ci, append(res.Notes, ciNotes...)
	res.Auto = autoSet(root)
	if err := o.passed(ctx, StepMoved); err != nil {
		return "", err
	}
	if err := wt.open(ctx); err != nil {
		return "", err
	}
	commit, err = wt.commit(ctx, root, moved.Paths, commitMessage(res.Old, res.New, moved.Notes))
	if err != nil {
		return "", err
	}
	if res.Files, err = wt.changed(ctx, commit); err != nil {
		return "", err
	}
	if res.Dirty, err = uncommitted(ctx, top, res.Files); err != nil {
		return "", err
	}
	// A pin outside buenzli.toml leaves that file out of the commit, and it still says which rules
	// are written.
	if config := path.Join(at.rel, projconfig.Name); !slices.Contains(res.Files, config) {
		dirty, err := uncommitted(ctx, top, []string{config})
		if err != nil {
			return "", err
		}
		if len(dirty) > 0 {
			res.DirtyConfig = config
		}
	}
	if err := o.passed(ctx, StepCommitted); err != nil {
		return "", err
	}
	return commit, nil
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

// uncommitted returns those of files (from the Git top) that differ from HEAD in the user's index
// or working tree, untracked ones included. It writes nothing, the index's times included.
func uncommitted(ctx context.Context, top repository, files []string) ([]string, error) {
	args := append([]string{"status", "-z", "--no-renames", "--untracked-files=all", "--"}, files...)
	out, err := top.git(ctx, gitrun.ReadOnly(args...)...)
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
func makeBranch(ctx context.Context, at place, plan refreshplan.Plan, commit string) error {
	ctx = context.WithoutCancel(ctx)
	top, err := openRepository(ctx, at.top) // again: the project's tools ran meanwhile
	if err != nil {
		return fmt.Errorf("make the branch %s: %w", plan.Branch, err)
	}
	_, err = top.git(ctx, "update-ref", "refs/heads/"+plan.Branch, commit, "")
	if err == nil {
		return nil
	}
	var refused *Refused
	if errors.As(refusal(plan.Look(ctx, at.top, at.rel)), &refused) {
		return refused
	}
	return fmt.Errorf("make the branch %s: %w", plan.Branch, err)
}
