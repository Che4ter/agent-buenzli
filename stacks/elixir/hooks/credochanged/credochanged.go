// Package credochanged is the hook `elixir.credo_changed` (post_edit and post_shell): Credo on the
// Elixir files and `.heex` templates that a tool call changed, in the Mix project of each. The flow
// around it is that of checkrun: only the issues on the lines this call changed, each once per agent of
// a session, and none in a file that the project's own Credo run does not read. The issues of the near-certain checks (blocking) have to be repaired first, the others are
// advisory.
//
// A file that Credo leaves out (a syntax error, or longer than its parse_timeout) is told as not
// checked at every edit, never taken as clean. One run at a time per Mix project, since two would wait
// for each other in `_build`, where the lock and the queue lie.
//
// Env: BUENZLI_CREDO_BUDGET (seconds per file, default 60), BUENZLI_CREDO_LOG (append check
// outcomes, the runner and timings as JSON lines), BUENZLI_CREDO_LOG_STDERR=1 (also log the last
// 500 characters of a failed run's stderr; off by default because it holds compiler output).
package credochanged

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/setupcheck"
)

const (
	// defaultBudget is the deadline of one hook run (option budget_ms; unit: milliseconds). With the
	// end of a killed run and the lookups after it, it stays below projlock.StaleAfter.
	defaultBudget = 60_000
	// budgetVariable caps the Credo run of one file (unit: seconds).
	budgetVariable = "BUENZLI_CREDO_BUDGET"
	// logVariable names the log file of the hook.
	logVariable = "BUENZLI_CREDO_LOG"
	// hookName is the hook field of its log lines.
	hookName = "elixir.credo_changed"
	// probeTimeout is the cap of each Mise probe (unit: time.Duration).
	probeTimeout = 2 * time.Second
	// template ends the name of a HEEx template. Credo parses every file as Elixir and names a template
	// as one it cannot parse; the package's checks (from 0.9.0) read it themselves.
	template = ".heex"
)

// blocking are the checks whose issues block an edit.
var blocking = map[string]bool{"NoSystemClock": true, "NoRawErrorInLogger": true, "CatchAllElse": true}

// Handler is the hook: Credo on every Elixir file and template the event edited, below the project
// root. Issues of the blocking checks come back as Block, the rest as Context.
func Handler() model.Handler { return check(runCredo, listCredo).Edits() }

// check is Credo, run by credo, on the files that list names.
func check(credo credoRunner, list credoLister) checkrun.Check {
	return checkrun.Check{
		Hook:        hookName,
		LogVariable: logVariable,
		Language:    "Elixir",
		Kind:        "Elixir file or template",
		Tool:        "Credo",
		Header:      "Credo on the lines you just changed (advisory; `mix credo --strict` is the gate):",
		BlockHeader: "Credo (blocking checks) on the lines you just changed; fix before continuing:",
		Place:       "Mix project",
		Suffixes:    []string{".ex", ".exs", template},
		Budget:      defaultBudget,
		Lock:        statePaths,
		Group: func(ctx context.Context, job checkrun.Job, top string, files []string) checkrun.Groups {
			return checkrun.PerFile(func(top, file string) (root, skip string) {
				if generated(top, file) {
					return "", "generated or vendored code"
				}
				if root = findRoot(ctx, file); root == "" {
					return "", "no folder with mix.exs and lib above it"
				}
				return root, ""
			})(ctx, job, top, files)
		},
		Run: checkrun.Each(func(ctx context.Context, job checkrun.Job, u checkrun.Unit) checkrun.Outcome {
			r := &run{credo: credo, list: list, job: job, unit: u}
			r.check(ctx)
			return r.out
		}),
		Plan: plan,
	}
}

// statePaths are the lock and the queue of the Mix project at root.
func statePaths(_, root string) (lock, queue string) {
	build := filepath.Join(root, "_build")
	_ = os.MkdirAll(build, 0o777) // Mix's own folder, not a private one; the run meets the same error and tells it
	return filepath.Join(build, ".credo-hook.lock"), filepath.Join(build, ".credo-hook.pending")
}

// plan is what the run would do with the files of u. It asks Mise, which only reads.
func plan(ctx context.Context, u checkrun.Unit) (steps []string, skip string) {
	mix, err := mixrun.Resolve(ctx, u.Root, nil, probeTimeout)
	if err != nil {
		return nil, fmt.Sprintf("told as not checked: %s (%s)", whyNoMix, err.Error())
	}
	for _, f := range u.Files {
		steps = append(steps, fmt.Sprintf("would run: %s (runner %s; not run by explain)", strings.Join(credoArgs(mix, relTo(u.Root, f)), " "), mix.Runner))
	}
	steps = append(steps, "issues of a file that the project's own Credo run does not read (`included` of its config) are dropped")
	return append(steps, "issues of the blocking checks ("+strings.Join(slices.Sorted(maps.Keys(blocking)), ", ")+") stop the edit"), ""
}

