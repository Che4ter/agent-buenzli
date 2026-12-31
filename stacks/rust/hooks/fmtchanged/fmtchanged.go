// Package fmtchanged is the PostToolUse hook `rust.fmt_changed` (post_edit and post_shell):
// rustfmt on the Rust files a tool call changed, reporting the files where rustfmt would change a
// line of that change, each file once per session and agent. The flow around rustfmt is that of
// checkrun.
//
// rustfmt gets each file on standard input, so it checks that file alone (the modules it declares
// are neither read nor needed) and still finds the rustfmt.toml above the file's folder. A limit of
// this: the "ignore" list of rustfmt.toml has no effect (a stable rustfmt does not know the key,
// and nightly does not apply it to standard input), so an ignored file is reported too. The
// edition is the one of the nearest Cargo.toml; an inherited one is asked of `cargo metadata`,
// once per workspace.
//
// Env: BUENZLI_RUST_LOG (append the outcome, file, timing of each step as JSON lines).
package fmtchanged

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// defaultBudget is the deadline of one hook run (option budget_ms; unit: milliseconds).
	defaultBudget = 10_000
	// maxSource is the largest file that is checked (unit: bytes).
	maxSource = 4 << 20
	// maxProduct bounds (a file's lines + ownLines) times formattedBound of it, which maxSource
	// alone does not do: rustfmt --check needs 4 bytes for each pair of a line of the file and a
	// line of its formatted form. With it that is about 2 GiB for an extreme generated file, and
	// well below 0.5 GiB for ordinary code. The indentation of deeply nested modules is not in the
	// bound.
	maxProduct = 400_000_000
	// ownLines stands for what rustfmt needs for a formatted line besides comparing it, about as
	// much as comparing it with this many lines (unit: lines).
	ownLines = 100
	// maxOutput is what is read of rustfmt's standard output (unit: bytes).
	maxOutput = 1 << 20
	// hookName is the hook field of its log lines.
	hookName = "rust.fmt_changed"
	// tooLarge is the reason for a file over maxSource or maxProduct, unreadable for one that cannot
	// be read.
	tooLarge   cargoproj.Reason = "too_large"
	unreadable cargoproj.Reason = "unreadable"
)

// rustfmtArgs is the arguments of the rustfmt run; the file is on standard input.
func rustfmtArgs(edition string) []string {
	// A rustfmt.toml with print_misformatted_file_names would print the name instead of the diff.
	return []string{"--check", "--color", "never", "--edition", edition, "--config", "print_misformatted_file_names=false"}
}

// syntaxAt is the line of rustfmt's stderr that places an error in the file it read.
var syntaxAt = regexp.MustCompile(`(?m)^ *--> <stdin>:[0-9]+:[0-9]+\r?$`)

// Handler is the hook: rustfmt on every Rust file the event edited, inside the project root,
// reported where it touches a changed line, as advisory context.
func Handler() model.Handler { return check(cargoproj.Seams{}).Edits() }

// check is rustfmt on the edited files, with the seams of its runs.
func check(seams cargoproj.Seams) checkrun.Check {
	return checkrun.Check{
		Hook:        hookName,
		LogVariable: cargoproj.LogVariable,
		Language:    "Rust",
		Kind:        "Rust file",
		Tool:        "rustfmt",
		Header:      "rustfmt on the Rust lines this change touches (format those lines; cargo fmt formats the whole package):",
		Place:       "workspace",
		Suffixes:    []string{".rs"},
		Budget:      defaultBudget,
		Group:       checkrun.PerFile(workspaceOf),
		Run: checkrun.Each(func(ctx context.Context, job checkrun.Job, u checkrun.Unit) checkrun.Outcome {
			r := &run{Seams: seams, job: job, unit: u, root: u.Root}
			for _, f := range u.Files {
				r.check(ctx, f)
			}
			return r.out
		}),
		Plan:  plan,
		Clock: seams.Clock,
	}
}

// workspaceOf is the folder of the workspace of the Rust file, or why the file is not one to check.
func workspaceOf(top, file string) (root, skip string) {
	switch {
	case cargoproj.InBuildFolder(file, top):
		return "", "build folder"
	case cargoproj.Vendored(file, top):
		return "", "vendored"
	}
	manifest, ok := cargoproj.NearestManifest(filepath.Dir(file), top)
	if !ok {
		return "", "no package"
	}
	if _, err := cargoproj.ReadEdition(manifest); errors.Is(err, cargoproj.ErrNoPackage) {
		return "", "no package"
	}
	return cargoproj.WorkspaceRoot(manifest, top), ""
}

// plan is what the run would do with the files of u.
func plan(_ context.Context, u checkrun.Unit) (steps []string, skip string) {
	for _, file := range u.Files {
		manifest, _ := cargoproj.NearestManifest(filepath.Dir(file), u.Top)
		stated, err := cargoproj.ReadEdition(manifest)
		edition := stated.Value
		switch {
		case err != nil:
			steps = append(steps, fmt.Sprintf("not checked: the edition of %s cannot be read (%s)", cargoproj.RelativeTo(u.Root, file), err.Error()))
			continue
		case stated.Inherited:
			edition = "<inherited>"
			steps = append(steps, "edition: inherited from the workspace, read with cargo metadata (not run by explain)")
		default:
			steps = append(steps, "edition: "+edition)
		}
		steps = append(steps, fmt.Sprintf("would run: rustfmt %s, in %s, the file on standard input (not run by explain)",
			strings.Join(rustfmtArgs(edition), " "), cargoproj.RelativeTo(u.Root, filepath.Dir(file))))
	}
	return steps, ""
}

