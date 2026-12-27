// Package vetchanged is the PostToolUse hook `go.vet_changed` (post_edit and post_shell): gofmt
// and go vet on the Go files a tool call changed, reporting only the findings on the lines changed
// since HEAD, each once per session. A file that build constraints exclude on this host gets gofmt
// only.
//
// The hook is advisory (context, never a block) and fails open: a package that does not load or
// parse by its own fault, a file gofmt cannot read and a busy lock behind which the files are queued
// are only logged. No go binary, no gofmt beside it, a file that this host does not build, a package
// that one it imports stopped, an analyzer that failed, a git that cannot compare a file, a module whose toolchain is not installed, output over the cap, the 30 s
// deadline, a go env, go list or go vet that fails for another reason, a lock that cannot be used
// and a queue that cannot be written behind a busy lock are also told, once per agent of a session
// per module and cause, with the package folders left unchecked (see gonotice). A package that go
// list or go vet cannot load because of the module's dependencies (see gonotice) is logged with
// that cause and told once per agent of a session per module and cause (shared with
// staticcheck_commit), with the command that fixes it. The module is the nearest go.mod above the
// edited file (a go.work does not count); the children run in it with GOPROXY=off and
// GOTOOLCHAIN=local, so nothing is downloaded, and with GOWORK=off when the go.work in effect does
// not list the module (see gowork). One run at a time per module: the lock and the queue of files
// edited while it was busy live in the plugin data folder (else the user cache folder), never in
// the project.
//
// Env: BUENZLI_GO_LOG (append the outcome, tool, file, timing and finding count of each step as
// JSON lines).
package vetchanged

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/golayout"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

const (
	// maxFindings is how many findings the message lists (count of findings).
	maxFindings = 12
	// totalBudget is the deadline of one hook run, from its start (unit: time.Duration).
	totalBudget = 30 * time.Second
	// lockWait is how long a busy module lock is waited for (unit: time.Duration).
	lockWait = 10 * time.Second
	// drainMargin is the time before the deadline after which the queue is left for the next run
	// (unit: time.Duration).
	drainMargin = 5 * time.Second
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration).
	lookupCap = 5 * time.Second
	// putBackWait bounds putting files back into the queue once the run's ctx may be done (unit:
	// time.Duration). The queue guard's holders only read or write one small file, so this is ten
	// guard attempts, and it fits in the 15 s between totalBudget and the harness timeout. It also
	// bounds queueing behind a busy lock while ctx is live (a guard still busy then is logged as a
	// timeout). It is one bound per run (projlock.PutBack): after the first put-back that times
	// out, the later ones are skipped and logged as a timeout.
	putBackWait = 2 * time.Second
	// logVariable names the log file of this hook.
	logVariable = "BUENZLI_GO_LOG"
	// hookName is the hook field of its log lines.
	hookName = "go.vet_changed"
	// header starts the message.
	header = "Go checks on the lines you changed:"
)

// hook is the toolchain, clock and limits of one run. The zero hook is the binary's; the unit
// tests set fields.
type hook struct {
	tools    tools                  // nil = goTools{}
	clock    func() time.Time       // nil = time.Now
	total    time.Duration          // 0 = totalBudget
	wait     time.Duration          // 0 = lockWait
	margin   time.Duration          // 0 = drainMargin
	cacheDir func() (string, error) // nil = os.UserCacheDir
	lookup   *changes.Lookup        // set by handle: one for all files of a run
}

func (h hook) now() time.Time {
	if h.clock != nil {
		return h.clock()
	}
	return time.Now() // TIME-01: deadlines and elapsed times of a process run are wall-clock durations
}

func (h hook) toolchain() tools {
	if h.tools != nil {
		return h.tools
	}
	return goTools{}
}

func (h hook) seconds(t0 time.Time) float64 {
	return math.Round(h.now().Sub(t0).Seconds()*100) / 100
}

func logEvent(ctx context.Context, rec map[string]any) {
	hooklog.EventTo(ctx, logVariable, rec, hookName)
}

// Handle is the hook: gofmt and go vet on every Go file the event edited, inside the project root,
// reported on the lines changed since HEAD (each finding once per session) as advisory context.
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	return hook{}.handle(ctx, ev, env)
}

