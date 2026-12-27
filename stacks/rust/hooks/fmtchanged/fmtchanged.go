// Package fmtchanged is the PostToolUse hook `rust.fmt_changed` (post_edit and post_shell):
// rustfmt on the Rust files a tool call changed, reporting the files where rustfmt would change a
// line that differs from HEAD, each file once per session and agent.
//
// rustfmt gets each file on standard input, so it checks that file alone (the modules it declares
// are neither read nor needed) and still finds the rustfmt.toml above the file's folder. A limit of
// this: the "ignore" list of rustfmt.toml has no effect (a stable rustfmt does not know the key,
// and nightly does not apply it to standard input), so an ignored file is reported too. The
// edition is the one of the nearest Cargo.toml; an inherited one is asked of `cargo metadata`,
// once per workspace.
//
// The hook is advisory (context, never a block). A check that did not happen (no rustfmt, a
// toolchain that is not installed, a git that fails, a syntax error, a broken rustfmt.toml, output of an unknown
// form, a file over 4 MiB or too large to compare, ...) is told once per agent of a session; running out of the budget
// (option budget_ms, default 10000) or of the time of the git lookup is told at every run it
// happens. Files outside the project root, in a build folder, in a crate that `cargo vendor`
// copied or without a package are only logged.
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
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// maxFiles is how many files the message lists (count of files).
	maxFiles = 12
	// maxRanges is how many line ranges the line of a file lists (count of ranges).
	maxRanges = 10
	// defaultBudget is the deadline of one hook run (option budget_ms; unit: milliseconds).
	defaultBudget = 10_000
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration).
	lookupCap = 5 * time.Second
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
	// header starts the list of findings.
	header = "rustfmt on the Rust lines this change touches:"
	// footer ends it.
	footer = "\nFormat those lines (cargo fmt formats the whole package)."
	// moreLine stands for the line that counts the files left out, in its two-digit form: room is
	// kept for it when not every file fits.
	moreLine = "\n… and NN more"
	// findingMessage is the Message of a finding's key: one per file.
	findingMessage = "not rustfmt-formatted"
	// tooLarge is the reason for a file over maxSource or maxProduct.
	tooLarge cargoproj.Reason = "too_large"
)

// rustfmtArgs is the arguments of the rustfmt run; the file is on standard input.
func rustfmtArgs(edition string) []string {
	// A rustfmt.toml with print_misformatted_file_names would print the name instead of the diff.
	return []string{"--check", "--color", "never", "--edition", edition, "--config", "print_misformatted_file_names=false"}
}

// syntaxAt is the line of rustfmt's stderr that places an error in the file it read.
var syntaxAt = regexp.MustCompile(`(?m)^ *--> <stdin>:[0-9]+:[0-9]+\r?$`)

// hook is the seams of one run. The zero hook is the binary's.
type hook struct {
	cargoproj.Seams
	// changed is the lookup of a file's changed lines; nil = ChangedLines of one changes.Lookup per run.
	changed func(context.Context, string, model.EditedFile, time.Duration) (map[int]bool, bool, error)
}

// Handler is the hook: rustfmt on every Rust file the event edited, inside the project root,
// reported where it touches a line changed since HEAD, as advisory context.
func Handler() model.Handler { return hook{}.handle }

// The reasons for a file that is only logged.
const (
	skipNotRust     = "not_rust" // not even logged
	skipOutside     = "outside"
	skipMissing     = "missing"
	skipBuildFolder = "build_folder"
	skipVendored    = "vendored" // logged once per run, with the count
	skipNoPackage   = "no_package"
)

// A target is one edited file to check.
type target struct {
	edit     model.EditedFile
	manifest string // the nearest Cargo.toml
}

// locate is the manifest of the edited file, or why it is not checked.
func locate(ev model.Event, path string) (manifest, skip string) {
	if filepath.Ext(path) != ".rs" {
		return "", skipNotRust
	}
	base := ev.Root
	if base == "" {
		base = ev.Cwd
	}
	switch {
	case base != "" && !project.Inside(base, path):
		return "", skipOutside
	case !fileio.IsFile(path):
		return "", skipMissing
	case cargoproj.InBuildFolder(path, ev.Root):
		return "", skipBuildFolder
	case cargoproj.Vendored(path, ev.Root):
		return "", skipVendored
	}
	manifest, ok := cargoproj.NearestManifest(filepath.Dir(path), ev.Root)
	if !ok {
		return "", skipNoPackage
	}
	return manifest, ""
}

