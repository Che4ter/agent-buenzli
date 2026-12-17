// Package vetchanged is the PostToolUse hook `go.vet_changed` (post_edit and post_shell): gofmt
// and go vet on the Go files a tool call changed, reporting only the findings on the lines changed
// since HEAD, each once per session.
//
// The hook is advisory (context, never a block) and fails open: no go binary, a module whose
// toolchain is not installed, a package that does not compile, a busy lock or the 30 s deadline
// each leave it silent with a log line. A package go vet cannot load because the module's
// dependencies are not in the module cache is logged as modules_missing and told once per agent
// of a session per module (shared with staticcheck_commit): run go mod download there. The module
// is the nearest go.mod above the edited file (a go.work does not count); the children run in it
// with GOPROXY=off and GOTOOLCHAIN=local, so nothing is downloaded. One run at a time per
// module: the lock and the queue of files edited while it was busy live in the plugin data folder
// (else the user cache folder), never in the project.
//
// Env: BUENZLI_GO_LOG (append the outcome, tool, file, timing and finding count of each step as
// JSON lines).
package vetchanged

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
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
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/modcache"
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
	for _, mod := range order {
		found = append(found, h.checkModule(ctx, &putBack, env.DataDir, mod, byModule[mod])...)
	}
	if len(found) == 0 {
		return model.Decision{}, nil
	}
	set := reported.Open(env.DataDir, ev.SessionID, ev.AgentID)
	fresh := set.Unseen(ctx, keys(found))
	if len(fresh) == 0 {
		return model.Decision{}, nil
	}
	notices := slices.DeleteFunc(slices.Clone(fresh), func(k reported.Key) bool { return !modcache.IsNotice(k) })
	fresh = slices.DeleteFunc(fresh, modcache.IsNotice)
	base := ev.Root
	if base == "" {
		base = ev.Cwd
	}
	shown := fit(env, notices, fresh, base, ev.Cwd)
	if shown == 0 && len(notices) == 0 {
		return model.Decision{}, nil // no room for a finding: told by a later run
	}
	text := render(notices, fresh, shown, base, ev.Cwd)
	set.Record(ctx, append(notices, fresh[:shown]...)) // the ones not shown are told by a later run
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

// toolSkip logs why a tool step stopped: skipped (no go binary, toolchain not available), timeout
// or error, with the failure as detail.
func toolSkip(ctx context.Context, mod, tool, file string, err error) {
	rec := map[string]any{"module": mod, "tool": tool, "outcome": "error", "detail": err.Error()}
	if file != "" {
		rec["file"] = file
	}
	switch {
	case errors.Is(err, errNoGo):
		rec["outcome"], rec["reason"] = "skipped", "no go binary"
	case errors.Is(err, errToolchain):
		rec["outcome"], rec["reason"] = "skipped", "toolchain not available"
	case errors.Is(err, errTimeout):
		rec["outcome"] = "timeout"
	default:
		rec["error"] = string(errkind.Of(err))
	}
	logEvent(ctx, rec)
}