func (h hook) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PostEdit && ev.Kind != model.PostShell {
		return model.Decision{}, nil
	}
	h.lookup = new(changes.Lookup)
	rep := env.Explain
	total := totalBudget
	if h.total > 0 {
		total = h.total
	}
	ctx, cancel := context.WithDeadline(ctx, h.now().Add(total))
	defer cancel()

	byModule := map[string][]string{}
	var order []string
	for _, edited := range ev.Edits {
		mod, why := classify(ev.Root, edited.Path)
		if why != "" {
			rep.Line(2, "file: %s: skipped, %s", edited.Path, why)
			if !rep.Enabled() && why != reasonNotGo {
				logEvent(ctx, map[string]any{"file": edited.Path, "outcome": "skipped", "reason": string(why)})
			}
			continue
		}
		if !slices.Contains(order, mod) {
			order = append(order, mod)
		}
		if !slices.Contains(byModule[mod], edited.Path) {
			byModule[mod] = append(byModule[mod], edited.Path)
		}
	}
	if rep.Enabled() {
		for _, mod := range order {
			h.explainModule(ctx, rep, env.DataDir, mod, byModule[mod])
		}
		return model.Decision{}, nil
	}
	var found []finding
	var putBack projlock.PutBack // one put-back bound for the whole run
	var unchecked gonotice.Unchecked
	for _, mod := range order {
		found = append(found, h.checkModule(ctx, &putBack, env.DataDir, mod, byModule[mod], &unchecked)...)
	}
	if len(found) == 0 && len(unchecked.Keys()) == 0 {
		return model.Decision{}, nil
	}
	set := reported.Open(env.DataDir, ev.SessionID, ev.AgentID)
	fresh := set.Unseen(ctx, keys(found))
	skipped := set.Unseen(ctx, unchecked.Keys())
	if len(fresh) == 0 && len(skipped) == 0 {
		return model.Decision{}, nil
	}
	notices := slices.DeleteFunc(slices.Clone(fresh), func(k reported.Key) bool { return !gonotice.IsNotice(k) })
	fresh = slices.DeleteFunc(fresh, gonotice.IsNotice)
	base := ev.Root
	if base == "" {
		base = ev.Cwd
	}
	shown := fit(env, notices, fresh, base, ev.Cwd)
	text := ""
	if shown > 0 || len(notices) > 0 {
		text = render(notices, fresh, shown, base, ev.Cwd)
	}
	// The not-checked notices come after the findings and never take their room.
	text, skipped = unchecked.Append(env, text, ev.Cwd, skipped)
	if text == "" {
		return model.Decision{}, nil // no room: told by a later run
	}
	set.Record(ctx, slices.Concat(notices, skipped, fresh[:shown])) // the ones not shown are told by a later run
	return model.Decision{Context: []string{text}}, nil
}

// reasonNotGo is a file that is no .go file: skipped without a log line, as every other hook does.
const reasonNotGo reason = "not a .go file"

// classify is the module root of the edited Go file path, or why it is not checked.
func classify(top, path string) (string, reason) {
	if filepath.Ext(path) != ".go" {
		return "", reasonNotGo
	}
	if top != "" && !project.Inside(top, path) {
		return "", reasonOutside
	}
	if !fileio.IsFile(path) {
		return "", reasonMissing
	}
	mod, err := golayout.NearestModule(filepath.Dir(path), top)
	if err != nil || mod == "" {
		return "", reasonNoModule
	}
	if why := skipReason(mod, path); why != "" {
		return "", why
	}
	return mod, ""
}

// uncheckedCause is the cause of the notice for a failed tool step, "" when it is only logged.
func uncheckedCause(err error) gonotice.Cause {
	switch {
	case errors.Is(err, errNoGo):
		return gonotice.VetNoGo
	case errors.Is(err, gotool.ErrToolchain):
		return gonotice.VetNoToolchain
	case errors.Is(err, errCut):
		return gonotice.VetOverCap
	case errors.Is(err, errTimeout):
		return gonotice.VetTimeout
	}
	return ""
}

// failureCause is uncheckedCause for the go steps that load packages (go env, go list, go vet),
// with output what the go command printed: a step that failed for another reason than code that
// does not load or parse is VetFailed. Code that does not is left to the agent, which sees it
// from its own edits.
func failureCause(err error, output string) gonotice.Cause {
	if cause := uncheckedCause(err); cause != "" {
		return cause
	}
	if !codeProblem(output) {
		return gonotice.VetFailed
	}
	return ""
}