// targets is the files of the event to check, each once with the new texts of all its edits, and
// what was left out (path and reason).
func targets(ev model.Event) (check []target, skipped [][2]string) {
	at := map[string]int{}
	for _, e := range ev.Edits {
		if i, ok := at[e.Path]; ok {
			check[i].edit.ByDiff = check[i].edit.ByDiff || e.ByDiff
			check[i].edit.NewTexts = slices.Concat(check[i].edit.NewTexts, e.NewTexts)
			continue
		}
		manifest, skip := locate(ev, e.Path)
		switch skip {
		case "":
			at[e.Path] = len(check)
			check = append(check, target{edit: e, manifest: manifest})
		case skipNotRust:
		default:
			skipped = append(skipped, [2]string{e.Path, skip})
		}
	}
	return check, skipped
}

// A run is the state of one hook run.
type run struct {
	hook
	ev      model.Event
	base    string               // what a message names folders from
	lookups map[string]*metadata // by workspace folder: `cargo metadata` runs once each

	notices  []notice
	texts    map[reported.Key]bool // the keys of notices
	findings []finding
	left     []string // the workspace folder of each file there was no time for
	unread   []unread // the files that git could not compare with HEAD
}

// unread is the files of one workspace folder.
type unread struct {
	root  string
	files []string
}

// A notice is a line telling a check that did not happen.
type notice struct {
	key  reported.Key
	text string
}

// A finding is a file with lines rustfmt would change.
type finding struct {
	path   string
	ranges string
	single bool // one line only
}

// metadata is what one `cargo metadata` answered.
type metadata struct {
	meta cargoproj.Metadata
	out  cargoproj.Output
	err  error
}

func (h hook) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PostEdit && ev.Kind != model.PostShell {
		return model.Decision{}, nil
	}
	if h.changed == nil {
		h.changed = new(changes.Lookup).ChangedLines
	}
	budget := time.Duration(env.Options.Int("budget_ms", defaultBudget)) * time.Millisecond
	if env.Explain.Enabled() {
		explainRun(ctx, env.Explain, ev, budget)
		return model.Decision{}, nil
	}
	ctx, cancel := context.WithDeadline(ctx, h.Now().Add(budget))
	defer cancel()

	base := ev.Root
	if base == "" {
		base = ev.Cwd
	}
	r := &run{hook: h, ev: ev, base: base, lookups: map[string]*metadata{}, texts: map[reported.Key]bool{}}
	check, skipped := targets(ev)
	vendored := 0
	for _, s := range skipped {
		if s[1] == skipVendored {
			vendored++
			continue
		}
		cargoproj.LogEvent(ctx, hookName, map[string]any{"file": s[0], "outcome": "skipped", "reason": s[1]})
	}
	if vendored > 0 {
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "skipped", "reason": skipVendored, "files": vendored})
	}
	for _, s := range check {
		r.check(ctx, s)
	}
	return r.decision(context.WithoutCancel(ctx), env), nil
}

// seconds is the time since t0, to two decimals.
func (r *run) seconds(t0 time.Time) float64 {
	return math.Round(r.Now().Sub(t0).Seconds()*100) / 100
}

// timeUp notes that there was no time to check the file of s.
func (r *run) timeUp(ctx context.Context, s target, step string) {
	r.left = append(r.left, cargoproj.WorkspaceRoot(s.manifest, r.ev.Root))
	cargoproj.LogEvent(ctx, hookName, map[string]any{"file": s.edit.Path, "outcome": "timeout", "step": step})
}

// note notes that the file path was not checked, for reason in the workspace folder root, and the
// line that tells it.
func (r *run) note(ctx context.Context, path, root string, reason cargoproj.Reason, detail, text string) {
	cargoproj.LogEvent(ctx, hookName, map[string]any{"file": path, "outcome": "not_checked", "reason": string(reason), "detail": detail})
	k := cargoproj.NoticeKey(root, reason, detail)
	if !r.texts[k] {
		r.texts[k] = true
		r.notices = append(r.notices, notice{key: k, text: text})
	}
}

