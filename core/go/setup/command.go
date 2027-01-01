package setup

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/yamlfile"
)

var envAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// wrappers are words that may stand before the command word without being it, as `key:` words and env
// assignments may.
var wrappers = map[string]bool{"exec": true, "sudo": true, "time": true, "env": true, "command": true,
	"then": true, "do": true, "if": true, "elif": true, "else": true, "!": true}

// notRunning are command words whose arguments are not run: a line that only prints or searches
// text holding the command does not have the command.
var notRunning = map[string]bool{"echo": true, "printf": true, "cat": true, "grep": true, "egrep": true,
	"fgrep": true, "rg": true, "sed": true, "awk": true, "head": true, "tail": true, "less": true, "man": true,
	"which": true, "type": true, "test": true, "[": true}

// commandPresent is the one matcher of "this script runs that command" (the CI items and the spec
// gate). A line whose first non-space character is # is skipped, every other line ends at a # that
// follows a blank outside quotes. What is left is cut into command segments at &&, ||, ; and |; in one
// segment the words (quotes, brackets, parentheses and commas trimmed) must hold tokens as whole words
// in order, so `--check` is not `--checksum` and `spec-check` is not `spec-checker`; other words may
// stand between them (flags). The segment's command word, the first word that is not a `key:`, an env
// assignment or one of wrappers, must not be one of notRunning (`echo spec-check`). Mix aliases put the
// command inside a list, so no stricter command-position rule is used.
func commandPresent(script string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	script = strings.NewReplacer("\\\r\n", " ", "\\\n", " ").Replace(script) // a continued line is one line
	for line := range strings.Lines(script) {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			continue
		}
		for _, seg := range splitSegments(CutComment(line)) {
			if segmentHas(seg, tokens) {
				return true
			}
		}
	}
	return false
}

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

// testAlias is Mix's task `test` with its flags as an item of a list.
var testAlias = regexp.MustCompile(`"test\s[^"]*",`)

func segmentHas(seg string, tokens []string) bool {
	var words []string
	alias := -1 // the word that is Mix's own task `test`, an item of a list, not the shell's command
	for _, raw := range strings.Fields(seg) {
		if w := strings.Trim(raw, "\"'()[]{},"); w != "" {
			if strings.HasSuffix(raw, `"test",`) || strings.HasSuffix(raw, `"test`) && testAlias.MatchString(seg) {
				alias = len(words)
			}
			words = append(words, w)
		}
	}
	i := 0
	for i < len(words) && (wrappers[words[i]] || envAssign.MatchString(words[i]) || strings.HasSuffix(words[i], ":")) {
		i++
	}
	if i < len(words) && i != alias && notRunning[filepath.Base(words[i])] {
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
func hasCommand(script, pattern string) bool { return commandPresent(script, strings.Fields(pattern)) }

// yamlHas reports whether a text in the YAML file data runs the command of pattern.
func yamlHas(data []byte, pattern string) (bool, error) {
	var file any
	if err := yamlfile.Decode(data, &file); err != nil {
		return false, err
	}
	return slices.ContainsFunc(scripts(file), func(script string) bool { return hasCommand(script, pattern) }), nil
}

// scripts returns the texts in value, a decoded config file, that may be a script: every one but the
// title of a step (`name`). A list of single words is also one command, written as its arguments.
func scripts(value any) []string {
	var out, words []string
	switch v := value.(type) {
	case string:
		return []string{v}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if key != "name" {
				out = append(out, scripts(v[key])...)
			}
		}
	case map[any]any: // YAML with a key that is no text
		for key, item := range v {
			if key != "name" {
				out = append(out, scripts(item)...)
			}
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && !strings.ContainsAny(s, " \t\n") {
				words = append(words, s)
			}
			out = append(out, scripts(item)...)
		}
		if len(words) == len(v) {
			out = append(out, strings.Join(words, " "))
		}
	}
	return out
}
