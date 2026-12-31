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
// budget (option budget_ms, default 20000) is told at every commit. The
// flow around cargo-deny is that of checkrun.
//
// Env: BUENZLI_RUST_LOG (append the outcome, workspace and timing of each run as JSON lines).
package denycommit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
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
	// maxFolders is how many workspaces without time the message names, maxMistakes how many errors
	// of a configuration (count): enough to act on, the rest is counted.
	maxFolders, maxMistakes = 5, 3
)

// args is the arguments of the cargo call, run in the workspace's folder.
var args = []string{"deny", "--offline", "--locked", "--format", "json", "check", "bans", "licenses", "sources"}

// handCommand is the command a person or an agent runs to see what args checks.
const handCommand = "cargo deny --locked check bans licenses sources"

// Handler is the hook: on a pre_shell event whose command runs `git commit`, cargo-deny's errors in
// the workspaces whose manifests, lock file or configuration changed, as advisory context.
func Handler() model.Handler { return check(cargoproj.Seams{}).Commit() }

// check is cargo-deny on the workspaces of a commit, with the seams of its runs.
func check(seams cargoproj.Seams) checkrun.Check {
	files := make([]string, len(watched))
	for i, name := range watched {
		files[i] = cargoproj.Named(name)
	}
	return checkrun.Check{
		Hook:        hookName,
		LogVariable: cargoproj.LogVariable,
		Language:    "Rust",
		Kind:        "Cargo manifest",
		Tool:        "cargo deny",
		// The commit touches the dependencies or their rules, but an error may have been there before.
		Header: "cargo deny finds these errors in the workspace (some may be older than this commit):",
		Place:  "workspace",
		Files:  files,
		Budget: defaultBudget,
		Whole:  true,
		Group:  workspaces,
		Run: func(ctx context.Context, job checkrun.Job, units []checkrun.Unit) []checkrun.Outcome {
			return run(ctx, seams, job, units)
		},
		Plan:      plan,
		StillOpen: stillOpen,
		Clock:     seams.Clock,
	}
}

// plan is what run would do with u.
func plan(_ context.Context, u checkrun.Unit) (steps []string, skip string) {
	return []string{
		"rules: " + cargoproj.RelativeTo(u.Top, configOf(u.Root, u.Top)),
		"would run: cargo " + strings.Join(args, " ") + " (not run by explain)",
	}, ""
}

// run runs cargo-deny in each workspace.
func run(ctx context.Context, seams cargoproj.Seams, job checkrun.Job, units []checkrun.Unit) []checkrun.Outcome {
	out := make([]checkrun.Outcome, len(units))
	var late []int
	for i, u := range units {
		if out[i] = deny(ctx, seams, job, u); out[i].Log["outcome"] == timedOut {
			late = append(late, i)
		}
	}
	var folders []string
	for _, i := range late[:min(len(late), maxFolders)] {
		folders = append(folders, job.Where(units[i].Root))
	}
	named := strings.Join(folders, ", ")
	if left := len(late) - len(folders); left > 0 {
		named += fmt.Sprintf(" and %d more folders", left)
	}
	for _, i := range late { // one line for all of them
		out[i].Gaps = append(out[i].Gaps, checkrun.Gap{Late: true, Text: job.NotChecked("time") + ": " + named + ". Run there: " + handCommand})
	}
	return out
}

// timedOut is the outcome in the log of a workspace that the budget left out.
const timedOut = "timeout"

// deny runs cargo-deny in the workspace u. The gap of one that ran out of time is run's to tell.
func deny(ctx context.Context, seams cargoproj.Seams, job checkrun.Job, u checkrun.Unit) (o checkrun.Outcome) {
	t0 := job.Now()
	var out toolrun.Output
	err := ctx.Err()
	if err == nil {
		out, err = seams.Runner()(ctx, toolrun.Call{Dir: u.Root, Name: "cargo", Args: args, MaxErr: maxOutput})
	}
	rep := decode(out.Stderr)
	where := job.Where(u.Root)
	o.Log = map[string]any{"workspace": u.Root, "outcome": "checked", "code": out.Code, "errors": len(rep.errors),
		"seconds": math.Round(job.Now().Sub(t0).Seconds()*100) / 100}
	miss := func(reason cargoproj.Reason, detail, text string) {
		o.Log["outcome"], o.Log["reason"], o.Log["detail"] = "not_checked", string(reason), detail
		o.Gaps = append(o.Gaps, checkrun.Gap{Key: cargoproj.NoticeKey(u.Root, reason, detail), Text: text})
	}
	switch {
	case out.StderrTruncated:
		miss(outputUnread, "", job.NotChecked("its output is too long for this hook")+": "+where+". Run there: "+handCommand)
	case rep.finished && (out.Code == 0 || len(rep.errors) > 0):
		o.Checked = true
		o.Findings = findings(u.Root, where, rep.errors)
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		o.Log["outcome"] = timedOut
	default:
		o.Findings = findings(u.Root, where, rep.errors) // it ended early: what it found until then stands
		reason, detail := failure(rep, out, err, u.Root, configOf(u.Root, u.Top))
		miss(reason, detail, cargoproj.Notice(where, reason, detail))
	}
	return o
}

// findings is the errors of the workspace folder root, which a message calls where.
func findings(root, where string, errs []denyError) []checkrun.Finding {
	out := make([]checkrun.Finding, len(errs))
	for i, e := range errs {
		text := e.text
		if e.through != "" {
			text += ", through " + e.through
		}
		if where != "the project root" {
			text += " [" + where + "]"
		}
		out[i] = checkrun.Finding{Key: reported.Key{File: root, Message: "cargo deny: " + e.id}, Text: text}
	}
	return out
}

// failure is why cargo-deny gave no answer, or none that the hook can read.
func failure(rep report, out toolrun.Output, err error, root, config string) (cargoproj.Reason, string) {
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

// mistakesIn is the first mistakes of the configuration file name, each with its line.
func mistakesIn(name string, mistakes []mistake) string {
	var parts []string
	for i, m := range mistakes {
		if i == maxMistakes {
			parts = append(parts, fmt.Sprintf("%d more", len(mistakes)-i))
			break
		}
		parts = append(parts, fmt.Sprintf("%s:%d: %q: %s", name, m.line, m.span, m.text))
	}
	return strings.Join(parts, "; ")
}

// stillOpen is the line for n errors that the agent was told before.
func stillOpen(n int) string {
	if n == 1 {
		return "cargo deny: 1 error told before is still open in the workspace."
	}
	return fmt.Sprintf("cargo deny: %d errors told before are still open in the workspace.", n)
}
