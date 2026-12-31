package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

var (
	envAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// wrappers are words that may stand before the command word without being it (YAML list dash and
// `key:` words, env assignments and these runners).
var wrappers = map[string]bool{"-": true, "exec": true, "sudo": true, "time": true, "env": true, "command": true,
	"then": true, "do": true, "if": true, "elif": true, "else": true, "!": true}

// notRunning are command words whose arguments are not run: a line that only prints or searches
// text holding the command does not have the command.
var notRunning = map[string]bool{"echo": true, "printf": true, "cat": true, "grep": true, "egrep": true,
	"fgrep": true, "rg": true, "sed": true, "awk": true, "head": true, "tail": true, "less": true, "man": true,
	"which": true, "type": true, "test": true, "[": true}

// commandPresent is the one matcher of "this file runs that command" (the CI items and the spec
// gate). A line whose first non-space character is # is skipped, every other line ends at a # that
// follows a blank outside quotes, and the value of a `name:` key (a step's title, also as a block
// scalar) is skipped. What is left is cut into command segments at &&, ||, ; and |; in one segment
// the words (quotes, brackets, parentheses and commas trimmed) must hold tokens as whole words in
// order, so `--check` is not `--checksum` and `spec-check` is not `spec-checker`; other words may
// stand between them (flags). The segment's command word, the first word that is not a YAML `-` or `key:`, an env assignment or one of
// wrappers, must not be one of notRunning (`echo spec-check`). Mix aliases and YAML put the
// command inside a list or after `run:`, so no stricter command-position rule is used.
func commandPresent(text string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	text = strings.NewReplacer("\\\r\n", " ", "\\\n", " ").Replace(text) // a continued line is one line
	title := -1                                                          // the column of a `name:` key whose block scalar is being skipped
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if title >= 0 && (strings.TrimSpace(line) == "" || len(line)-len(trimmed) > title) {
			continue
		}
		title = -1
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := nameKey.FindStringSubmatch(line); m != nil {
			if blockHeader.MatchString(m[2]) {
				title = len(m[1])
			}
			continue
		}
		// cut twice: a quoted YAML scalar holds a shell line with comments of its own
		for _, seg := range splitSegments(CutComment(unquoteScalar(CutComment(line)))) {
			if segmentHas(seg, tokens) {
				return true
			}
		}
	}
	return false
}

var (
	// nameKey is a line `name: value` or `- name: value`: the text before the key, and the value.
	nameKey = regexp.MustCompile(`^(\s*(?:-\s+)?)name:(?:\s+(.*))?$`)
	// blockHeader is a value that opens a YAML block scalar (`|`, `>-`, `|2`).
	blockHeader = regexp.MustCompile(`^[|>][0-9+-]*\s*(?:#.*)?$`)
)

// CutComment is line up to the first # that follows a blank outside single and double quotes (a
// backslash escapes the next character outside single quotes).
func CutComment(line string) string {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && quote != '\'':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '#' && i > 0 && (line[i-1] == ' ' || line[i-1] == '\t'):
			return line[:i]
		}
	}
	return line
}

// yamlScalar is a line `key: "value"`, `- 'value'` or `- key: "value"` whose whole value is quoted.
var yamlScalar = regexp.MustCompile(`^(\s*(?:-\s+)*(?:[A-Za-z0-9_.-]+:\s+)?)(?:"([^"]*)"|'([^']*)')\s*$`)

// unquoteScalar drops the quotes of a YAML value that is the whole value of a key or list item,
// so `run: "echo a && buenzli fetch-rules --check"` is cut at && like the unquoted form; a quote
// inside a command line (`echo "a | b"`) stays.
func unquoteScalar(line string) string {
	m := yamlScalar.FindStringSubmatch(line)
	if m == nil || strings.TrimSpace(m[1]) == "" {
		return line
	}
	return m[1] + m[2] + m[3]
}

// splitSegments cuts a line at &&, ||, ; and | outside single and double quotes (a backslash
// escapes the next character outside single quotes).
func splitSegments(line string) []string {
	var segs []string
	start, quote := 0, byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == ';' || c == '|' || (c == '&' && i+1 < len(line) && line[i+1] == '&'):
			segs = append(segs, line[start:i])
			if (c == '|' || c == '&') && i+1 < len(line) && line[i+1] == c {
				i++
			}
			start = i + 1
		}
	}
	return append(segs, line[start:])
}