// notCheck is note with the usual line of reason.
func (r *run) notCheck(ctx context.Context, path, root string, reason cargoproj.Reason, detail string) {
	r.note(ctx, path, root, reason, detail, cargoproj.Notice(cargoproj.Where(r.base, root), reason, detail))
}

// rustfmtUnknown notes a failure of rustfmt that has no reason of its own, told with its line. The
// line shown names the tool; the key does not, so that the same line from cargo is told once.
func (r *run) rustfmtUnknown(ctx context.Context, path, root, line string) {
	shown := "rustfmt: " + cmp.Or(line, "it failed without an error line")
	r.note(ctx, path, root, cargoproj.Unknown, line, cargoproj.Notice(cargoproj.Where(r.base, root), cargoproj.Unknown, shown))
}

// check runs rustfmt on the file of s and notes what came of it.
func (r *run) check(ctx context.Context, s target) {
	path := s.edit.Path
	if ctx.Err() != nil {
		r.timeUp(ctx, s, "start")
		return
	}
	timeout := lookupCap
	if dl, has := ctx.Deadline(); has {
		timeout = max(0, min(timeout, dl.Sub(r.Now())))
	}
	set, all, err := r.changed(ctx, filepath.Dir(s.manifest), s.edit, timeout)
	if err != nil {
		if errors.Is(err, changes.ErrTimeout) {
			r.timeUp(ctx, s, "changed lines")
			return
		}
		cargoproj.LogEvent(ctx, hookName, map[string]any{"file": path, "outcome": "error", "step": "changed lines", "error": string(errkind.Of(err))})
		if errors.Is(err, changes.ErrGit) {
			r.gitFailed(s)
		}
		return
	}
	lines := cargoproj.Lines{Set: set, All: all}
	if !all && len(set) == 0 {
		cargoproj.LogEvent(ctx, hookName, map[string]any{"file": path, "outcome": "skipped", "reason": "no changed lines"})
		return
	}
	edition, root, ok := r.edition(ctx, s)
	if !ok {
		return
	}
	data, err := fileio.Read(path, maxSource)
	if err != nil {
		var big *fileio.TooLargeError
		if errors.As(err, &big) {
			r.skipTooLarge(ctx, path, root, fmt.Sprintf("is larger than %d MiB, the largest file this check reads", maxSource>>20))
			return
		}
		cargoproj.LogEvent(ctx, hookName, map[string]any{"file": path, "outcome": "error", "step": "read", "error": string(errkind.Of(err))})
		return
	}
	if n := lineCount(data); int64(n+ownLines)*int64(formattedBound(data, n)) > maxProduct {
		r.skipTooLarge(ctx, path, root, "is too large for this check (too many lines with too much punctuation)")
		return
	}
	r.rustfmt(ctx, s, root, edition, data, lines)
}

// gitFailed notes that git could not compare the file of s with HEAD.
func (r *run) gitFailed(s target) {
	root := cargoproj.WorkspaceRoot(s.manifest, r.ev.Root)
	name := cargoproj.OneLine(cargoproj.RelativeTo(r.ev.Cwd, s.edit.Path), 200)
	i := slices.IndexFunc(r.unread, func(u unread) bool { return u.root == root })
	if i < 0 {
		i = len(r.unread)
		r.unread = append(r.unread, unread{root: root})
	}
	r.unread[i].files = append(r.unread[i].files, name)
}

// skipTooLarge notes that the file path was not checked because it passes a limit, which limit
// names. A file is told once, whichever limit it passes.
func (r *run) skipTooLarge(ctx context.Context, path, root, limit string) {
	name := cargoproj.RelativeTo(root, path)
	r.note(ctx, path, root, tooLarge, name, fmt.Sprintf("Rust check skipped in %s: %s %s.",
		cargoproj.Where(r.base, root), cargoproj.OneLine(name, 200), limit))
}

