// Package vetchanged is the hook `go.vet_changed` (post_edit and post_shell): gofmt and go vet on the
// Go files that a tool call changed, in the module of the nearest go.mod above each (a go.work does not
// count). The flow around the tools is that of checkrun: advisory, on the lines changed since HEAD, each
// finding once per agent of a session.
//
// A file that build constraints exclude on this host gets gofmt only; one below testdata or vendor and
// a generated one get neither. Code that does not load or parse is left to the agent, which sees it
// from its own edits. Every other reason for something unchecked is told (see gonotice).
//
// The children run with GOPROXY=off, so nothing is downloaded, and with GOWORK=off when the go.work in
// effect does not list the module (see gowork). One run at a time per module: its lock and its queue
// live in the plugin data folder, else in the user cache folder, never in the project.
//
// Env: BUENZLI_GO_LOG (append the outcome, tool, file, timing and finding count of each step as
// JSON lines).
package vetchanged

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/golayout"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

const (
	// defaultBudget is the deadline of one hook run (option budget_ms; unit: milliseconds).
	defaultBudget = 30_000
	// maxSource is the largest file that gofmt gets (unit: bytes; not measured).
	maxSource = 16 << 20
	// logVariable names the log file of the Go hooks.
	logVariable = "BUENZLI_GO_LOG"
	// hookName is the hook field of its log lines.
	hookName = "go.vet_changed"
	// header starts the message.
	header = "gofmt and go vet on the Go lines you changed (format those lines; gofmt -w formats the whole file):"
)

// Handler is the hook: gofmt and go vet on every Go file the event edited, inside the project root, as
// advisory context.
func Handler() model.Handler { return check(goTools{}).Edits() }

// check is gofmt and go vet, run by t.
func check(t tools) checkrun.Check {
	return checkrun.Check{
		Hook:        hookName,
		LogVariable: logVariable,
		Language:    "Go",
		Kind:        "Go file",
		Tool:        "gofmt and go vet",
		Header:      header,
		Place:       "module",
		Suffixes:    []string{".go"},
		Budget:      defaultBudget,
		SinceHead:   true, // a change of a signature makes a call elsewhere wrong
		Lock:        statePaths,
		Group:       checkrun.PerFile(moduleOf),
		Run: checkrun.Each(func(ctx context.Context, job checkrun.Job, u checkrun.Unit) checkrun.Outcome {
			r := &run{tools: t, job: job, unit: u}
			r.check(ctx)
			return r.out
		}),
		Plan: plan,
	}
}

// moduleOf is the module root of the Go file, or why the file is not one to check. top is the project
// root, "" without one.
func moduleOf(top, file string) (root, skip string) {
	mod, err := golayout.NearestModule(filepath.Dir(file), top)
	if err != nil || mod == "" {
		return "", "no go.mod above it"
	}
	from := top
	if from == "" {
		from = mod
	}
	if why := skipReason(from, mod, file); why != "" {
		return "", string(why)
	}
	return mod, ""
}

// statePaths are the lock and queue files of the module at mod: in the plugin data folder, else
// the user cache folder; "" when there is neither.
func statePaths(dataDir, mod string) (lock, queue string) {
	dir := filepath.Join(dataDir, "go-vet")
	if dataDir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", ""
		}
		dir = filepath.Join(cache, "buenzli", "go-vet")
	}
	sum := sha256.Sum256([]byte(gonotice.Resolve(mod))) // one lock however an agent reached the module
	name := hex.EncodeToString(sum[:])[:16]
	return filepath.Join(dir, name+".lock"), filepath.Join(dir, name+".queue")
}