// The reasons for a file that was not checked, beside those of a run (failedRun) and of a file that
// Credo left out (unreadError).
const (
	whyNoMix  = "mise cannot resolve mix"
	whyBudget = budgetVariable + " is no number of seconds"
)

// mixFileCap bounds the read of a mix.exs or mix.lock (unit: bytes).
const mixFileCap = 1 << 20

// A run is the state of the check of one Mix project.
type run struct {
	credo credoRunner
	list  credoLister
	job   checkrun.Job
	unit  checkrun.Unit
	mix   mixrun.Command
	out   checkrun.Outcome

	asked bool     // whether list was asked
	gate  []string // its answer, nil without one
}

// miss notes that files were not checked for reason, told once per project.
func (r *run) miss(reason string, files ...string) {
	for _, f := range files {
		r.out.Gaps = append(r.out.Gaps, r.job.Once(r.unit.Root, reason, r.job.Name(f)))
	}
}

// namesCredo reports whether a mix.exs or mix.lock from the folder root up to top names Credo.
// The top of an umbrella holds the mix.lock of its apps. A file that cannot be read names it: then the
// agent is told rather than not.
func namesCredo(top, root string) bool {
	for dir := root; ; dir = filepath.Dir(dir) {
		for _, name := range []string{"mix.exs", "mix.lock"} {
			text, err := fileio.Read(filepath.Join(dir, name), mixFileCap)
			if err != nil && !errors.Is(err, fs.ErrNotExist) || bytes.Contains(text, []byte("credo")) {
				return true
			}
		}
		if dir == top || dir == filepath.Dir(dir) || !project.Inside(top, dir) {
			return false
		}
	}
}

// unable is miss for a reason that stops the check of every file.
func (r *run) unable(reason string, files []string) {
	r.miss(reason, files...)
	r.out.Unable = true
}

// record is a log line about the file.
func (r *run) record(file, outcome string, rec map[string]any) map[string]any {
	line := map[string]any{"root": r.unit.Root, "file": relTo(r.unit.Root, file), "outcome": outcome}
	if r.mix.Runner != "" {
		line["runner"] = r.mix.Runner
	}
	maps.Copy(line, rec)
	return line
}

// check runs Credo on each file of the project.
func (r *run) check(ctx context.Context) {
	files := r.unit.Files
	budget, ok := fileBudget()
	if !ok {
		r.job.Log(ctx, map[string]any{"root": r.unit.Root, "outcome": "error", "reason": whyBudget})
		r.unable(whyBudget, files)
		return
	}
	mix, err := mixrun.Resolve(ctx, r.unit.Root, nil, probeTimeout)
	switch {
	case err != nil && ctx.Err() != nil:
		r.job.Log(ctx, map[string]any{"root": r.unit.Root, "outcome": "timeout", "step": "mise"})
		r.out.Late = files
		return
	case err != nil:
		r.job.Log(ctx, map[string]any{"root": r.unit.Root, "outcome": "skipped", "reason": whyNoMix, "detail": err.Error()})
		r.unable(whyNoMix, files)
		return
	}
	r.mix = mix
	for i, f := range files {
		if ctx.Err() != nil {
			r.out.Late = append(r.out.Late, files[i:]...)
			return
		}
		switch stop := r.file(ctx, f, budget); {
		case stop == whyNoCredo && !namesCredo(r.unit.Top, r.unit.Root):
			r.out.Silent = "the project does not use Credo"
			return
		case stop != "":
			r.unable(stop, files[i:])
			return
		}
	}
}