// rustfmt runs rustfmt on data, the file of s, and notes what came of it.
func (r *run) rustfmt(ctx context.Context, s target, root, edition string, data []byte, changed cargoproj.Lines) {
	path := s.edit.Path
	t0 := r.Now()
	out, err := r.Runner()(ctx, cargoproj.Call{
		Dir:    filepath.Dir(path),
		Name:   "rustfmt",
		Args:   rustfmtArgs(edition),
		Stdin:  data,
		MaxOut: maxOutput,
	})
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		r.timeUp(ctx, s, "rustfmt")
	case errors.Is(err, exec.ErrNotFound):
		r.notCheck(ctx, path, root, cargoproj.RustfmtMissing, "")
	case err != nil:
		r.rustfmtUnknown(ctx, path, root, err.Error())
	// An error that rustfmt places in the file is exit 1, or 101 for one that ends its lexer.
	case out.Code != 0 && syntaxAt.Match(out.Stderr):
		name := cargoproj.RelativeTo(root, path)
		r.note(ctx, path, root, cargoproj.SyntaxError, name, cargoproj.SyntaxNotice(cargoproj.Where(r.base, root), name, edition))
	case out.Code != 0:
		if reason, line := cargoproj.Classify(withoutWarnings(out.Stderr)); reason == cargoproj.Unknown {
			r.rustfmtUnknown(ctx, path, root, line)
		} else {
			r.notCheck(ctx, path, root, reason, "")
		}
	default:
		// Differences are exit 0 too: only the output says.
		cut := out.StdoutTruncated
		hunks, clean := readOutput(out.Stdout, data, cut)
		found := touching(hunks, changed, lineCount(data))
		switch {
		case len(found) > 0:
			ranges, single := rangeText(found)
			r.findings = append(r.findings, finding{path: path, ranges: ranges, single: single})
		case !clean && cut:
			r.notCheck(ctx, path, root, cargoproj.Unknown, "rustfmt printed more than 1 MiB for "+cargoproj.RelativeTo(root, path))
			return
		case !clean && len(hunks) == 0:
			r.notCheck(ctx, path, root, cargoproj.Unknown, "rustfmt's output has an unknown form")
			return
		}
		cargoproj.LogEvent(ctx, hookName, map[string]any{"file": path, "outcome": "checked", "seconds": r.seconds(t0), "issues": min(len(found), 1)})
	}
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