func segmentHas(seg string, tokens []string) bool {
	var words []string
	for _, w := range strings.Fields(seg) {
		if w = strings.Trim(w, "\"'()[]{},"); w != "" {
			words = append(words, w)
		}
	}
	i := 0
	for i < len(words) && (wrappers[words[i]] || envAssign.MatchString(words[i]) || strings.HasSuffix(words[i], ":")) {
		i++
	}
	if i < len(words) && notRunning[filepath.Base(words[i])] {
		return false
	}
	next := 0
	for _, w := range words {
		if w == tokens[next] {
			if next++; next == len(tokens) {
				return true
			}
		}
	}
	return false
}

// hasCommand: commandPresent for a whitespace-separated pattern
// (`buenzli fetch-rules --root . --check` has `fetch-rules --check`).
func hasCommand(text, pattern string) bool { return commandPresent(text, strings.Fields(pattern)) }

// CICommand is the shared logic of the CI items (core.ci_command), for stack detectors that gate it.
func CICommand(ctx context.Context, p Probe) (Result, error) { return detectCICommand(ctx, p) }

// ciOptions are the item options of core.ci_command; a value of another JSON type is as absent.
type ciOptions struct {
	pattern    string   // a JSON string; "" fails the detector
	stack      string   // a JSON string; "" means the Git root
	configGate bool     // true only for JSON true
	extraFiles []string // the string items of a list ("" items skipped by the caller)
}

func readCIOptions(o model.Options) ciOptions {
	return ciOptions{pattern: o.String("pattern", ""), stack: o.String("stack", ""), configGate: o.Bool("config_gate", false),
		extraFiles: o.Strings("extra_files", nil)}
}

// detectCICommand: workflows exist at the Git root (the item root without Git) and none of them,
// nor options.extra_files (relative to the item root), has options.pattern on a non-comment line.
// Options: pattern (required), extra_files, config_gate (true: only where
// buenzli.toml passes the gate of core.rules), stack (the item root is that stack's root, as found by
// its detector, instead of the Git root). A file over MaxFileBytes or beyond MaxFiles is logged
// and not read; with no match and something unread the answer is "not missing", never a guess.
func detectCICommand(_ context.Context, p Probe) (Result, error) {
	opts := readCIOptions(p.Options)
	pattern := opts.pattern
	if pattern == "" {
		return Result{}, errors.New("core.ci_command needs options.pattern")
	}
	root := p.Top
	if name := opts.stack; name != "" {
		if root = p.StackRoots[name]; root == "" {
			return Result{}, nil
		}
	}
	if root == "" {
		return Result{}, nil // no Git and no stack root: not a project
	}
	if opts.configGate {
		gate, err := nonElixirConfig(p, root)
		if err != nil || !gate {
			return Result{}, err
		}
	}
	base := root
	if p.Top != "" {
		base = p.Top
	}
	files, unread := Workflows(base, func(path string, err error) { skipFile(p, path, err) })
	if len(files) == 0 && !unread {
		return Result{}, nil
	}
	for _, rel := range opts.extraFiles {
		if rel != "" {
			files = append(files, filepath.Join(root, filepath.FromSlash(rel)))
		}
	}
	for _, path := range files {
		data, err := fileio.Read(path, MaxFileBytes)
		if fileio.IsNotExist(err, path) {
			continue
		}
		if err != nil {
			skipFile(p, path, err)
			unread = true
			continue
		}
		if hasCommand(string(data), pattern) {
			return Result{Root: root}, nil
		}
	}
	return Result{Missing: !unread, Root: root}, nil
}

// Workflows lists the GitHub Actions workflow files below base, at most MaxFiles of them. skip is
// told each thing that is left out, and unread says that something was.
func Workflows(base string, skip func(path string, err error)) (files []string, unread bool) {
	dir := filepath.Join(base, ".github", "workflows")
	files, err := fileio.List(dir, ".yml", ".yaml")
	if err != nil && !fileio.IsNotExist(err, dir) {
		skip(dir, err)
		unread = true
	}
	if len(files) > MaxFiles {
		skip(dir, fmt.Errorf("more than %d workflow files, the rest is not read", MaxFiles))
		files, unread = files[:MaxFiles], true
	}
	return files, unread
}