// file runs Credo on the file, at most budget; stop is the reason when it cannot run in the project at
// all.
func (r *run) file(ctx context.Context, file string, budget time.Duration) (stop string) {
	t0 := r.job.Now()
	issues, err := r.credo(ctx, r.unit.Root, relTo(r.unit.Root, file), budget, r.mix)
	seconds := math.Round(r.job.Now().Sub(t0).Seconds()*100) / 100
	var failed *failedRun
	var left *unreadError
	switch {
	case errors.Is(err, errTimeout):
		r.job.Log(ctx, r.record(file, "timeout", map[string]any{"seconds": seconds}))
		// Told, also for a file from the queue: it had its run, and would take the next one's time too.
		r.out.Gaps = append(r.out.Gaps, r.job.Late(r.job.Name(file))...)
		return ""
	case errors.As(err, &left):
		r.job.Log(ctx, r.record(file, "unread", map[string]any{"seconds": seconds, "reason": left.reason}))
		r.out.Gaps = append(r.out.Gaps, checkrun.Gap{Head: r.job.NotChecked(left.reason), Text: r.job.Name(file)})
		return ""
	case errors.As(err, &failed):
		r.job.Log(ctx, r.record(file, "error", failed.record()))
		if failed.reason == whyDeps || failed.reason == whyNoCredo {
			return failed.reason
		}
		r.miss(failed.reason, file)
		return ""
	case err != nil:
		r.job.Log(ctx, r.record(file, "error", map[string]any{"detail": err.Error(), "error": string(errkind.Of(err))}))
		r.miss(whyFailed, file)
		return ""
	}
	rec := r.record(file, "checked", map[string]any{"seconds": seconds})
	if strings.HasSuffix(file, template) {
		// A template that is Elixir too, such as {@inner_content}, does parse: Credo's own checks know
		// nothing of templates.
		all := len(issues)
		issues = slices.DeleteFunc(issues, issue.fromCredo)
		if n := all - len(issues); n > 0 {
			rec["of_credo"] = n
		}
		if len(issues) == 0 && olderThanTemplates(ctx, r.unit.Root) {
			const why = "the package before 0.9.0 reads no .heex file"
			r.job.Log(ctx, r.record(file, "unread", map[string]any{"seconds": seconds, "reason": why}))
			r.out.Silent = "the setup check tells the user: " + why
			return ""
		}
	}
	if !strings.HasSuffix(file, template) && len(issues) > 0 && !r.inGate(ctx, file, budget, rec) { // no run reads a template by itself
		rec["not_in_included"] = len(issues)
		issues = nil
	}
	for _, i := range issues {
		r.out.Findings = append(r.out.Findings, checkrun.Finding{Scope: file, Message: i.Message, Code: i.name(), Block: blocking[i.name()],
			Places: []checkrun.Place{{File: file, First: i.Line, Last: i.Line}}})
	}
	r.out.Checked = true
	r.out.Scopes = append(r.out.Scopes, checkrun.Scope{Path: file, Answered: true, Log: rec})
	return ""
}

// inGate reports whether the project's own Credo run reads the file: what the config leaves out of
// `included` is not told. Without an answer it is true, so an issue is told rather than lost, and rec,
// the file's log line, says why there is none.
func (r *run) inGate(ctx context.Context, file string, budget time.Duration, rec map[string]any) bool {
	if !r.asked {
		r.asked = true
		files, err := r.list(ctx, r.unit.Root, budget, r.mix)
		if err != nil {
			rec["included"] = "not known: " + err.Error()
		}
		r.gate = files
	}
	if len(r.gate) == 0 {
		return true
	}
	info, err := os.Stat(file)
	if err != nil {
		return true
	}
	return slices.ContainsFunc(r.gate, func(name string) bool {
		path := filepath.FromSlash(name)
		if !filepath.IsAbs(path) {
			path = filepath.Join(r.unit.Root, path)
		}
		if path == file {
			return true
		}
		if !strings.EqualFold(filepath.Base(path), filepath.Base(file)) {
			return false
		}
		other, err := os.Stat(path) // a link or another spelling of the same file
		return err == nil && os.SameFile(info, other)
	})
}

// fileBudget is the cap for the Credo run of one file; ok is false when the environment holds no
// number of seconds.
func fileBudget() (budget time.Duration, ok bool) {
	text, set := os.LookupEnv(budgetVariable)
	if !set {
		return defaultBudget * time.Millisecond, true
	}
	n, err := strconv.ParseUint(strings.TrimSpace(text), 10, 31)
	return time.Duration(n) * time.Second, err == nil && n > 0
}

// olderThanTemplates reports whether the project at root pins a version of the package whose checks
// read no template; false for a pin that names no version or cannot be read. An app of an umbrella is
// pinned at the umbrella's root.
func olderThanTemplates(ctx context.Context, root string) bool {
	if outer, err := setupcheck.MixRoot(ctx, root, ""); err == nil && outer != "" {
		root = outer
	}
	pin, err := setupcheck.PinnedVersion(root)
	if err != nil {
		return false
	}
	_, err = versions.Parse(pin)
	return err == nil && !versions.AtLeastMinor(pin, 0, 9)
}

// relTo is path relative to root, or path when it has none.
func relTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}
