package clippycommit

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// maxShown is how many findings the message lists, and how many names a list in it (count).
	maxShown = 12
	// maxName is the longest package name in a message (unit: characters).
	maxName = 100
	// header starts the list of findings.
	header = "cargo clippy on the Rust lines this commit changes:"
	// continues ends a line about time that names a command.
	continues = ". The next commit continues from what is built."
)

// packageLines is the lines that list packages, in their order.
var packageLines = []struct {
	reason cargoproj.Reason
	start  string
}{
	{brokenTogether, "Does not compile with the whole workspace (this commit changes it or a package it uses; it may have been broken before): "},
	{cargoproj.DoesNotCompile, "Not checked (does not compile): "},
	{cargoproj.DeniedLint, "Not checked (a denied lint stopped the build): "},
	{cargoproj.DependencyNotBuilt, "Not checked (a crate it depends on was not built): "},
	{outputUnread, "Not checked (part of Clippy's output could not be read): "},
	{targetNotBuilt, "Not checked (a target that this check does not build): "},
}

// lateLine tells what there was no time for. It is told at every commit.
type lateLine struct {
	full  string // "" when only short is known
	short string // for when full does not fit
}

// lateList is the line for a list of changed files that was not finished.
func lateList(where string) string {
	return "Not checked (time): the changed Rust files in " + where + "."
}

// lateFiles is the line for n files whose packages are not known.
func lateFiles(n int, where string) string {
	files := "files"
	if n == 1 {
		files = "file"
	}
	return fmt.Sprintf("Not checked (time): %d changed Rust %s in %s.", n, files, where)
}

// latePackages is the line for the packages late of u. The command builds all of buildable, the
// packages of u that compile, late or not: which features a dependency is built with depends on the
// packages built together, and only the same ones leave the next run nothing to build.
func (r *run) latePackages(u unit, late, buildable []cargoproj.Package, waited bool) lateLine {
	names := make([]string, len(late))
	for i, p := range late {
		names[i] = cargoproj.OneLine(p.Name, maxName)
	}
	where := r.where(u.meta.Root)
	full := "Not checked (time): " + list(names, min(len(names), maxShown)) + " in " + where +
		". The first build in a new worktree is slower than this hook's budget; run once there: " + handCommand(buildable) + continues
	if waited {
		full += " Another cargo run held the build lock."
	}
	return lateLine{full: full, short: lateFiles(len(u.files), where)}
}

// usersLine is the line for the packages of m that use a changed one and were not built.
func (r *run) usersLine(m cargoproj.Metadata, names []string, late bool) string {
	reason, command := "not built", ""
	if late {
		reason = "time"
		command = " in " + r.where(m.Root) + ". To build them once, run there: " + workspaceCommand(m) + continues
	}
	return "Not checked (" + reason + "), though they use a package this commit changes: " + list(names, min(len(names), maxShown)) + command
}

// list is the first shown of items on one line, and how many more there are.
func list(items []string, shown int) string {
	text := strings.Join(items[:shown], ", ")
	if rest := len(items) - shown; rest > 0 {
		text += ", … and " + strconv.Itoa(rest) + " more"
	}
	return text
}

// fileList is the files at paths, seen from the working folder, on one line.
func (r *run) fileList(paths []string) string {
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = r.fileName(p)
	}
	return list(names, min(len(names), maxShown))
}

func (r *run) fileName(path string) string {
	return cargoproj.OneLine(cargoproj.RelativeTo(r.ev.Cwd, path), 200)
}

// compileError is the compile error f in u with its place, as far as it has them.
func (r *run) compileError(u unit, f finding) string {
	at, ok := f.main()
	if !ok {
		return f.Text
	}
	return fmt.Sprintf("%s:%d: %s", r.fileName(u.path(at.File)), at.First, f.Text)
}

// findingItem is the finding f told at the line of the changed file at path.
func (r *run) findingItem(path string, line int, f finding) item {
	message := f.Lint + ": " + f.Text
	return item{
		key:  reported.Key{File: path, Line: line, Message: message},
		text: fmt.Sprintf("- %s:%d: %s", r.fileName(path), line, message),
	}
}

// space is what is left of the harness's room for the lines of the message.
type space struct {
	budget model.Budget
	left   int
}

