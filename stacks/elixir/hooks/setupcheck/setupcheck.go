// Package setupcheck holds the Elixir part of the session-start setup check (zero setup, design
// 7.3): the Mix root walk (stack detector `elixir.mix_root`) and the setup detectors
// `elixir.package`, `elixir.config`, `elixir.rules`, `elixir.review_file`, `elixir.ci`, `elixir.version` and `elixir.rules_refresh` behind the `[[setup]]`
// items of stacks/elixir/stack.toml. The check itself (opt-outs, declines, the text) is
// core/go/setup.
//
// Project root: from the event's start folder walk up to the nearest mix.exs, then on to the
// outermost enclosing umbrella root (a mix.exs with apps_path whose apps directory contains the
// nearest one). No git needed. The walk stops at the Git toplevel when the start is inside Git,
// else at $HOME (or / when the start is outside $HOME, or $HOME cannot be resolved). Without Git
// the walk stops below $HOME: $HOME itself is never a Mix root. No mix.exs on the way up: no
// Elixir item, nothing is guessed.
//
// Text checks only (no mix, no network). mix.exs is read through package mixscan, the one reader
// it shares with `buenzli refresh` and the umbrella warning of fetch-rules. The dependency counts
// when the tuple {:buenzli_elixir (the atom must end there) stands as code: not in a comment,
// string, heredoc or sigil; prose mentions and a bare atom do not count. A dependency added through
// a variable or a function is not seen; a multi-line tuple counts. A mix.exs over
// setup.MaxFileBytes is logged as skipped and reads as no dependency.
//
// Every Elixir item reports "not missing" when .claude/rules holds hand-copied playbook rule
// files (a file named like a playbook Elixir rule or module that also holds a playbook rule id)
// and no generated Elixir file. The core items still apply there.
//
// Other text (rule files) is read with invalid UTF-8 as U+FFFD and universal newlines, and split with
// pycompat.SplitLines; "whitespace" is mixscan.PySpace, which the patterns below spell out
// because RE2's \s is ASCII only.
package setupcheck

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/userdirs"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// generatedHeader opens the header line of a file mix buenzli.rules_sync wrote.
const generatedHeader = "<!-- GENERATED v1 by mix buenzli.rules_sync;"

var generatedAnyRe = regexp.MustCompile(`^<!-- GENERATED v[0-9]+ by `)

// tracer sees each root walk ("walk", the start) and each read of a rule file ("rule", its path),
// so a test can count them per setup run. It travels in the run's context (withTracer); the
// binary never sets one.
type tracer func(kind, path string)

type tracerKey struct{}

// withTracer is ctx carrying t.
func withTracer(ctx context.Context, t tracer) context.Context {
	return context.WithValue(ctx, tracerKey{}, t)
}

// trace reports one walk or read to the tracer of ctx, if it carries one.
func trace(ctx context.Context, kind, path string) {
	if t, ok := ctx.Value(tracerKey{}).(tracer); ok {
		t(kind, path)
	}
}

// readable reports whether path is readable as far as it matters here: a regular file that opens for
// reading without blocking; one that does not leaves a log line.
func readable(ctx context.Context, path string) bool {
	f, err := fileio.Open(path)
	if err != nil {
		mixscan.LogSkipped(ctx, path, err)
		return false
	}
	f.Close()
	return true
}

func appsDir(ctx context.Context, path string) string {
	return mixscan.AppsDir(mixscan.Lines(ctx, path))
}

// headerHeadBytes bounds what ruleHeader reads of a rule file: the header sits at the start or
// right after the frontmatter.
const headerHeadBytes = 64 * 1024

// ruleHeader is the generator line at the start of a rule file or right after its frontmatter; ""
// when the first such line is something else. The front matter is read through core/go/mdscan, as
// core.rule_header reads it (an opener or closer may carry trailing blanks); an opener without a
// closer is no header.
func ruleHeader(ctx context.Context, path string) string {
	trace(ctx, "rule", path)
	data, err := fileio.Head(path, headerHeadBytes)
	if err != nil {
		mixscan.LogSkipped(ctx, path, err)
		return ""
	}
	text := pycompat.UniversalNewlines(pycompat.DecodeReplace(data))
	if _, body, ok := mdscan.FrontMatter(text); ok {
		text = strings.Join(strings.Split(text, "\n")[body:], "\n") // the lines after the closer
	} else if mdscan.IsDelimiter(strings.SplitN(text, "\n", 2)[0]) {
		return ""
	}
	lines := pycompat.SplitLines(text)
	index := 0
	if index < len(lines) && generatedAnyRe.MatchString(lines[index]) {
		return lines[index]
	}
	return ""
}

// MixRoot is the detector `elixir.mix_root` of the Elixir stack (core/go/stacks): the root
// walk of the setup check, umbrella included. It only stats and reads mix.exs. A stat error other
// than "not there" (a folder that cannot be searched) is returned when no root was found, so the
// caller counts the stack as absent and logs it (rule INPUT-01); a root found in spite of it wins.
func MixRoot(ctx context.Context, start, top string) (string, error) {
	trace(ctx, "walk", start)
	info, err := os.Stat(start)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return "", nil
		}
		return "", err // rule INPUT-01: the caller logs it and counts the stack as absent
	}
	if !info.IsDir() {
		return "", nil
	}
	var firstErr error
	isFile := func(path string) bool {
		info, err := os.Stat(path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) && firstErr == nil {
				firstErr = err
			}
			return false
		}
		return info.Mode().IsRegular()
	}
	if root := walkRoot(ctx, start, top, isFile); root != "" {
		return root, nil
	}
	return "", firstErr
}