// specGateTimeout bounds the Git calls of core.spec_gate (the shared deadline bounds them all).
const specGateTimeout = 4 * time.Second

// detectSpecGate: a Git project with at least one tracked file matching the spec globs whose
// pre-commit hook (`git rev-parse --git-path hooks`, which honours core.hooksPath and linked
// worktrees) does not run the spec check. The item root is the Git toplevel: a gate is per
// repository. The globs ([spec] of buenzli.toml, else the defaults) are read from the root the
// gate runs on: the Elixir root when there is one, else the toplevel. The hook file is read up to
// HeaderBytes; an unreadable hook or spec list is an error (skipped), never "missing".
func detectSpecGate(ctx context.Context, p Probe) (Result, error) {
	top := p.Top
	if top == "" {
		return Result{}, nil
	}
	sh := newShell(p.targetOS(), p.Harness)
	gateRoot, command, note := top, "", mixGateNote
	if slices.Contains(p.Stacks, "elixir") {
		command = mixSpecGate("", "")
		if r := p.StackRoots["elixir"]; r != "" && !project.SameDir(top)(r) {
			rel, ok := project.Rel(top, r)
			if !ok {
				return Result{}, fmt.Errorf("the Elixir root %s is not below the Git root", r)
			}
			gateRoot = r
			command = mixSpecGate(Literal(posixQuote(rel)), Literal(posixQuote(rel+"/mix.lock")))
		}
	}
	gateCfg, err := readConfig(p, gateRoot)
	if err != nil {
		return Result{}, err
	}
	if command == "" {
		command, note = Literal(binarySpecGate(gateCfg.Ref)), binaryGateNote
	}
	g, err := gateCfg.globs()
	if err != nil {
		return Result{}, err
	}
	prefix := "."
	if gateRoot != top {
		prefix, _ = project.Rel(top, gateRoot) // checked above
	}
	found, err := anySpecTracked(ctx, top, g, prefix, specGateTimeout)
	if err != nil || !found {
		return Result{}, err
	}
	out, _, code, err := gitrun.Run(ctx, top, []string{"rev-parse", "--git-path", "hooks"}, specGateTimeout, false)
	if err != nil {
		return Result{}, err
	}
	dir := strings.TrimSpace(string(out))
	if code != 0 || dir == "" {
		return Result{}, fmt.Errorf("git rev-parse --git-path hooks failed (exit %d)", code)
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(top, filepath.FromSlash(dir))
	}
	// husky 9 points core.hooksPath at its generated, git-ignored <dir>/_, whose hooks run the
	// project's own <dir>/<hook> through the script h
	// (https://github.com/typicode/husky/blob/main/index.js).
	if filepath.Base(dir) == "_" && isRegular(filepath.Join(dir, "h")) {
		dir = filepath.Dir(dir)
	}
	hook := filepath.Join(dir, "pre-commit")
	data, err := fileio.Read(hook, HeaderBytes)
	switch {
	case fileio.IsNotExist(err, hook):
	case err != nil:
		return Result{}, err
	case commandPresent(string(data), []string{"spec-check", "--staged"}) ||
		commandPresent(string(data), []string{"buenzli.spec_check", "--staged"}):
		return Result{Root: top}, nil
	}
	return Result{Missing: true, Root: top, Vars: map[string]string{"command": command, "hook": Literal(sh.quote(hook)), "note": note}}, nil
}

func isRegular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// The two notes on the offered line, one per form: a project without Elixir reads nothing about Mix.
const (
	mixGateNote = "`.git/hooks` is shared by the main checkout and every linked worktree; the guard skips the gate in a checkout " +
		"whose `mix.lock` has no `buenzli_elixir` yet. A fresh linked worktree runs `mix deps.get` before its first commit: its lock " +
		"has the dependency, so the gate runs and needs it fetched. BUENZLI_BIN names the binary for the Mix form."
	binaryGateNote = "The line runs buenzli from PATH, else from `.tools/buenzli/buenzli` " +
		"(https://github.com/Che4ter/agent-buenzli#ci-and-machines-without-the-plugin). Without a binary the hook stops the commit " +
		"with one line naming the install command."
)