func newSpace(env model.HookEnv) *space {
	if env.Budget.Max == 0 {
		return &space{left: math.MaxInt}
	}
	return &space{budget: env.Budget, left: env.Room + 1} // the last line has no line break
}

// take takes the room of text and its line break; false when there is not enough.
func (s *space) take(text string) bool {
	n := s.budget.Len(text) + 1
	if n > s.left {
		return false
	}
	s.left -= n
	return true
}

// most takes the room of the text of as many of n entries as fit, at most maxShown, and returns
// their number and the text; 0 and "" when not even one fits.
func (s *space) most(n int, text func(shown int) string) (shown int, taken string) {
	for shown = min(n, maxShown); shown > 0; shown-- {
		if t := text(shown); s.take(t) {
			return shown, t
		}
	}
	return 0, ""
}

// decision builds the message of the run from what this agent was not told yet, and records what
// the message holds. The findings come first in it. The lines about time take their room first,
// since no later run tells them; what else does not fit in the room of env is told by a later run.
// The findings told before are only counted, in the last line, if there is room for it; not when a
// new finding found no room, since the count alone would read as no new one.
func (r *run) decision(ctx context.Context, env model.HookEnv) model.Decision {
	var keys []reported.Key
	for _, items := range append([][]item{r.findings, r.skipped}, r.packageItems()...) {
		for _, i := range items {
			keys = append(keys, i.key)
		}
	}
	set := reported.Open(env.DataDir, r.ev.SessionID, r.ev.AgentID)
	unseen := map[reported.Key]bool{}
	for _, k := range set.Unseen(ctx, keys) {
		unseen[k] = true
	}
	open := map[reported.Key]bool{} // the findings told before
	for _, i := range r.findings {
		if !unseen[i.key] {
			open[i.key] = true
		}
	}
	// fresh is the items not told yet, each once.
	fresh := func(items []item) (out []item) {
		for _, i := range items {
			if unseen[i.key] {
				delete(unseen, i.key)
				out = append(out, i)
			}
		}
		return out
	}

	room := newSpace(env)
	var told []reported.Key
	var late, notChecked []string
	left := 0 // what is not in the message for want of room
	for _, l := range r.late {
		switch {
		case l.full != "" && room.take(l.full):
			late = append(late, l.full)
		case room.take(l.short):
			late = append(late, l.short)
		default:
			left++
		}
	}
	for _, i := range fresh(r.skipped) {
		if !room.take(i.text) {
			left++
			continue
		}
		notChecked = append(notChecked, i.text)
		told = append(told, i.key)
	}
	add := func(items []item, text func(texts []string, shown int) string) string {
		texts := make([]string, len(items))
		for i := range items {
			texts[i] = items[i].text
		}
		shown, line := room.most(len(items), func(shown int) string { return text(texts, shown) })
		for _, i := range items[:shown] {
			told = append(told, i.key)
		}
		left += len(items) - shown
		return line
	}
	for i, items := range r.packageItems() {
		if line := add(fresh(items), func(texts []string, shown int) string { return packageLines[i].start + list(texts, shown) }); line != "" {
			notChecked = append(notChecked, line)
		}
	}
	var lines []string
	newFindings := fresh(r.findings)
	found := add(newFindings, findingLines)
	if found != "" {
		lines = append(lines, found)
	}
	lines = append(append(lines, notChecked...), late...)
	if len(open) > 0 && (found != "" || len(newFindings) == 0) {
		if line := notchecked.StillOpen("cargo clippy", len(open)); room.take(line) {
			lines = append(lines, line)
		}
	}
	if left > 0 {
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "not_told", "reason": "over the length of a list or the room for the message", "count": left})
	}
	if len(lines) == 0 {
		return model.Decision{}
	}
	set.Record(ctx, told)
	return model.Decision{Context: []string{strings.Join(lines, "\n")}}
}

// packageItems is the packages of each of packageLines.
func (r *run) packageItems() [][]item {
	out := make([][]item, len(packageLines))
	for i, l := range packageLines {
		out[i] = r.packages[l.reason]
	}
	return out
}

// findingLines is the header with the first shown findings, and how many more there are.
func findingLines(texts []string, shown int) string {
	text := header + "\n" + strings.Join(texts[:shown], "\n")
	if rest := len(texts) - shown; rest > 0 {
		text += "\n… and " + strconv.Itoa(rest) + " more"
	}
	return text
}