// edition is the edition of the file's package and the folder of its workspace; ok is false when
// the file cannot be checked (noted).
func (r *run) edition(ctx context.Context, s target) (edition, root string, ok bool) {
	root = cargoproj.WorkspaceRoot(s.manifest, r.ev.Root)
	known := r.lookups[root]
	if known != nil && known.err == nil && known.meta.Root != "" {
		root = known.meta.Root
	}
	folder := filepath.Dir(s.manifest)
	stated, err := cargoproj.ReadEdition(s.manifest)
	switch {
	case errors.Is(err, cargoproj.ErrNoPackage):
		cargoproj.LogEvent(ctx, hookName, map[string]any{"file": s.edit.Path, "outcome": "skipped", "reason": skipNoPackage})
		return "", "", false
	case err != nil:
		cargoproj.LogEvent(ctx, hookName, map[string]any{"file": s.edit.Path, "outcome": "error", "step": "manifest", "detail": err.Error()})
		r.notCheck(ctx, s.edit.Path, root, cargoproj.EditionUnknown, cargoproj.RelativeTo(root, s.manifest))
		return "", "", false
	case !stated.Inherited:
		return stated.Value, root, true
	}
	if known == nil {
		known = &metadata{}
		known.meta, known.out, known.err = cargoproj.ReadMetadata(ctx, r.Runner(), folder)
		r.lookups[cargoproj.WorkspaceRoot(s.manifest, r.ev.Root)] = known
		if known.err == nil && known.meta.Root != "" {
			root = known.meta.Root
		}
	}
	switch err := known.err; {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		r.timeUp(ctx, s, "metadata")
	case err != nil:
		reason, detail := cargoproj.Failure(known.out, err, root, s.manifest)
		r.notCheck(ctx, s.edit.Path, root, reason, detail)
	default:
		if pkg, found := known.meta.Package(s.manifest); found && pkg.Edition != "" {
			return pkg.Edition, root, true
		}
		r.notCheck(ctx, s.edit.Path, root, cargoproj.EditionUnknown, cargoproj.RelativeTo(root, s.manifest))
	}
	return "", "", false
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

// touching is the lines, ascending and each once, of the hunks that touch a changed line, without
// lines past the file's end at count.
func touching(hunks []hunk, changed cargoproj.Lines, count int) (lines []int) {
	for _, h := range hunks {
		if !changed.Touches(h.Lines[0], h.Lines[len(h.Lines)-1]) {
			continue
		}
		for _, n := range h.Lines {
			if n <= count {
				lines = append(lines, n)
			}
		}
	}
	slices.Sort(lines)
	return slices.Compact(lines)
}

// rangeText writes ascending lines as "7-8, 17", at most maxRanges ranges; single is true for one
// line.
func rangeText(lines []int) (text string, single bool) {
	var ranges []string
	for i := 0; i < len(lines); {
		j := i
		for j+1 < len(lines) && lines[j+1] == lines[j]+1 {
			j++
		}
		if len(ranges) == maxRanges {
			ranges = append(ranges, "and more")
			break
		}
		r := strconv.Itoa(lines[i])
		if j > i {
			r += "-" + strconv.Itoa(lines[j])
		}
		ranges = append(ranges, r)
		i = j + 1
	}
	return strings.Join(ranges, ", "), len(lines) == 1
}

// line is the finding as a line of the message, with its line break, the path seen from cwd.
func (f finding) line(cwd string) string {
	are := "lines " + f.ranges + " are not formatted as rustfmt formats them"
	if f.single {
		are = "line " + f.ranges + " is not formatted as rustfmt formats it"
	}
	return "\n- " + cargoproj.OneLine(cargoproj.RelativeTo(cwd, f.path), 200) + ": " + are
}

func (f finding) key() reported.Key { return reported.Key{File: f.path, Message: findingMessage} }

// timeLine names the files there was no time for; "" without one.
func (r *run) timeLine() string {
	n := len(r.left)
	if n == 0 {
		return ""
	}
	where := cargoproj.Where(r.base, r.left[0])
	if slices.ContainsFunc(r.left, func(root string) bool { return root != r.left[0] }) {
		where = cargoproj.Where(r.base, r.base)
	}
	files := "files"
	if n == 1 {
		files = "file"
	}
	return fmt.Sprintf("Not checked (time): %d changed Rust %s in %s.", n, files, where)
}

// decision builds the message of the run from what this agent was not told yet, and records what
// the message holds: what does not fit in the room of env is told by a later run.
func (r *run) decision(ctx context.Context, env model.HookEnv) model.Decision {
	for _, u := range r.unread {
		if text, ok := notchecked.Append(env, "", "git failed", u.files); ok {
			r.notices = append(r.notices, notice{key: cargoproj.NoticeKey(u.root, cargoproj.GitFailed, hookName), text: text})
		}
	}
	keys := make([]reported.Key, 0, len(r.notices)+len(r.findings))
	for _, n := range r.notices {
		keys = append(keys, n.key)
	}
	for _, f := range r.findings {
		keys = append(keys, f.key())
	}
	set := reported.Open(env.DataDir, r.ev.SessionID, r.ev.AgentID)
	fresh := map[reported.Key]bool{}
	for _, k := range set.Unseen(ctx, keys) {
		fresh[k] = true
	}

	b := env.Budget
	var lead []string
	var told []reported.Key
	for _, n := range r.notices {
		if fresh[n.key] && b.Fit(append(lead, n.text), "\n", env.Room) > len(lead) {
			lead = append(lead, n.text)
			told = append(told, n.key)
		}
	}
	if t := r.timeLine(); t != "" && b.Fit(append(lead, t), "\n", env.Room) > len(lead) {
		lead = append(lead, t)
	}

	var files []finding
	for _, f := range r.findings {
		if fresh[f.key()] {
			files = append(files, f)
		}
	}
	lines := make([]string, min(len(files), maxFiles))
	for i := range lines {
		lines[i] = files[i].line(r.ev.Cwd)
	}
	room := env.Room - b.Len(header) - b.Len(footer)
	if len(lead) > 0 {
		room -= b.Len(strings.Join(lead, "\n")) + 1
	}
	shown := b.Fit(lines, "", room)
	if shown < len(files) { // the "more" line is printed
		shown = b.Fit(lines, "", room-b.Len(moreLine))
	}
	text := strings.Join(lead, "\n")
	if shown > 0 {
		list := header + strings.Join(lines[:shown], "")
		if rest := len(files) - shown; rest > 0 {
			list += "\n… and " + strconv.Itoa(rest) + " more"
		}
		if text != "" {
			text += "\n"
		}
		text += list + footer
		for _, f := range files[:shown] {
			told = append(told, f.key())
		}
	}
	if text == "" {
		return model.Decision{}
	}
	set.Record(ctx, told)
	return model.Decision{Context: []string{text}}
}