// releaseRef matches a ref that names a release (v0.6.0, 0.6.0-rc.1): the install script takes
// the version without the v.
var releaseRef = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)$`)

// binarySpecGate is the offered form of the spec gate outside Elixir (POSIX sh, one line): the
// buenzli on PATH, else the project-local .tools/buenzli/buenzli, else one stderr line naming the
// install command and exit 1. The version in that line is the release the project's buenzli.toml
// `ref` names (a leading v dropped); with no `ref`, or one that is not a release (a commit),
// it stays the placeholder <version> for the user to fill in.
func binarySpecGate(ref string) string {
	version := "<version>"
	if m := releaseRef.FindStringSubmatch(ref); m != nil {
		version = m[1]
	}
	return `b=$(command -v buenzli || echo .tools/buenzli/buenzli); [ -x "$b" ] || { echo "buenzli not found: run ` +
		`setup/install.sh --version ` + version + ` --dir .tools/buenzli (see https://github.com/Che4ter/agent-buenzli#ci-and-machines-without-the-plugin)" >&2; exit 1; }; ` +
		`"$b" spec-check --staged || exit 1`
}

// mixSpecGate is the offered Mix form of the spec gate: `.git/hooks` is shared by the main
// checkout and every linked worktree, and a checkout without the dependency yet (main during an
// adoption on a branch) has no Mix task, so the line runs the task only where grep finds the
// dependency's key "buenzli_elixir" in the Elixir root's mix.lock and otherwise skips with one
// stderr line. The lock, not mix.exs: an umbrella declares the dependency in an app's mix.exs but
// shares one lock at its root, an adoption commits the lock, and a comment cannot match. grep, not
// `mix help`: one Mix start costs about 2 s per commit. dir and lock are the quoted, brace-escaped
// Elixir root and its mix.lock, each one whole shell word; both "" is the Git root. The echo text
// holds no path.
func mixSpecGate(dir, lock string) string {
	if dir == "" {
		return "if grep -qs '\"buenzli_elixir\"' mix.lock; then mix buenzli.spec_check --staged || exit 1; " +
			"else echo 'spec gate skipped: buenzli_elixir is not in mix.lock in this checkout' >&2; fi"
	}
	return "if grep -qs '\"buenzli_elixir\"' " + lock + "; then (cd " + dir + " && mix buenzli.spec_check --staged) || exit 1; " +
		"else echo 'spec gate skipped: buenzli_elixir is not in the Elixir root mix.lock in this checkout' >&2; fi"
}

// anySpecTracked lists `git ls-files -z` (run at the toplevel through gitrun.Run: the
// linked-worktree GIT_DIR handling, literal pathspecs, the time bound and the kill of git on a timeout)
// and reports whether any path matches the spec globs. On a timeout the paths that arrived are
// still scanned: a match answers true, otherwise the timeout is the error. A ctx cancelled by the
// caller takes the same branch.
func anySpecTracked(ctx context.Context, top string, g speccheck.Globs, prefix string, timeout time.Duration) (bool, error) {
	out, _, code, err := gitrun.Run(ctx, top, []string{"ls-files", "-z"}, timeout, true)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return false, err
	}
	if err == nil && code != 0 {
		return false, fmt.Errorf("git ls-files failed (exit %d)", code)
	}
	paths := strings.Split(string(out), "\x00")
	if err != nil {
		paths = paths[:len(paths)-1] // a timeout cut the output: the last path may be partial
	}
	for _, rel := range paths {
		if rel != "" && g.IsSpecAt(rel, prefix) {
			return true, nil // a match in what arrived is an answer even when git then timed out
		}
	}
	return false, err
}

// Literal makes a value of Result.Vars print as it is: {{ and }} in a var value stand for { and }, so
// a path holding a brace needs them doubled where the value is produced.
func Literal(s string) string {
	return strings.NewReplacer("{", "{{", "}", "}}").Replace(s)
}

// maxNames is the longest text Names returns (unit: characters; unmeasured).
const maxNames = 4096

// Names is Literal for folders and names of the repository that an item shows: one line of
// characters that print.
func Names(s string) string { return Literal(notchecked.OneLine(s, maxNames)) }
