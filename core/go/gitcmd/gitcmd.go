// Package gitcmd finds `git commit` invocations in a shell command string and the folder each runs
// in. It is pure: it reads the text and touches no file, process or environment.
//
// Recognised: `git` (optionally after NAME=value words and the shell words `if`, `then`, `elif`,
// `else`, `while`, `until`, `do`, `{`, `!`, `time` and `time -p`) as the first word of a command,
// separated by `&&`, `||`, `;`, `|`, `&` or a newline (`&` inside a redirection such as `2>&1` or
// `&>` separates nothing); redirections (`>out`, `2> err`, `<in`) anywhere; the global options
// `-C <dir>`, `-c <kv>`, `--namespace` (value joined by `=` or in the next word) and other `-x`/`--x`
// flags; then the subcommand `commit` exactly.
//
// The folder: a literal `cd <dir>` (also with `-L`, `-P` or `--`) holds for the commands after it
// across `&&`, `;` and newlines, to the end of the `if`, loop or `{ … }` it stands in; `-C <dir>` is
// taken relative to it. A cd is taken to run and to succeed: in `make && cd x; git commit` the folder
// is x, also when make fails and the commit runs in the cwd.
//
// Not followed, so that no commit is reported with a wrong folder. A commit is left out when it has
// `--git-dir`, `--work-tree` or a GIT_DIR= or GIT_WORK_TREE= word before it, or a `-C` that is not
// literal. That commit and everything after it are left out from:
//   - a cd with a variable, a substitution, a glob, braces, `~`, `-`, no folder or several;
//   - a cd in a pipeline, after `!`, `until` or `||`, or in a list that goes on with `||` or ends
//     with `&`;
//   - the end of the branch, loop or `{ … }` that held a cd;
//   - `pushd`, `popd`, and a cd through `command` or `builtin`;
//   - an assignment, `export`, `declare`, `typeset` or `readonly` of GIT_DIR or GIT_WORK_TREE;
//   - a `case` and a function definition;
//   - a `( … )` or `$( … )` with an unquoted word `case` in it, and a `)` without its `(`.
//
// Not looked into (a commit there is not found, a cd there moves nothing): text inside `sh -c '…'`,
// `$(…)`, backticks, `( … )` and heredoc bodies; wrappers such as `env`, `command` or `sudo`; a path
// to git (`/usr/bin/git`); shell aliases and functions; `git-commit`.
//
// Not seen (the folder can be wrong): a cd made by `eval`, a sourced file, a command name from a
// variable or substitution, an alias or a function defined elsewhere; CDPATH.
package gitcmd

