// Package gitcmd finds `git commit` invocations in a shell command string. It is pure: it tokenizes
// the text and touches no file, process or environment.
//
// Recognised: `git` (optionally after NAME=value words and the shell words `if`, `then`, `elif`,
// `else`, `while`, `until`, `do`, `{`, `!` and `time`) as the first word of a command, separated by
// `&&`, `||`, `;`, `|`, `&` or a newline (`&` inside a redirection such as `2>&1` or `&>` separates
// nothing); redirections (`>out`, `2> err`, `<in`) anywhere among git's words; the global options
// `-C <dir>`, `-c <kv>`, `--git-dir`, `--work-tree`, `--namespace` (value joined by `=` or in the
// next word) and other `-x`/`--x` flags; then the subcommand `commit` exactly.
//
// Documented limits (the command is not found, never a false hit): text inside `sh -c '…'`, `$(…)`,
// backticks and `( … )`; wrappers such as `env`, `command` or `sudo`; a path to git (`/usr/bin/git`);
// shell aliases and functions; `git-commit`; heredoc bodies are read as commands.
package gitcmd

import (
	"path"
	"regexp"
)

// reserved are the shell words that may come before a command's first word.
var reserved = map[string]bool{"if": true, "then": true, "elif": true, "else": true, "while": true,
	"until": true, "do": true, "{": true, "!": true, "time": true}

// redirectPrefix matches a word that is a redirection: an optional file descriptor or `&`, then `<`
// or `>`; redirectOperator one with no target in the same word (`>`, `2>>`, `&>`).
var (
	redirectPrefix   = regexp.MustCompile(`^(?:[0-9]+|&)?[<>]`)
	redirectOperator = regexp.MustCompile(`^(?:[0-9]+|&)?(?:<|>|>>|<<|<>)$`)
)

// isRedirect reports whether w is a redirection word.
func isRedirect(w string) bool { return redirectPrefix.MatchString(w) }

// Invocation is one `git commit` found in a command.
type Invocation struct {
	// Dir is the folder of `git -C <dir>` (several -C joined as git does); "" is the call's cwd.
	Dir string
}

// Commits returns the `git commit` invocations of command, in order. It never fails: text it cannot
// read as a command yields no invocation.
func Commits(command string) []Invocation {
	var out []Invocation
	for _, seg := range split(command) {
		if inv, ok := commit(seg); ok {
			out = append(out, inv)
		}
	}
	return out
}

// split tokenizes command into one word list per simple command. Quotes (single, double) and
// backslash are resolved; an unterminated quote runs to the end; a `#` at the start of a word begins
// a comment to the end of the line.
func split(s string) [][]string {
	var (
		segs   [][]string
		words  []string
		cur    []byte
		inWord bool
	)
	endWord := func() {
		if inWord {
			words = append(words, string(cur))
		}
		cur, inWord = cur[:0], false
	}
	endSeg := func() {
		endWord()
		if len(words) > 0 {
			segs = append(segs, words)
		}
		words = nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			if i+1 >= len(s) {
				continue
			}
			i++
			if s[i] == '\n' { // line continuation
				continue
			}
			cur, inWord = append(cur, s[i]), true
		case c == '\'':
			inWord = true
			for i++; i < len(s) && s[i] != '\''; i++ {
				cur = append(cur, s[i])
			}
		case c == '"':
			inWord = true
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && isDQEscape(s[i+1]) {
					i++
				}
				cur = append(cur, s[i])
			}
		case c == ' ' || c == '\t' || c == '\r':
			endWord()
		case c == '&' && (i > 0 && (s[i-1] == '>' || s[i-1] == '<') || i+1 < len(s) && s[i+1] == '>'):
			cur, inWord = append(cur, c), true // a redirection: 2>&1, >&2, <&0, &>out
		case c == '\n' || c == ';' || c == '|' || c == '&':
			endSeg()
		case c == '#' && !inWord:
			for i < len(s) && s[i] != '\n' {
				i++
			}
			endSeg()
		default:
			cur, inWord = append(cur, c), true
		}
	}
	endSeg()
	return segs
}

func isDQEscape(c byte) bool { return c == '\\' || c == '"' || c == '$' || c == '`' }

// commit reports whether the words of one command are `git [options] commit …`.
func commit(words []string) (Invocation, bool) {
	i := 0
	for i < len(words) && (isAssign(words[i]) || reserved[words[i]]) {
		i++
	}
	if i >= len(words) || words[i] != "git" {
		return Invocation{}, false
	}
	var dir string
	for i++; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "-C":
			if i+1 >= len(words) {
				return Invocation{}, false
			}
			i++
			dir = join(dir, words[i])
		case w == "-c" || w == "--git-dir" || w == "--work-tree" || w == "--namespace":
			i++ // the value is the next word
		case isRedirect(w):
			if redirectOperator.MatchString(w) {
				i++ // the target is the next word: `2> err`
			}
		case len(w) > 1 && w[0] == '-':
			// --no-pager, --git-dir=x, -p, …: no value word.
		default:
			return Invocation{Dir: dir}, w == "commit"
		}
	}
	return Invocation{}, false
}

func join(dir, next string) string {
	if dir == "" || path.IsAbs(next) {
		return next
	}
	return path.Join(dir, next)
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
