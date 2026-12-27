// Package denycommit is the PreToolUse hook `rust.deny_commit` (pre_shell): before a shell command
// that runs `git commit`, cargo-deny on the workspaces whose dependencies or rules for them the
// commit may change, reporting its errors, each once per session and agent.
//
// It looks at the Git worktree of each `git commit` invocation, as rust.clippy_commit does. A
// workspace is checked when it has a cargo-deny configuration and one of its Cargo.toml files, its
// Cargo.lock or that configuration differs from HEAD. The checks are bans, licenses and sources,
// offline and with the lock file as it is; the advisories need a database from the network, so they
// belong in CI. cargo-deny judges the whole workspace: an error may be older than the commit, and
// the message says so.
//
// The hook is advisory (context, never a block) and fails open. A workspace that was not checked
// (no cargo-deny, a crate that is not downloaded, a configuration it cannot read, ...) is told once
// per agent of a session, under the keys that the other Rust hooks use too; running out of the
// budget (option budget_ms, default 20000) is told at every commit.
//
// Env: BUENZLI_RUST_LOG (append the outcome, workspace and timing of each run as JSON lines).
package denycommit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/gitcmd"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// defaultBudget is the deadline of one hook run (option budget_ms; unit: milliseconds).
	defaultBudget = 20_000
	// maxOutput is the largest output of cargo-deny that is read (unit: bytes). The largest of six
	// public workspaces was 2.8 MiB, with 150 warnings.
	maxOutput = 32 << 20
	// hookName is the hook field of its log lines.
	hookName = "rust.deny_commit"
	// outputUnread is the reason for a workspace whose output was over maxOutput.
	outputUnread cargoproj.Reason = "deny_output_unread"
)

// args is the arguments of the cargo call, run in the workspace's folder.
var args = []string{"deny", "--offline", "--locked", "--format", "json", "check", "bans", "licenses", "sources"}

// handCommand is the command a person or an agent runs to see what args checks.
const handCommand = "cargo deny --locked check bans licenses sources"

// hook is the seams of one run. The zero hook is the binary's.
type hook struct {
	cargoproj.Seams
}

// Handler is the hook: on a pre_shell event whose command runs `git commit`, cargo-deny's errors in
// the workspaces whose manifests, lock file or configuration changed, as advisory context.
func Handler() model.Handler { return hook{}.handle }

// item is a piece of the message that is told once.
type item struct {
	key  reported.Key
	text string
}

// run is the state of one hook run: what it found and what it did not check.
type run struct {
	hook
	ev       model.Event
	env      model.HookEnv
	base     string // what a message names folders from
	findings []item
	skipped  []item
	late     []string // told at every commit
	unread   []string // the workspaces that the budget left out, as a message names them
}

func (h hook) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PreShell {
		return model.Decision{}, nil
	}
	dirs := gitcmd.CommitDirs(ev.Command, ev.Cwd)
	budget := time.Duration(max(1, env.Options.Int("budget_ms", defaultBudget))) * time.Millisecond
	if env.Explain.Enabled() {
		explainRun(ctx, env, dirs, budget)
		return model.Decision{}, nil
	}
	if len(dirs) == 0 {
		return model.Decision{}, nil
	}
	r := &run{hook: h, ev: ev, env: env, base: cmp.Or(ev.Root, ev.Cwd)}
	r.examine(ctx, dirs, budget)
	return r.decision(ctx), nil // the budget does not end the record of what was told
}