// sourcePosition is a position in a file of the code in a diagnostic of the go command or vet:
// `file:line:` or `file:line:column:`. The frames of a crashed tool's trace have no colon after
// the line.
var sourcePosition = regexp.MustCompile(`(\.go|go\.mod|go\.work):\d+:`)

// loadMessages are the go command's messages about code that does not load or parse and name no
// position (GOROOT/src/go/build/build.go and src/cmd/go/internal/load/pkg.go of Go 1.27.5).
var loadMessages = []string{
	"errors parsing go.",
	"found packages ",
	"no Go files in ",
	"no non-test Go files in ",
	"build constraints exclude all Go files in ",
	" is not in std",
	"import cycle not allowed",
	"case-insensitive import collision",
}

// codeProblem reports whether output of the go command says that the code does not load or parse.
func codeProblem(output string) bool {
	return sourcePosition.MatchString(output) ||
		slices.ContainsFunc(loadMessages, func(m string) bool { return strings.Contains(output, m) })
}

// diagnosticFile is the file of a diagnostic of the go command or vet, at the start of its line. Vet
// puts the name of its program before it, which is vet.exe on Windows.
var diagnosticFile = regexp.MustCompile(`(?m)^\s*(?:vet(?:\.exe)?: )?(.+?\.go):\d+:`)

// folderOfError is the folder of a load message that names one.
var folderOfError = regexp.MustCompile(`(?m)(?:found packages .+ and .+|build constraints exclude all Go files|no non-test Go files) in (.+?)\r?$`)

// importCycle is the two ends of an import cycle in a load message: the package asked for and the one
// that closes the cycle. They are the same when the package asked for is part of it.
var importCycle = regexp.MustCompile(`(?ms)^package (\S+).*^\s+imports (\S+?)(?: from [^\n]*)?: import cycle not allowed`)

// stoppedByAnother reports whether output, what the go command printed for the package in dir of
// the module at mod, puts the error into other packages only: one that it imports, directly or not.
func stoppedByAnother(output, mod, dir string) bool {
	if m := folderOfError.FindStringSubmatch(output); m != nil {
		return gonotice.Resolve(m[1]) != gonotice.Resolve(dir)
	}
	if m := importCycle.FindStringSubmatch(output); m != nil {
		return m[1] != m[2]
	}
	files := diagnosticFile.FindAllStringSubmatch(output, -1)
	return len(files) > 0 && !slices.ContainsFunc(files, func(m []string) bool {
		return filepath.Dir(gotool.InModule(mod, filepath.FromSlash(m[1]))) == dir
	})
}

// toolSkip logs why a tool step stopped: skipped (no go binary, toolchain not available, output
// over the cap), timeout or error, with the failure as detail.
func toolSkip(ctx context.Context, mod, tool, file string, err error) {
	rec := map[string]any{"module": mod, "tool": tool, "outcome": "error", "detail": err.Error()}
	if file != "" {
		rec["file"] = file
	}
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
	logEvent(ctx, rec)
}