// A run is the state of the check of one workspace.
type run struct {
	cargoproj.Seams
	job  checkrun.Job
	unit checkrun.Unit
	root string    // the folder of the workspace, as cargo metadata names it once it was asked
	meta *metadata // nil until a file needs it
	out  checkrun.Outcome
}

// metadata is what `cargo metadata` answered.
type metadata struct {
	meta cargoproj.Metadata
	out  toolrun.Output
	err  error
}

// timeUp notes that there was no time to check the file.
func (r *run) timeUp(ctx context.Context, file, step string) {
	r.out.Late = append(r.out.Late, file)
	r.job.Log(ctx, map[string]any{"file": file, "outcome": "timeout", "step": step})
}

// note notes that the file was not checked for reason, and the line that tells it.
func (r *run) note(ctx context.Context, file string, reason cargoproj.Reason, detail, text string) {
	r.job.Log(ctx, map[string]any{"file": file, "outcome": "not_checked", "reason": string(reason), "detail": detail})
	k := cargoproj.NoticeKey(r.root, reason, detail)
	if !slices.ContainsFunc(r.out.Gaps, func(g checkrun.Gap) bool { return g.Key == k }) {
		r.out.Gaps = append(r.out.Gaps, checkrun.Gap{Key: k, Text: text})
	}
}

// notCheck is note with the usual line of reason.
func (r *run) notCheck(ctx context.Context, file string, reason cargoproj.Reason, detail string) {
	r.note(ctx, file, reason, detail, cargoproj.Notice(r.job.Where(r.root), reason, detail))
}

// rustfmtUnknown notes a failure of rustfmt that has no reason of its own, told with its line. The
// line shown names the tool; the key does not, so that the same line from cargo is told once.
func (r *run) rustfmtUnknown(ctx context.Context, file, line string) {
	shown := "rustfmt: " + cmp.Or(line, "it failed without an error line")
	r.note(ctx, file, cargoproj.Unknown, line, cargoproj.Notice(r.job.Where(r.root), cargoproj.Unknown, shown))
}

// skip notes that the file was not checked for what says is wrong with it. A file is told once per
// reason, whatever is wrong.
func (r *run) skip(ctx context.Context, file string, reason cargoproj.Reason, says string) {
	name := cargoproj.RelativeTo(r.root, file)
	r.note(ctx, file, reason, name, fmt.Sprintf("Rust check skipped in %s: %s %s.", r.job.Where(r.root), notchecked.OneLine(name, 200), says))
}

// check runs rustfmt on the file and notes what came of it.
func (r *run) check(ctx context.Context, file string) {
	if ctx.Err() != nil {
		r.timeUp(ctx, file, "start")
		return
	}
	edition, ok := r.edition(ctx, file)
	if !ok {
		return
	}
	data, err := fileio.Read(file, maxSource)
	if err != nil {
		var big *fileio.TooLargeError
		if errors.As(err, &big) {
			r.skip(ctx, file, tooLarge, fmt.Sprintf("is larger than %d MiB, the largest file this check reads", maxSource>>20))
			return
		}
		r.job.Log(ctx, map[string]any{"file": file, "outcome": "error", "step": "read", "error": string(errkind.Of(err))})
		r.skip(ctx, file, unreadable, "cannot be read")
		return
	}
	if n := lineCount(data); int64(n+ownLines)*int64(formattedBound(data, n)) > maxProduct {
		r.skip(ctx, file, tooLarge, "is too large for this check (too many lines with too much punctuation)")
		return
	}
	r.rustfmt(ctx, file, edition, data)
}

// rustfmt runs rustfmt on data, the content of the file, and notes what came of it.
func (r *run) rustfmt(ctx context.Context, file, edition string, data []byte) {
	t0 := r.job.Now()
	out, err := r.Runner()(ctx, toolrun.Call{
		Dir:    filepath.Dir(file),
		Name:   "rustfmt",
		Args:   rustfmtArgs(edition),
		Stdin:  data,
		MaxOut: maxOutput,
	})
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		r.timeUp(ctx, file, "rustfmt")
	case errors.Is(err, exec.ErrNotFound):
		r.notCheck(ctx, file, cargoproj.RustfmtMissing, "")
	case err != nil:
		r.rustfmtUnknown(ctx, file, err.Error())
	// An error that rustfmt places in the file is exit 1, or 101 for one that ends its lexer.
	case out.Code != 0 && syntaxAt.Match(out.Stderr):
		name := cargoproj.RelativeTo(r.root, file)
		r.note(ctx, file, cargoproj.SyntaxError, name, cargoproj.SyntaxNotice(r.job.Where(r.root), name, edition))
	case out.Code != 0:
		if reason, line := cargoproj.Classify(withoutWarnings(out.Stderr)); reason == cargoproj.Unknown {
			r.rustfmtUnknown(ctx, file, line)
		} else {
			r.notCheck(ctx, file, reason, "")
		}
	default:
		if r.read(ctx, file, data, out) {
			r.out.Checked = true
			r.out.Scopes = append(r.out.Scopes, checkrun.Scope{Path: file, Answered: true, Log: map[string]any{
				"file": file, "outcome": "checked", "seconds": math.Round(r.job.Now().Sub(t0).Seconds()*100) / 100}})
		}
	}
}