import (
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Invocation is one `git commit` found in a command.
type Invocation struct {
	// Dir is the folder the commit runs in, from the `cd` before it and `git -C <dir>` (several
	// joined as the shell and git do), relative to the call's cwd or absolute; "" is the cwd.
	Dir string
}

// CommitDirs is the folder of each `git commit` that Commits finds in command, a relative one
// joined to cwd, each once, in order; a folder is left out when both are "".
func CommitDirs(command, cwd string) []string {
	var out []string
	for _, inv := range Commits(command) {
		dir := filepath.FromSlash(driveFolder(runtime.GOOS, inv.Dir))
		if filepath.IsAbs(dir) {
			dir = filepath.Clean(dir)
		} else {
			dir = filepath.Join(cwd, dir)
		}
		if dir != "" && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// drivePath is the form in which the shells of Git for Windows write a drive: /c/work.
var drivePath = regexp.MustCompile(`^/([A-Za-z])(/|$)`)

// driveFolder is dir in the form Windows programs know (C:/work) when goos is windows and dir is
// written as Git Bash writes it, else dir.
func driveFolder(goos, dir string) string {
	if goos != "windows" {
		return dir
	}
	return drivePath.ReplaceAllString(dir, "$1:/")
}

// Commits returns the `git commit` invocations of command whose folder is known, in order. It never
// fails: text it cannot read as a command yields no invocation.
func Commits(command string) []Invocation {
	if !strings.Contains(command, "commit") { // most commands: do not read them word by word
		return nil
	}
	var (
		out  []Invocation
		f    = folder{groups: []group{{}}}
		prev operator
	)
	for _, seg := range split(command) {
		inv, isCommit := f.run(seg, prev)
		if f.lost {
			return out
		}
		if isCommit {
			out = append(out, inv)
		}
		if f.next(seg.op); f.lost {
			return out
		}
		prev = seg.op
	}
	return out
}

// folder is the working folder while the commands of a line are read one by one.
type folder struct {
	dir    string  // relative to the call's cwd, or absolute; "" is the cwd
	lost   bool    // the folder or the repository of the following commands is not known
	groups []group // the open compound commands, innermost last; the first is the line itself
}

// group is one compound command (if, loop, brace group).
type group struct {
	moved     bool // holds a cd
	listMoved bool // its current list, up to `;`, a newline or `&`, holds a cd
}

// run reads one command, which follows prev, and reports whether it is a `git commit`.
func (f *folder) run(seg segment, prev operator) (Invocation, bool) {
	words := seg.words
	inverted, atGit := false, false // after `!` or `until`; an assignment names a repository
	i := 0
prefix:
	for ; i < len(words); i++ {
		switch w := words[i].text; w {
		case "if", "while", "for", "select", "{":
			f.groups = append(f.groups, group{})
		case "until":
			f.groups = append(f.groups, group{})
			inverted = true
		case "!":
			inverted = true
		case "then", "do":
		case "time":
			if i+1 < len(words) && words[i+1].text == "-p" {
				i++
			}
		case "else", "elif":
			f.lost = f.lost || f.groups[len(f.groups)-1].moved
		case "fi", "done", "}":
			f.closeGroup()
		default:
			if !isAssign(w) {
				break prefix
			}
			atGit = atGit || namesRepository(w)
		}
	}
	if i == len(words) {
		f.lost = f.lost || atGit // a bare assignment holds for the rest of the line
		return Invocation{}, false
	}
	name, args := words[i].text, words[i+1:]
	if words[i].parens && strings.HasSuffix(name, "()") || len(args) > 0 && args[0].parens && args[0].text == "()" {
		name = "function"
	}
	switch name {
	case "git":
		inv, ok := commit(args, f.dir)
		return inv, ok && !atGit
	case "cd":
		if inverted || prev == opPipe || prev == opOr || seg.op == opPipe {
			f.lost = true
			break
		}
		f.cd(args)
	case "command", "builtin":
		f.lost = f.lost || len(args) > 0 && (args[0].text == "cd" || args[0].text == "pushd" || args[0].text == "popd")
	case "pushd", "popd", "case", "function":
		f.lost = true
	case "export", "declare", "typeset", "readonly":
		for _, a := range args {
			f.lost = f.lost || namesRepository(a.text)
		}
	}
	return Invocation{}, false
}

// cd follows a cd with these arguments.
func (f *folder) cd(args []word) {
	for len(args) > 0 && (args[0].text == "-L" || args[0].text == "-P") {
		args = args[1:]
	}
	if len(args) > 0 && args[0].text == "--" {
		args = args[1:]
	}
	if len(args) != 1 || args[0].expands || args[0].text == "" || args[0].text[0] == '-' {
		f.lost = true
		return
	}
	f.dir = join(f.dir, args[0].text)
	g := &f.groups[len(f.groups)-1]
	g.moved, g.listMoved = true, true
}

// closeGroup ends the innermost compound command: whether its cd ran, and in which shell, is not
// known.
func (f *folder) closeGroup() {
	last := len(f.groups) - 1
	f.lost = f.lost || f.groups[last].moved
	if last > 0 {
		f.groups = f.groups[:last]
	}
}

// next passes the operator after a command: `||` goes on when a cd failed, `&` ran the list in a
// subshell.
func (f *folder) next(op operator) {
	g := &f.groups[len(f.groups)-1]
	switch op {
	case opOr, opBackground:
		f.lost = f.lost || g.listMoved
	case opEnd:
		g.listMoved = false
	}
}

// commit reports whether a git with these arguments, run in dir, is a `commit` whose repository is
// the one of its folder.
func commit(args []word, dir string) (Invocation, bool) {
	known := true
	for i := 0; i < len(args); i++ {
		w := args[i].text
		switch {
		case w == "-C":
			i++
			if i == len(args) {
				return Invocation{}, false
			}
			known = known && !args[i].expands
			dir = join(dir, args[i].text)
		case w == "--git-dir" || w == "--work-tree":
			known = false
			i++ // the value is the next word
		case w == "-c" || w == "--namespace":
			i++
		case strings.HasPrefix(w, "--git-dir=") || strings.HasPrefix(w, "--work-tree="):
			known = false
		case len(w) > 1 && w[0] == '-':
			// --no-pager, -p, --namespace=x, …: no value word.
		default:
			return Invocation{Dir: dir}, known && w == "commit"
		}
	}
	return Invocation{}, false
}

// join is the folder next names from dir.
func join(dir, next string) string {
	if dir == "" || path.IsAbs(next) || filepath.IsAbs(next) {
		return next
	}
	return path.Join(dir, next)
}

// namesRepository reports whether w is, or assigns, a variable that tells git which repository or
// work tree to use.
func namesRepository(w string) bool {
	name, _, _ := strings.Cut(w, "=")
	return name == "GIT_DIR" || name == "GIT_WORK_TREE"
}

// isAssign reports whether w is a NAME=value word.
func isAssign(w string) bool {
	for i := 0; i < len(w); i++ {
		c := w[i]
		switch {
		case c == '=':
			return i > 0
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return false
}