// checkModule runs gofmt on each changed file and go vet on their packages (see checkFiles), and returns
// the findings on the changed lines (absolute file paths). It holds the module's lock and drains
// its queue: on taking the lock, and again after each round of checks, checking the newly queued
// files, until the queue is empty or the deadline is less than the drain margin away. Files still
// queued then stay queued for the next run; drained files whose round the deadline cut off are
// queued again, and so are the edited files when the deadline ends the run before any check. What
// is left unchecked and not queued again is added to unchecked.
func (h hook) checkModule(ctx context.Context, pb *projlock.PutBack, dataDir, mod string, files []string, unchecked *gonotice.Unchecked) []finding {
	release, queue, cause := h.lock(ctx, pb, dataDir, mod, files)
	if release == nil {
		if cause != "" {
			unchecked.Add(mod, cause, folders(files)...)
		}
		return nil
	}
	defer release()
	tc := h.toolchain()
	goroot, err := tc.goroot(ctx, mod)
	if err != nil {
		toolSkip(ctx, mod, "go", "", err)
		if ctx.Err() != nil {
			if queue != "" && enqueue(ctx, pb, mod, queue, files) {
				return nil // the deadline, not the module, stopped the run: check them next run
			}
			unchecked.Add(mod, gonotice.VetTimeout, folders(files)...)
			return nil
		}
		if cause := failureCause(err, err.Error()); cause != "" {
			unchecked.Add(mod, cause, folders(files)...)
		}
		return nil
	}
	step := "goroot"
	if ctx.Err() == nil {
		step = "go.work"
		tc, err = tc.forModule(ctx, mod)
		if err != nil && ctx.Err() == nil {
			logEvent(ctx, map[string]any{"module": mod, "outcome": "error", "step": step, "detail": err.Error(), "error": string(errkind.Of(err))})
		}
	}
	if ctx.Err() != nil { // the run ended in step: no check has run and the queue is not drained
		if queue != "" && enqueue(ctx, pb, mod, queue, files) {
			logEvent(ctx, map[string]any{"module": mod, "outcome": "timeout", "step": step, "requeued": len(files)})
			return nil
		}
		unchecked.Add(mod, gonotice.VetTimeout, folders(files)...)
		return nil
	}
	var queued []string
	for _, q := range drain(ctx, mod, queue) {
		if !slices.Contains(files, q) {
			queued = append(queued, q)
		}
	}
	batch := append(slices.Clone(files), queued...)
	var out []finding
	for {
		got, late := h.checkFiles(ctx, tc, goroot, mod, batch, unchecked)
		out = append(out, got...)
		if ctx.Err() != nil && len(queued) > 0 && enqueue(ctx, pb, mod, queue, queued) {
			logEvent(ctx, map[string]any{"module": mod, "outcome": "timeout", "step": "drain", "requeued": len(queued)})
			late = slices.DeleteFunc(late, func(d string) bool { // the next run checks the queued files
				return !slices.ContainsFunc(batch, func(f string) bool { return filepath.Dir(f) == d && !slices.Contains(queued, f) })
			})
		}
		unchecked.Add(mod, gonotice.VetTimeout, late...)
		if ctx.Err() != nil || !h.timeLeft(ctx) {
			return out
		}
		queued = drain(ctx, mod, queue)
		if len(queued) == 0 {
			return out
		}
		batch = queued
	}
}

// timeLeft reports whether the deadline of ctx is more than the drain margin away.
func (h hook) timeLeft(ctx context.Context) bool {
	dl, has := ctx.Deadline()
	if !has {
		return true
	}
	margin := drainMargin
	if h.margin > 0 {
		margin = h.margin
	}
	return dl.Sub(h.now()) > margin
}

// folders is the folder of each file.
func folders(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = filepath.Dir(f)
	}
	return out
}

// checkFiles is one round of checks: gofmt on each file of batch with changed lines, then go vet on
// each package holding one that this host builds. late is the folders that ran out of time; what
// else is left unchecked is added to unchecked.
func (h hook) checkFiles(ctx context.Context, tc tools, goroot, mod string, batch []string, unchecked *gonotice.Unchecked) (out []finding, late []string) {
	lines := h.changedLines(ctx, mod)
	var changed []string
	left := func(dir string, cause gonotice.Cause) {
		switch cause {
		case "":
		case gonotice.VetTimeout:
			late = append(late, dir)
		default:
			unchecked.Add(mod, cause, dir)
		}
	}
	for _, f := range batch {
		rel := gotool.RelTo(mod, f)
		if s := lines(f); s.empty() {
			why := "no changed lines"
			switch {
			case s.late:
				why = "time"
				left(filepath.Dir(f), gonotice.VetTimeout)
			case s.git:
				why = "git failed"
				unchecked.Add(mod, gonotice.VetGitFailed, f)
			}
			logEvent(ctx, map[string]any{"module": mod, "tool": "gofmt", "file": rel, "outcome": "skipped", "reason": why})
			continue
		}
		changed = append(changed, f)
		t0 := h.now()
		unformatted, err := tc.gofmt(ctx, goroot, f)
		if err != nil {
			toolSkip(ctx, mod, "gofmt", rel, err)
			if errors.Is(err, errNoGofmt) {
				unchecked.Add(mod, gonotice.VetNoGofmt, f)
			}
			left(filepath.Dir(f), uncheckedCause(err))
			continue
		}
		issues := 0
		if unformatted {
			issues = 1
			out = append(out, finding{file: f, message: "not gofmt-formatted"})
		}
		logEvent(ctx, map[string]any{"module": mod, "tool": "gofmt", "file": rel, "outcome": "checked", "seconds": h.seconds(t0), "issues": issues})
	}
	for _, dir := range h.vetFolders(ctx, tc, mod, changed, unchecked) {
		got, broken, cause := h.vetPackage(ctx, tc, mod, dir, lines)
		out = append(out, got...)
		if len(broken) > 0 {
			unchecked.AddPart(mod, gonotice.VetAnalyzerFailed, dir, strings.Join(broken, ", "))
		}
		left(dir, cause)
	}
	return out, late
}

