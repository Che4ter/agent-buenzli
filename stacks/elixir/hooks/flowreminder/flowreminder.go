// Package flowreminder is the post_edit hook `elixir.flow_reminder`: an advisory reminder, never a block.
//
// When an edit touches a LiveView module (a `.ex` file under lib/*_web/live/ of the Mix root) and
// two or more LiveView modules have changed in the branch with no spec among the changed files
// (the spec globs of buenzli.toml [spec], else the defaults), Handle answers a short text: a
// five-column mini table and a pointer to SPEC-01 for a full spec. It goes out once per session
// (the state file of core/go/sentstate, keyed by session; no data dir or no session id: every
// time) and is recorded only when it fits what is left of the harness budget.
//
// "Changed in the branch" is read with read-only Git calls: the diff against the merge base with
// origin/HEAD, else main, else master, plus untracked files; none found: the working tree against
// HEAD. No Git or a failing Git is silent, with one log line (rule INPUT-01). An unusable
// buenzli.toml is logged and the default spec globs are used.
package flowreminder

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/globs"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/sentstate"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// gitTimeout bounds each read-only git call (unit: time.Duration).
const gitTimeout = 10 * time.Second

// gitBudget bounds the whole git phase of one Handle call (unit: time.Duration).
const gitBudget = 8 * time.Second

// liveGlobs name the LiveView modules, relative to the Mix root (an umbrella root holds the apps).
var liveGlobs = []string{"lib/*_web/live/**/*.ex", "apps/*/lib/*_web/live/**/*.ex"}

const (
	stateKey = "flow-reminder"
	sentMark = "sent"
)

// Handle is the post_edit hook `elixir.flow_reminder`.
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	return handle(ctx, ev, env, gitBudget)
}