// examine checks the commits in the folders dirs within the budget.
func (r *run) examine(ctx context.Context, dirs []string, budget time.Duration) {
	ctx, cancel := context.WithDeadline(ctx, r.Now().Add(budget))
	defer cancel()
	var tops []string // several commits in one worktree are one check
	for _, dir := range dirs {
		c, err := lookUp(ctx, r.env, dir)
		if c.top != "" && slices.Contains(tops, c.top) {
			continue
		}
		tops = append(tops, c.top)
		where := r.where(cmp.Or(c.top, dir))
		switch {
		case err != nil && r.env.OffIn(dir, c.top):
			r.log(ctx, map[string]any{"outcome": "skipped", "reason": "switched off"})
			continue
		case err != nil && ctx.Err() != nil:
			r.log(ctx, map[string]any{"outcome": "timeout", "step": "changed files"})
			r.late = append(r.late, notchecked.Line("time", "whether a Cargo manifest changed in "+where+"."))
			continue
		case err != nil:
			r.log(ctx, map[string]any{"outcome": "error", "step": "changed files", "detail": err.Error(), "error": string(errkind.Of(err))})
			r.skipped = append(r.skipped, item{
				key:  cargoproj.NoticeKey(cmp.Or(c.top, dir), cargoproj.GitFailed, hookName),
				text: notchecked.Line("git failed", "whether a Cargo manifest changed in "+where+", so cargo-deny did not run."),
			})
			continue
		case len(c.roots) == 0:
			r.log(ctx, map[string]any{"outcome": "skipped", "reason": c.why()})
		}
		for _, root := range c.roots {
			r.deny(ctx, root, configOf(root, c.top))
		}
	}
}

// deny runs cargo-deny in the workspace folder root, whose configuration is the file config, and
// notes what it says.
func (r *run) deny(ctx context.Context, root, config string) {
	t0 := r.Now()
	var out cargoproj.Output
	err := ctx.Err()
	if err == nil {
		out, err = r.Runner()(ctx, cargoproj.Call{Dir: root, Name: "cargo", Args: args, MaxErr: maxOutput})
	}
	rep := decode(out.Stderr)
	rec := map[string]any{"workspace": root, "outcome": "checked", "code": out.Code, "errors": len(rep.errors),
		"seconds": math.Round(r.Now().Sub(t0).Seconds()*100) / 100}
	defer func() { r.log(ctx, rec) }()
	switch {
	case out.StderrTruncated:
		rec["outcome"], rec["reason"] = "not_checked", string(outputUnread)
		r.skipped = append(r.skipped, item{
			key:  cargoproj.NoticeKey(root, outputUnread, ""),
			text: notchecked.Line("cargo-deny's output is too long for this hook", r.where(root)+". Run there: "+handCommand),
		})
	case rep.finished && (out.Code == 0 || len(rep.errors) > 0):
		r.found(root, rep.errors)
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		rec["outcome"] = "timeout"
		r.unread = append(r.unread, r.where(root))
	default:
		r.found(root, rep.errors) // it ended early: what it found until then stands
		reason, detail := failure(rep, out, err, root, config)
		rec["outcome"], rec["reason"], rec["detail"] = "not_checked", string(reason), detail
		r.skipped = append(r.skipped, item{key: cargoproj.NoticeKey(root, reason, detail), text: cargoproj.Notice(r.where(root), reason, detail)})
	}
}

// found notes the errors of the workspace folder root.
func (r *run) found(root string, errs []denyError) {
	for _, e := range errs {
		r.findings = append(r.findings, item{key: reported.Key{File: root, Message: "cargo deny: " + e.id}, text: r.line(root, e)})
	}
}

// failure is why cargo-deny gave no answer, or none that the hook can read.
func failure(rep report, out cargoproj.Output, err error, root, config string) (cargoproj.Reason, string) {
	switch {
	case rep.finished:
		return cargoproj.Unknown, fmt.Sprintf("cargo deny: it ended with code %d and no error that this hook can read", out.Code)
	case len(rep.mistakes) > 0:
		return cargoproj.Unknown, "cargo deny: " + mistakesIn(cargoproj.RelativeTo(root, config), rep.mistakes)
	}
	out.Stderr = []byte(rep.failed)
	reason, detail := cargoproj.Failure(out, err, root, "")
	if reason == cargoproj.Unknown {
		detail = "cargo deny: " + cmp.Or(detail, "it ended without a summary")
	}
	return reason, detail
}

func (r *run) where(root string) string { return cargoproj.Where(r.base, root) }

func (r *run) log(ctx context.Context, rec map[string]any) { cargoproj.LogEvent(ctx, hookName, rec) }