// vetFolders is the folders of those of files that the build on this host takes in; the others are
// added to unchecked. When that is not known, it is the folders of all.
func (h hook) vetFolders(ctx context.Context, tc tools, mod string, files []string, unchecked *gonotice.Unchecked) []string {
	if len(files) == 0 {
		return nil
	}
	leftOut, err := tc.leftOut(ctx, mod, files)
	if err != nil {
		toolSkip(ctx, mod, "go list", "", err)
	}
	var dirs []string
	for _, f := range files {
		if slices.Contains(leftOut, f) {
			unchecked.Add(mod, gonotice.VetExcludedFile, f)
			logEvent(ctx, map[string]any{"module": mod, "tool": "vet", "file": gotool.RelTo(mod, f), "outcome": "skipped", "reason": string(reasonBuildIgnored)})
		} else if d := filepath.Dir(f); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// vetPackage is go vet's findings for the package in dir on the changed lines of its files and the
// analyzers that failed on it, or the cause of the notice when the package was left unchecked.
func (h hook) vetPackage(ctx context.Context, tc tools, mod, dir string, lines func(string) lineSet) (found []finding, broken []string, cause gonotice.Cause) {
	rel := gotool.RelTo(mod, dir)
	t0 := h.now()
	ip, err := tc.importPath(ctx, mod, dir)
	if err != nil {
		output := ""
		var le *loadError
		if errors.As(err, &le) {
			if notice, ok := h.loadNotice(ctx, mod, rel, le.stderr, t0); ok {
				return notice, nil, ""
			}
			output = le.stderr // go list reports the package's own errors only
		}
		toolSkip(ctx, mod, "vet", rel, err)
		return nil, nil, failureCause(err, output)
	}
	vr, err := tc.vet(ctx, mod, ip)
	if err != nil {
		toolSkip(ctx, mod, "vet", rel, err)
		return nil, nil, failureCause(err, "")
	}
	parsed, failed, notCompiling, err := parseVet(vr)
	if err != nil {
		toolSkip(ctx, mod, "vet", rel, fmt.Errorf("%w: %w", errFailed, err))
		return nil, nil, gonotice.VetFailed
	}
	if notCompiling {
		output := vr.stderr + "\n" + vr.stdout
		if notice, ok := h.loadNotice(ctx, mod, rel, output, t0); ok {
			return notice, nil, ""
		}
		if !codeProblem(output) {
			err := fmt.Errorf("%w: go vet exit %d: %s", errFailed, vr.code, gotool.FirstLine(vr.stderr))
			toolSkip(ctx, mod, "vet", rel, err)
			return nil, nil, gonotice.VetFailed
		}
		logEvent(ctx, map[string]any{"module": mod, "tool": "vet", "file": rel, "outcome": "skipped", "reason": "does not compile",
			"detail": gotool.FirstLine(vr.stderr), "seconds": h.seconds(t0)})
		if stoppedByAnother(output, mod, dir) {
			return nil, nil, gonotice.VetDependency
		}
		return nil, nil, ""
	}
	var mine []finding
	for _, f := range parsed {
		f.file = gotool.InModule(mod, f.file)
		if filepath.Dir(f.file) == dir { // a dependency's build error is not this package's finding
			mine = append(mine, f)
		}
	}
	mine = onChangedLines(mine, lines)
	rec := map[string]any{"module": mod, "tool": "vet", "file": rel, "outcome": "checked", "seconds": h.seconds(t0), "issues": len(mine)}
	broken = slices.Sorted(maps.Keys(failed))
	if len(broken) > 0 {
		var why []string
		for _, name := range broken {
			why = append(why, name+": "+failed[name])
		}
		rec["analyzers_failed"] = strings.Join(why, "; ")
	}
	logEvent(ctx, rec)
	return mine, broken, ""
}

// loadNotice classifies the output of a go command that could not load the package folder rel.
// When the cause is in the module's dependencies it logs it and returns the notice as a finding
// that keys turns into gonotice.Key(mod, cause).
func (h hook) loadNotice(ctx context.Context, mod, rel, output string, t0 time.Time) ([]finding, bool) {
	cause, line, ok := gonotice.ClassifyIn(mod, output)
	if !ok {
		return nil, false
	}
	logEvent(ctx, map[string]any{"module": mod, "tool": "vet", "file": rel, "outcome": "skipped", "reason": string(cause),
		"detail": line, "seconds": h.seconds(t0)})
	k := gonotice.Key(mod, cause)
	return []finding{{file: k.File, message: k.Message}}, true
}

// changedLines gives the lines of a file changed since HEAD (looked up once per file); a lookup
// that fails or times out counts as no change (logged, and noted in the lineSet).
func (h hook) changedLines(ctx context.Context, mod string) func(string) lineSet {
	memo := map[string]lineSet{}
	return func(file string) lineSet {
		if s, ok := memo[file]; ok {
			return s
		}
		timeout := lookupCap
		if dl, has := ctx.Deadline(); has {
			timeout = max(0, min(timeout, dl.Sub(h.now())))
		}
		got, all, err := h.lookup.LinesSinceHead(ctx, mod, file, timeout)
		if err != nil {
			logEvent(ctx, map[string]any{"module": mod, "file": gotool.RelTo(mod, file), "outcome": "error", "step": "changed lines", "detail": err.Error(), "error": string(errkind.Of(err))})
		}
		s := lineSet{lines: got, all: all && err == nil, late: errors.Is(err, changes.ErrTimeout), git: errors.Is(err, changes.ErrGit)}
		memo[file] = s
		return s
	}
}

// keys is the findings as reported-set keys, each once, in their order.
func keys(fs []finding) []reported.Key {
	var out []reported.Key
	for _, f := range fs {
		k := reported.Key{File: f.file, Line: f.line, Message: f.message}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// moreLine stands for the closing line of the message in its two-digit form: room is kept for it
// when not every finding fits.
const moreLine = "\n(NN more not shown)"

// fit is how many of fresh the message shows: at most maxFindings, and as many as fit in the
// room env left for it after the notices, the header and the line counting the rest.
func fit(env model.HookEnv, notices, fresh []reported.Key, base, cwd string) int {
	n := min(len(fresh), maxFindings)
	b := env.Budget
	fixed := b.Len(render(notices, nil, 0, base, cwd))
	if len(notices) > 0 {
		fixed++ // the line break before the header
	}
	fixed += b.Len(header)
	lines := make([]string, n)
	for i, k := range fresh[:n] {
		lines[i] = findingLine(k, cwd)
	}
	room := env.Room - fixed
	got := b.Fit(lines, "", room)
	if got < len(fresh) { // the "more" line is printed
		got = b.Fit(lines, "", room-b.Len(moreLine))
	}
	return got
}

// render is the message: one line per notice (dependencies that cannot be loaded, the module
// relative to the project root base), then, when there are findings, the header, the first
// shown findings with the paths relative to the session's folder cwd, and how many more were
// left out.
func render(notices, fresh []reported.Key, shown int, base, cwd string) string {
	var lines []string
	for _, k := range notices {
		lines = append(lines, gonotice.Text(gotool.RelTo(gonotice.Resolve(base), k.File), gonotice.Cause(k.Message), nil))
	}
	if len(fresh) > 0 {
		lines = append(lines, renderFindings(fresh, shown, cwd))
	}
	return strings.Join(lines, "\n")
}

// renderFindings is the header and the first shown findings of render, and the count of the rest.
func renderFindings(fresh []reported.Key, shown int, cwd string) string {
	var b strings.Builder
	b.WriteString(header)
	for _, k := range fresh[:shown] {
		b.WriteString(findingLine(k, cwd))
	}
	if len(fresh) > shown {
		fmt.Fprintf(&b, "\n(%d more not shown)", len(fresh)-shown)
	}
	return b.String()
}

// findingLine is one finding of the message, with its line break, the path relative to cwd.
func findingLine(k reported.Key, cwd string) string {
	p := gotool.RelTo(cwd, k.File)
	if k.Line == 0 {
		return fmt.Sprintf("\n%s is not gofmt-formatted; run gofmt -w %s", p, p)
	}
	return fmt.Sprintf("\n%s:%d: %s", p, k.Line, k.Message)
}
