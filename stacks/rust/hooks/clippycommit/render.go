package clippycommit

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// maxShown is how many names a list in a line has (count).
	maxShown = 12
	// maxName is the longest package name in a message (unit: characters).
	maxName = 100
	// continues ends a line about time that names a command.
	continues = ". The next commit continues from what is built."
)

// head starts the line that lists the packages or files of reason.
func (r *run) head(reason cargoproj.Reason) string {
	switch reason {
	case brokenTogether:
		return "Does not compile with the whole workspace (this commit changes it or a package it uses; it may have been broken before)"
	case cargoproj.DoesNotCompile:
		return r.job.NotChecked("does not compile")
	case cargoproj.DeniedLint:
		return r.job.NotChecked("a denied lint stopped the build")
	case cargoproj.DependencyNotBuilt:
		return r.job.NotChecked("a crate it depends on was not built")
	case outputUnread:
		return r.job.NotChecked("part of the output could not be read")
	case targetNotBuilt:
		return r.job.NotChecked("a target that this check does not build")
	}
	return r.job.NotChecked(string(reason))
}

// sorted puts the gaps in an order that names a cause before what it stopped.
func (r *run) sorted(gaps []checkrun.Gap) {
	var heads []string
	for _, reason := range []cargoproj.Reason{brokenTogether, cargoproj.DoesNotCompile, cargoproj.DeniedLint, cargoproj.DependencyNotBuilt, outputUnread, targetNotBuilt} {
		heads = append(heads, r.head(reason))
	}
	slices.SortStableFunc(gaps, func(a, b checkrun.Gap) int { return slices.Index(heads, a.Head) - slices.Index(heads, b.Head) })
}

// named is the package p in a list, with what more there is to say of it.
func named(p cargoproj.Package, more string) string {
	text := notchecked.OneLine(p.Name, maxName)
	if more != "" {
		text += " (" + more + ")"
	}
	return text
}

// latePackages is the line for the packages late of u. The command builds all of buildable, the
// packages of u that compile, late or not: which features a dependency is built with depends on the
// packages built together, and only the same ones leave the next run nothing to build.
func (r *run) latePackages(u unit, late, buildable []cargoproj.Package, waited bool) checkrun.Gap {
	names := make([]string, len(late))
	for i, p := range late {
		names[i] = notchecked.OneLine(p.Name, maxName)
	}
	where := r.job.Where(u.meta.Root)
	full := r.job.NotChecked("time") + ": " + list(names) + " in " + where +
		". The first build in a new worktree is slower than this hook's budget; run once there: " + handCommand(buildable) + continues
	if waited {
		full += " Another cargo run held the build lock."
	}
	return checkrun.Gap{Late: true, Text: full, Short: r.job.NotChecked("time") + ": " + r.job.Files(len(u.files), u.meta.Root)}
}

// usersLine is the line for the packages of m that use a changed one and were not built.
func (r *run) usersLine(m cargoproj.Metadata, names []string, late bool) string {
	reason, command := "not built", ""
	if late {
		reason = "time"
		command = " in " + r.job.Where(m.Root) + ". To build them once, run there: " + workspaceCommand(m) + continues
	}
	return r.job.NotChecked(reason) + ", though they use a package this commit changes: " + list(names) + command
}

// list is the first maxShown of items on one line, and how many more there are.
func list(items []string) string {
	shown := min(len(items), maxShown)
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
		names[i] = r.job.Name(p)
	}
	return list(names)
}

// compileError is the compile error f in u with its place, as far as it has them.
func (r *run) compileError(u unit, f finding) string {
	at, ok := f.main()
	if !ok {
		return f.Text
	}
	return fmt.Sprintf("%s:%d: %s", r.job.Name(u.path(at.File)), at.First, f.Text)
}