// checkModule runs gofmt on each changed file and go vet on each package holding one, and returns
// the findings on the changed lines (absolute file paths). It holds the module's lock and drains
// its queue: on taking the lock, and again after each round of checks, checking the newly queued
// files, until the queue is empty or the deadline is less than the drain margin away. Files still
// queued then stay queued for the next run; drained files whose round the deadline cut off are
// queued again, and so are the edited files when the deadline ends the run before any check.
func (h hook) checkModule(ctx context.Context, pb *projlock.PutBack, dataDir, mod string, files []string) []finding {
	release, queue, ok := h.lock(ctx, pb, dataDir, mod, files)
	if !ok {
		return nil
	}
	defer release()
	tc := h.toolchain()
	goroot, err := tc.goroot(ctx, mod)
	if err != nil {
		toolSkip(ctx, mod, "go", "", err)
		if ctx.Err() != nil && queue != "" {
			enqueue(ctx, pb, mod, queue, files) // the deadline, not the module, stopped the run: check them next run
		}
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
		out = append(out, h.checkFiles(ctx, tc, goroot, mod, batch)...)
		if ctx.Err() != nil {
			if len(queued) > 0 && enqueue(ctx, pb, mod, queue, queued) {
				logEvent(ctx, map[string]any{"module": mod, "outcome": "timeout", "step": "drain", "requeued": len(queued)})
			}
			return out
		}
		if !h.timeLeft(ctx) {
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

// checkFiles is one round of checks: gofmt on each file of batch with changed lines, then go vet on
// each package holding one.
func (h hook) checkFiles(ctx context.Context, tc tools, goroot, mod string, batch []string) []finding {
	lines := h.changedLines(ctx, mod)
	var out []finding
	var dirs []string
	for _, f := range batch {
		rel := relTo(mod, f)
		if lines(f).empty() {
			logEvent(ctx, map[string]any{"module": mod, "tool": "gofmt", "file": rel, "outcome": "skipped", "reason": "no changed lines"})
			continue
		}
		if d := filepath.Dir(f); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
		t0 := h.now()
		unformatted, err := tc.gofmt(ctx, goroot, f)
		if err != nil {
			toolSkip(ctx, mod, "gofmt", rel, err)
			continue
		}
		issues := 0
		if unformatted {
			issues = 1
			out = append(out, finding{file: f, message: "not gofmt-formatted"})
		}
		logEvent(ctx, map[string]any{"module": mod, "tool": "gofmt", "file": rel, "outcome": "checked", "seconds": h.seconds(t0), "issues": issues})
	}
	for _, dir := range dirs {
		out = append(out, h.vetPackage(ctx, mod, dir, lines)...)
	}
	return out
}

// vetPackage is go vet's findings for the package in dir on the changed lines of its files.
func (h hook) vetPackage(ctx context.Context, mod, dir string, lines func(string) lineSet) []finding {
	tc := h.toolchain()
	rel := relTo(mod, dir)
	t0 := h.now()
	ip, err := tc.importPath(ctx, mod, dir)
	if err != nil {
		toolSkip(ctx, mod, "vet", rel, err)
		return nil
	}
	vr, err := tc.vet(ctx, mod, ip)
	if err != nil {
		toolSkip(ctx, mod, "vet", rel, err)
		return nil
	}
	parsed, notCompiling, err := parseVet(vr)
	if err != nil {
		toolSkip(ctx, mod, "vet", rel, fmt.Errorf("%w: %w", errFailed, err))
		return nil
	}
	if notCompiling {
		if line, ok := modcache.Missing(vr.stderr + "\n" + vr.stdout); ok {
			logEvent(ctx, map[string]any{"module": mod, "tool": "vet", "file": rel, "outcome": "skipped", "reason": modcache.Reason,
				"detail": line, "seconds": h.seconds(t0)})
			return []finding{{file: modcache.Key(mod).File, message: modcache.Reason}} // the notice: keys makes it modcache.Key(mod)
		}
		logEvent(ctx, map[string]any{"module": mod, "tool": "vet", "file": rel, "outcome": "skipped", "reason": "does not compile",
			"detail": firstLine(vr.stderr), "seconds": h.seconds(t0)})
		return nil
	}
	var mine []finding
	for _, f := range parsed {
		f.file = inModule(mod, f.file)
		if filepath.Dir(f.file) == dir { // a dependency's build error is not this package's finding
			mine = append(mine, f)
		}
	}
	mine = onChangedLines(mine, lines)
	logEvent(ctx, map[string]any{"module": mod, "tool": "vet", "file": rel, "outcome": "checked", "seconds": h.seconds(t0), "issues": len(mine)})
	return mine
}

// changedLines gives the lines of a file changed since HEAD (looked up once per file); a lookup
// that fails or times out counts as no change (logged).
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
		got, all, err := changes.LinesSinceHead(ctx, mod, file, timeout)
		if err != nil {
			logEvent(ctx, map[string]any{"module": mod, "file": relTo(mod, file), "outcome": "error", "step": "changed lines", "error": string(errkind.Of(err))})
		}
		s := lineSet{lines: got, all: all && err == nil}
		memo[file] = s
		return s
	}
}

// inModule is a path vet printed (absolute, or relative to the module root mod) as a path below
// mod: go reports the module folder with its symbolic links resolved.
func inModule(mod, file string) string {
	if !filepath.IsAbs(file) {
		return filepath.Join(mod, file)
	}
	if real, err := filepath.EvalSymlinks(mod); err == nil && real != mod {
		if rel := relTo(real, file); rel != file {
			return filepath.Join(mod, rel)
		}
	}
	return file
}

// relTo is path relative to base when it is inside it, else path.
func relTo(base, path string) string {
	if base == "" {
		return path
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return rel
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

// render is the message: one line per notice (modules missing from the module cache, the module
// relative to the project root base), then, when there are findings, the header, the first
// shown findings with the paths relative to the session's folder cwd, and how many more were
// left out.
func render(notices, fresh []reported.Key, shown int, base, cwd string) string {
	var lines []string
	for _, k := range notices {
		lines = append(lines, modcache.Notice(relTo(modcache.Resolve(base), k.File)))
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
	p := relTo(cwd, k.File)
	if k.Line == 0 {
		return fmt.Sprintf("\n%s is not gofmt-formatted; run gofmt -w %s", p, p)
	}
	return fmt.Sprintf("\n%s:%d: %s", p, k.Line, k.Message)
}