// handle is Handle with the git phase bounded by budget.
func handle(ctx context.Context, ev model.Event, env model.HookEnv, budget time.Duration) (model.Decision, error) {
	if ev.Kind != model.PostEdit || len(ev.Edits) == 0 {
		return model.Decision{}, nil
	}
	root := env.StackRoots["elixir"]
	if root == "" {
		root = cmp.Or(ev.Root, ev.Start, ev.Cwd)
	}
	if root == "" {
		return model.Decision{}, nil
	}
	rep := env.Explain
	edited := false
	for _, e := range ev.Edits {
		if rel, ok := project.Rel(root, e.Path); ok && isLive(rel) {
			edited = true
		}
	}
	if !edited {
		rep.Line(2, "decision: nothing (no edited file is a LiveView module)")
		return model.Decision{}, nil
	}
	// the once-per-session state first: a sent reminder costs no git call
	st := sentstate.Open(env.DataDir, sentstate.FlowReminder, "flow_reminder", root, ev.SessionID)
	if st.Sent()[stateKey] != "" {
		rep.Line(2, "decision: nothing (already sent this session)")
		return model.Decision{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	top, prefix, err := toplevel(ctx, root)
	var changed []string
	if err == nil {
		changed, err = changedFiles(ctx, top)
	}
	if err != nil {
		speccheck.LogSkipped(ctx, "(git)", err)
		rep.Line(2, "decision: nothing (the branch changes cannot be read: %s)", errkind.Of(err))
		return model.Decision{}, nil
	}
	g, err := speccheck.LoadGlobs(root)
	if err != nil {
		speccheck.LogSkipped(ctx, "buenzli.toml", err)
		g = speccheck.DefaultGlobs()
	}
	var live []string
	for _, p := range changed {
		if g.IsSpecAt(p, prefix) {
			rep.Line(2, "decision: nothing (a spec is in the branch: %s)", p)
			return model.Decision{}, nil
		}
		if rel, ok := under(p, prefix); ok && isLive(rel) {
			live = append(live, p)
		}
	}
	if len(live) < 2 {
		rep.Line(2, "decision: nothing (%d LiveView module changed in the branch)", len(live))
		return model.Decision{}, nil
	}
	slices.Sort(live)
	msg := reminder(live)
	if env.Budget.Max > 0 && env.Budget.Len(msg) > env.Room {
		rep.Line(2, "decision: the reminder does not fit the budget now, tried again on the next edit")
		return model.Decision{}, nil
	}
	if rep.Enabled() {
		rep.Line(2, "decision: would send the flow reminder (%d LiveView modules)", len(live))
		return model.Decision{}, nil
	}
	st.Add(ctx, map[string]string{stateKey: sentMark}) // the key is constant: a sent reminder is never compared again
	return model.Decision{Context: []string{msg}}, nil
}

func reminder(live []string) string {
	var b strings.Builder
	b.WriteString("Flow reminder: ")
	b.WriteString(strconv.Itoa(len(live)))
	b.WriteString(" LiveView modules changed in this branch (")
	b.WriteString(strings.Join(live, ", "))
	b.WriteString(") and no spec is in the branch. A change across screens starts from a written flow; this table is the minimum:\n\n")
	b.WriteString("| Flow | Screen | Actor | Reads from | Updated by |\n")
	b.WriteString("|---|---|---|---|---|\n")
	b.WriteString("|  |  |  |  |  |\n\n")
	b.WriteString("For a full spec (screens, actors and data flow), follow SPEC-01.")
	return b.String()
}

func isLive(rel string) bool {
	for _, g := range liveGlobs {
		if globs.Matches(g, rel) {
			return true
		}
	}
	return false
}

// under is p (relative to the Git toplevel) relative to the Mix root, which lies at prefix below
// the toplevel ("." when it is the toplevel); false when p is outside the root.
func under(p, prefix string) (string, bool) {
	if prefix == "." {
		return p, true
	}
	if strings.HasPrefix(p, prefix+"/") {
		return strings.TrimPrefix(p, prefix+"/"), true
	}
	return "", false
}

// toplevel is the Git toplevel of root and the root's path below it ("." when equal).
func toplevel(ctx context.Context, root string) (top, prefix string, err error) {
	out, _, code, err := gitrun.Run(ctx, root, []string{"rev-parse", "--show-toplevel"}, gitTimeout, false)
	if err != nil {
		return "", "", err
	}
	if code != 0 {
		return "", "", errNoRepo
	}
	top = strings.TrimSpace(string(out))
	if r, err := filepath.EvalSymlinks(top); err == nil {
		top = r
	}
	rel, ok := project.Rel(top, fileio.Lenient(root)) // Rel keeps a link given as the last element
	if !ok {
		return "", "", errNoRepo
	}
	return top, rel, nil
}

// changedFiles are the files changed in the branch and not deleted, relative to the Git toplevel
// top, "/"-separated and sorted.
func changedFiles(ctx context.Context, top string) ([]string, error) {
	root := top
	set := map[string]bool{}
	add := func(read func([]byte) []string, args ...string) error {
		out, _, code, err := gitrun.Run(ctx, root, args, gitTimeout, false)
		if err != nil {
			return err
		}
		if code != 0 {
			return errGit
		}
		for _, p := range read(out) {
			set[filepath.ToSlash(p)] = true
		}
		return nil
	}
	// --numstat, not --name-only: see gitrun.ReadOnly
	diffed := func(against string) error {
		return add(gitrun.NumstatPaths, "diff", "--numstat", "--no-renames", "--diff-filter=d", "-z", against)
	}
	if base := mergeBase(ctx, root); base != "" {
		if err := diffed(base); err != nil {
			return nil, err
		}
	}
	untracked := func(out []byte) []string {
		return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	}
	if err := add(untracked, "ls-files", "--others", "--exclude-standard", "-z"); err != nil {
		return nil, err
	}
	if len(set) == 0 {
		if err := diffed("HEAD"); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	slices.Sort(out)
	return out, nil
}

// mergeBase is the merge base of HEAD and the first of origin/HEAD, main, master that exists, or "".
func mergeBase(ctx context.Context, root string) string {
	var bases []string
	if out, _, code, err := gitrun.Run(ctx, root, []string{"symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"}, gitTimeout, false); err == nil && code == 0 {
		if ref := strings.TrimSpace(string(out)); ref != "" {
			bases = append(bases, ref)
		}
	}
	bases = append(bases, "main", "master")
	for _, b := range bases {
		if _, _, code, err := gitrun.Run(ctx, root, []string{"rev-parse", "--verify", "-q", b + "^{commit}"}, gitTimeout, false); err != nil || code != 0 {
			continue
		}
		out, _, code, err := gitrun.Run(ctx, root, []string{"merge-base", b, "HEAD"}, gitTimeout, false)
		if err == nil && code == 0 {
			if sha := strings.TrimSpace(string(out)); sha != "" {
				return sha
			}
		}
	}
	return ""
}

type flowError string

func (e flowError) Error() string { return string(e) }

const (
	errNoRepo = flowError("not a Git work tree")
	errGit    = flowError("git exited non-zero")
)