// walkRoot is the root walk with the file test injected (MixRoot records stat errors through it).
// With Git it checks top and stops there; without Git it stops before $HOME and never checks the
// file-system root. top and $HOME are matched as the same folder (os.SameFile), whatever their
// spelling.
func walkRoot(ctx context.Context, start, top string, isFile func(string) bool) string {
	nogit := top == ""
	var isBound func(string) bool
	if nogit {
		isBound = project.SameDir(userdirs.Home()) // $HOME, else USERPROFILE on Windows
	} else {
		isBound = project.SameDir(top)
	}
	// stopBefore: without git $HOME and the file-system root are never checked
	stopBefore := func(dir string) bool { return nogit && (isBound(dir) || filepath.Dir(dir) == dir) }
	// stopAfter: with git the walk ends at top (checked); every walk ends at the file-system root
	stopAfter := func(dir string) bool { return (!nogit && isBound(dir)) || filepath.Dir(dir) == dir }
	near := ""
	directory := start
	for {
		if stopBefore(directory) {
			break
		}
		if isFile(filepath.Join(directory, "mix.exs")) {
			near = directory
			break
		}
		if stopAfter(directory) {
			break
		}
		directory = filepath.Dir(directory)
	}
	if near == "" {
		return ""
	}
	root := near
	for directory = near; !stopAfter(directory); {
		directory = filepath.Dir(directory)
		if stopBefore(directory) {
			break
		}
		mix := filepath.Join(directory, "mix.exs")
		if !isFile(mix) {
			continue
		}
		lines := mixscan.Lines(ctx, mix) // scanned once: the umbrella test and the apps directory share it
		umbrella := false
		for _, line := range lines {
			if line.IsUmbrella() {
				umbrella = true
				break
			}
		}
		if !umbrella {
			continue
		}
		apps := mixscan.AppsDir(lines)
		if apps == "" {
			apps = "apps"
		}
		if strings.HasPrefix(filepath.ToSlash(near)+"/", filepath.ToSlash(directory)+"/"+apps+"/") {
			root = directory
		}
	}
	return root
}

// mixFiles are the root mix.exs and those its apps can have. The apps folder's children are those a
// glob "*" matches: hidden folders are skipped, and so are plain files.
func mixFiles(ctx context.Context, root string) []string {
	apps := appsDir(ctx, filepath.Join(root, "mix.exs"))
	if apps == "" {
		apps = "apps"
	}
	files := []string{filepath.Join(root, "mix.exs")}
	entries, err := os.ReadDir(root + "/" + apps)
	if err != nil {
		mixscan.LogSkipped(ctx, root+"/"+apps, err)
	}
	for _, e := range entries { // ReadDir sorts by name, like sorted(glob)
		if !strings.HasPrefix(e.Name(), ".") && !e.Type().IsRegular() {
			files = append(files, root+"/"+apps+"/"+e.Name()+"/mix.exs")
		}
	}
	return files
}

// hasDependency: the root mix.exs or one app's mix.exs lists :buenzli_elixir.
func hasDependency(ctx context.Context, root string) bool {
	for _, path := range mixFiles(ctx, root) {
		// code: comments, strings, heredocs and sigils blanked
		if _, code := mixscan.Join(mixscan.Lines(ctx, path)); len(mixscan.Dependencies(code)) > 0 {
			return true
		}
	}
	return false
}

// ruleFiles are the *.md files of dir (hidden ones too, like pathlib's glob) that are regular files.
func ruleFiles(ctx context.Context, dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		mixscan.LogSkipped(ctx, dir, err)
		return nil
	}
	var files []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := os.Stat(path)
		if err != nil {
			mixscan.LogSkipped(ctx, path, err)
		} else if info.Mode().IsRegular() {
			files = append(files, path)
		}
	}
	return files
}

// generatedElixir tells whether .claude/rules of root holds a file mix buenzli.rules_sync wrote.
func generatedElixir(ctx context.Context, root string) bool {
	for _, path := range ruleFiles(ctx, filepath.Join(root, ".claude", "rules")) {
		if strings.HasPrefix(ruleHeader(ctx, path), generatedHeader) {
			return true
		}
	}
	return false
}

// handCopy: no generated Elixir file, and the core.hand_copy item's selection (setup.HandCopies:
// a header-less rule file under .claude/rules or a subfolder holding a registered rule line) finds
// one. The Elixir items stay silent there and leave the project to that offer; own rule files that
// only cite ids are no hand copy, so the items still speak in such a project. Like the core item,
// only files that were read count: an entry carrying an error (an own file over the read cap, an
// unreadable file or subfolder) is skipped, so it cannot silence the items with no offer made.
func handCopy(ctx context.Context, probe setup.Probe, root string) bool {
	if generated(ctx, probe, root) {
		return false
	}
	for _, f := range setup.HandCopies(root).Files {
		if f.Err == nil {
			return true
		}
	}
	return false
}