// read notes what the output of rustfmt says about data, the content of the file, and reports whether
// that is a whole answer. Differences are exit 0 too: only the output says.
func (r *run) read(ctx context.Context, file string, data []byte, out toolrun.Output) bool {
	cut := out.StdoutTruncated
	hunks, clean := readOutput(out.Stdout, data, cut)
	if len(hunks) > 0 {
		r.out.Findings = append(r.out.Findings, checkrun.Unformatted("rustfmt", file, hunks))
	}
	switch {
	case !clean && cut:
		r.notCheck(ctx, file, cargoproj.Unknown, "rustfmt printed more than 1 MiB for "+cargoproj.RelativeTo(r.root, file))
	case !clean && len(hunks) == 0:
		r.notCheck(ctx, file, cargoproj.Unknown, "rustfmt's output has an unknown form")
	default:
		return true
	}
	return false
}

// withoutWarnings is rustfmt's stderr without its warnings about rustfmt.toml, which come before
// the error and are not it.
func withoutWarnings(stderr []byte) string {
	var b strings.Builder
	for line := range bytes.Lines(stderr) {
		if !bytes.HasPrefix(line, []byte("Warning: ")) {
			b.Write(line)
		}
	}
	return b.String()
}

// edition is the edition of the file's package; ok is false when the file cannot be checked (noted).
func (r *run) edition(ctx context.Context, file string) (edition string, ok bool) {
	manifest, _ := cargoproj.NearestManifest(filepath.Dir(file), r.unit.Top) // the one that grouped the file
	stated, err := cargoproj.ReadEdition(manifest)
	switch {
	case err != nil:
		r.job.Log(ctx, map[string]any{"file": file, "outcome": "error", "step": "manifest", "detail": err.Error()})
		r.notCheck(ctx, file, cargoproj.EditionUnknown, cargoproj.RelativeTo(r.root, manifest))
		return "", false
	case !stated.Inherited:
		return stated.Value, true
	}
	if r.meta == nil {
		r.meta = &metadata{}
		r.meta.meta, r.meta.out, r.meta.err = cargoproj.ReadMetadata(ctx, r.Runner(), filepath.Dir(manifest))
		if r.meta.err == nil {
			r.root = cmp.Or(r.meta.meta.Root, r.root)
		}
	}
	switch err := r.meta.err; {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		r.timeUp(ctx, file, "metadata")
	case err != nil:
		reason, detail := cargoproj.Failure(r.meta.out, err, r.root, manifest)
		r.notCheck(ctx, file, reason, detail)
	default:
		if pkg, found := r.meta.meta.Package(manifest); found && pkg.Edition != "" {
			return pkg.Edition, true
		}
		r.notCheck(ctx, file, cargoproj.EditionUnknown, cargoproj.RelativeTo(r.root, manifest))
	}
	return "", false
}

// lineCount is the number of lines of data.
func lineCount(data []byte) int {
	n := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// formattedBound is what the number of lines of rustfmt's formatted form of data, a file of
// lines lines, is taken to stay within. rustfmt starts a new line only at a punctuation mark or at
// the words "as", "where" and "if", so each of those counts, those in strings and comments too; a
// brace counts twice, for "{a}" becomes three lines and "if a{b}" four with a rustfmt.toml that puts
// braces on their own lines. "if" counts twice: before a match guard it breaks, and rustfmt then
// puts braces around the body of the arm. Not bounded: wrap_comments and format_strings, which a nightly
// rustfmt has, break at spaces.
func formattedBound(data []byte, lines int) int {
	n := lines + bytes.Count(data, []byte("{")) + bytes.Count(data, []byte("}"))
	for i, c := range data {
		switch {
		case c > ' ' && c < 0x7f && !inWord(c):
			n++
		case c == 'a' && wordAt(data, i, "as"), c == 'w' && wordAt(data, i, "where"):
			n++
		// Before the guard of a match arm, and then twice more for the braces put around its body.
		case c == 'i' && wordAt(data, i, "if"):
			n += 2
		}
	}
	return n
}

// wordAt reports whether the word stands at data[i:], not as a part of a longer one.
func wordAt(data []byte, i int, word string) bool {
	end := i + len(word)
	return end <= len(data) && string(data[i:end]) == word &&
		(i == 0 || !inWord(data[i-1])) && (end == len(data) || !inWord(data[end]))
}

// inWord reports whether c is part of an identifier or a number; every byte of a character
// outside ASCII counts as one.
func inWord(c byte) bool {
	return c == '_' || c >= 0x80 || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