// plan is what the run would do with the files of u.
func plan(_ context.Context, u checkrun.Unit) (steps []string, skip string) {
	var dirs []string
	for _, f := range u.Files {
		steps = append(steps, fmt.Sprintf("would run: gofmt -d on %s (not run by explain)", gotool.RelTo(u.Root, f)))
		if d := filepath.Dir(f); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	for _, d := range dirs {
		steps = append(steps, fmt.Sprintf("would run: go vet on the package in %s, with GOPROXY=off (not run by explain); not for a file that this host's build leaves out", gotool.RelTo(u.Root, d)))
	}
	return append(steps,
		"workspace: not probed by explain; go vet runs with GOWORK=off when the go.work in effect does not list the module",
		"module cache: not probed by explain; when go cannot load a package because of the module's dependencies, the hook tells the command that fixes it",
		"silent while a package does not load or parse by its own fault"), ""
}

// A run is the state of the check of one module.
type run struct {
	tools
	job  checkrun.Job
	unit checkrun.Unit
	out  checkrun.Outcome
}

// The parts of the check, as a message names them.
const (
	gofmt = "gofmt"
	goVet = "go vet"
)

// miss notes that tool did not check the folders or files at paths for cause; "" is both tools.
func (r *run) miss(tool string, cause gonotice.Cause, paths ...string) {
	job := r.job
	if tool != "" {
		job = job.For(tool)
	}
	r.out.Gaps = append(r.out.Gaps, gonotice.Gaps(job, r.unit.Root, cause, paths...)...)
}

// quiet notes that code which does not load or parse was not checked.
func (r *run) quiet() { r.out.Silent = "the agent sees from its own edits what does not load or parse" }

// record is a log line of tool about file, a path relative to the module, "" for the module.
func (r *run) record(tool, file string, rec map[string]any) map[string]any {
	rec["module"], rec["tool"] = r.unit.Root, tool
	if file != "" {
		rec["file"] = file
	}
	return rec
}

func (r *run) seconds(t0 time.Time) float64 {
	return math.Round(r.job.Now().Sub(t0).Seconds()*100) / 100
}

// failed logs why a step of tool stopped: skipped (no go binary, toolchain not available, output over
// the cap), timeout or error, with the failure as detail.
func (r *run) failed(ctx context.Context, tool, file string, err error) {
	rec := map[string]any{"outcome": "error", "detail": err.Error()}
	switch {
	case errors.Is(err, errNoGo):
		rec["outcome"], rec["reason"] = "skipped", "no go binary"
	case errors.Is(err, gotool.ErrToolchain):
		rec["outcome"], rec["reason"] = "skipped", "toolchain not available"
	case errors.Is(err, errCut):
		rec["outcome"], rec["reason"] = "skipped", "output over the cap"
	case errors.Is(err, errTimeout):
		rec["outcome"] = "timeout"
	default:
		rec["error"] = string(errkind.Of(err))
	}
	r.job.Log(ctx, r.record(tool, file, rec))
}

// folders is the package folders of files, each once.
func folders(files []string) (dirs []string) {
	for _, f := range files {
		if d := filepath.Dir(f); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// check runs gofmt on each file and go vet on each package that holds one which this host builds.
func (r *run) check(ctx context.Context) {
	mod, files := r.unit.Root, r.unit.Files
	goroot, err := r.goroot(ctx, mod)
	if err == nil && ctx.Err() == nil {
		var workErr error
		r.tools, workErr = r.forModule(ctx, mod)
		if workErr != nil && ctx.Err() == nil {
			r.job.Log(ctx, map[string]any{"module": mod, "outcome": "error", "step": "go.work", "detail": workErr.Error(), "error": string(errkind.Of(workErr))})
		}
	}
	switch {
	case ctx.Err() != nil || errors.Is(err, errTimeout):
		r.failed(ctx, "go", "", errTimeout)
		r.out.Late = files
		return
	case err != nil:
		r.failed(ctx, "go", "", err)
		r.out.Unable = true
		if cause := failureCause(err, err.Error()); cause != "" {
			r.miss("", cause, folders(files)...)
		} else {
			r.quiet()
		}
		return
	}
	for _, f := range files {
		r.format(ctx, goroot, f)
	}
	built := r.built(ctx, files)
	for _, dir := range folders(built) {
		r.vetPackage(ctx, dir, built)
	}
}

// late notes that there was no time for files.
func (r *run) late(files ...string) {
	for _, f := range files {
		if !slices.Contains(r.out.Late, f) {
			r.out.Late = append(r.out.Late, f)
		}
	}
}

// format runs gofmt on the file.
func (r *run) format(ctx context.Context, goroot, file string) {
	rel, t0 := gotool.RelTo(r.unit.Root, file), r.job.Now()
	source, err := fileio.Read(file, maxSource)
	if err != nil {
		r.failed(ctx, gofmt, rel, err)
		r.miss(gofmt, gonotice.GofmtUnreadable, file)
		return
	}
	hunks, err := r.gofmt(ctx, goroot, file, source)
	if err != nil {
		r.failed(ctx, gofmt, rel, err)
		switch {
		case errors.Is(err, errTimeout):
			r.late(file)
		case errors.Is(err, errSyntax):
			r.quiet()
		case errors.Is(err, errNoGofmt):
			r.miss(gofmt, gonotice.GofmtMissing, file)
		default:
			r.miss(gofmt, gonotice.GofmtFailed, file)
		}
		return
	}
	if len(hunks) > 0 {
		finding := checkrun.Unformatted(gofmt, file, hunks)
		finding.Reach = 1 // a new line in an aligned block makes the lines beside it the unformatted ones
		r.out.Findings = append(r.out.Findings, finding)
	}
	r.out.Checked = true
	r.out.Scopes = append(r.out.Scopes, checkrun.Scope{Path: file, Answered: true,
		Log: r.record(gofmt, rel, map[string]any{"outcome": "checked", "seconds": r.seconds(t0)})})
}

// built is those of files that the build on this host takes in; all when that is not known.
func (r *run) built(ctx context.Context, files []string) []string {
	leftOut, err := r.leftOut(ctx, r.unit.Root, files)
	if err != nil {
		r.failed(ctx, "go list", "", err)
	}
	return slices.DeleteFunc(slices.Clone(files), func(f string) bool {
		if !slices.Contains(leftOut, f) {
			return false
		}
		r.miss(goVet, gonotice.VetExcludedFile, f)
		r.job.Log(ctx, r.record("vet", gotool.RelTo(r.unit.Root, f), map[string]any{"outcome": "skipped", "reason": string(reasonBuildIgnored)}))
		return true
	})
}

// vetPackage runs go vet on the package in dir, which holds some of files.
func (r *run) vetPackage(ctx context.Context, dir string, files []string) {
	mod := r.unit.Root
	rel, t0 := gotool.RelTo(mod, dir), r.job.Now()
	stopped := func(err error, output string) {
		r.failed(ctx, "vet", rel, err)
		switch cause := failureCause(err, output); {
		case errors.Is(err, errTimeout):
			mine := slices.DeleteFunc(slices.Clone(files), func(f string) bool { return filepath.Dir(f) != dir })
			if r.job.Now().Sub(t0) < r.job.Budget()/2 {
				r.late(mine...)
				return
			}
			// Told, also for a file from the queue: it had its run, and would take the next one's time too.
			for _, f := range mine {
				r.out.Gaps = append(r.out.Gaps, r.job.Late(r.job.Name(f))...)
			}
		case cause == "":
			r.quiet()
		default:
			r.miss(goVet, cause, dir)
		}
	}
	// notLoaded notes the cause in the module's dependencies, if output of a go command names one.
	notLoaded := func(output string) bool {
		cause, line, ok := gonotice.ClassifyIn(mod, output)
		if ok {
			r.job.Log(ctx, r.record("vet", rel, map[string]any{"outcome": "skipped", "reason": string(cause), "detail": line, "seconds": r.seconds(t0)}))
			r.miss("", cause)
		}
		return ok
	}
	ip, err := r.importPath(ctx, mod, dir)
	if err != nil {
		output := ""
		var le *loadError
		if errors.As(err, &le) {
			if notLoaded(le.stderr) {
				return
			}
			output = le.stderr // go list reports the package's own errors only
		}
		stopped(err, output)
		return
	}
	res, err := r.vet(ctx, mod, ip)
	if err != nil {
		stopped(err, "")
		return
	}
	found, failed, notCompiling, err := parseVet(res)
	if err != nil {
		stopped(fmt.Errorf("%w: %w", errFailed, err), "")
		return
	}
	if notCompiling {
		output := withoutJSON(res.stderr + "\n" + res.stdout)
		switch {
		case notLoaded(output):
		case !codeProblem(output):
			stopped(fmt.Errorf("%w: go vet exit %d: %s", errFailed, res.code, gotool.FirstLine(res.stderr)), "")
		default:
			r.job.Log(ctx, r.record("vet", rel, map[string]any{"outcome": "skipped", "reason": "does not compile",
				"detail": gotool.FirstLine(res.stderr), "seconds": r.seconds(t0)}))
			if stoppedByAnother(output, mod, dir, ip) {
				r.miss(goVet, gonotice.VetDependency, dir)
			} else {
				r.quiet()
			}
		}
		return
	}
	for _, f := range found {
		file := gotool.InModule(mod, f.file)
		if filepath.Dir(file) != dir || skipReason(mod, mod, file) == reasonGenerated {
			continue // a dependency's build error is not this package's finding
		}
		r.out.Findings = append(r.out.Findings, checkrun.Finding{Scope: dir, Message: f.message, Code: f.check,
			Places: []checkrun.Place{{File: file, First: f.line, Last: f.line}}})
	}
	rec := r.record("vet", rel, map[string]any{"outcome": "checked", "seconds": r.seconds(t0)})
	if len(failed) > 0 {
		names := slices.Sorted(maps.Keys(failed))
		why := make([]string, len(names))
		for i, name := range names {
			why[i] = name + ": " + failed[name]
		}
		rec["analyzers_failed"] = strings.Join(why, "; ")
		for _, gap := range gonotice.Gaps(r.job.For(goVet), mod, gonotice.VetAnalyzerFailed, dir) {
			gap.Text += " (" + strings.Join(names, ", ") + ")"
			r.out.Gaps = append(r.out.Gaps, gap)
		}
	}
	r.out.Checked = true
	r.out.Scopes = append(r.out.Scopes, checkrun.Scope{Path: dir, Answered: len(failed) == 0, Log: rec})
}

// failureCause is the cause of the notice for a go step (go env, go list, go vet) that failed with
// err; output is what the go command printed. "" is code that does not load or parse, and a step out
// of time, which has no cause.
func failureCause(err error, output string) gonotice.Cause {
	switch {
	case errors.Is(err, errNoGo):
		return gonotice.VetNoGo
	case errors.Is(err, gotool.ErrToolchain):
		return gonotice.VetNoToolchain
	case errors.Is(err, errCut):
		return gonotice.VetOverCap
	case errors.Is(err, errTimeout), codeProblem(output):
		return ""
	}
	return gonotice.VetFailed
}
