package pathrules

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// MaxProjectFiles is how many .md files the walk of the project's own rule files looks at, the
// skipped ones included; the rest is not read (logged once).
const MaxProjectFiles = 256

// headBytes is how much of a file is read first to find a generated header: a generated file is
// never read whole by the walk.
const headBytes = 64 * 1024

// projectRule is a project-owned rule file whose `paths:` globs matched an edited path: its
// "/"-separated name under .claude/rules and its globs. Its text is not kept: the files that are
// sent are read again then, so the walk holds one file at a time.
type projectRule struct {
	name     string
	patterns []any
}

// projectScan is what the walk of .claude/rules found: the matched project-owned files in walk
// order, and the project-owned files among the table keys whose table globs matched.
type projectScan struct {
	matched     []projectRule
	handWritten map[string]bool
}

func skipProjectRule(ctx context.Context, root, name, reason string) {
	logEvent(ctx, map[string]any{"outcome": "skipped_project_rule", "root": pycompat.Path(root), "rule": name, "error": reason})
}

// badSegment is why a name segment is not read ("" when it is fine): a leading ".", "..", a
// backslash or NUL.
func badSegment(segment string) string {
	switch {
	case strings.HasPrefix(segment, "."):
		return "dot segment"
	case strings.ContainsAny(segment, "\\\x00"):
		return "invalid name"
	}
	return ""
}

// generated reports whether text carries a generator's header (any version, or an older
// generator's unversioned one) at byte 0 or right after its frontmatter: such a file is matched
// only through the glob table.
func generated(text string) bool {
	line, _ := mdscan.GeneratedHeader(text)
	return line != "" || mdscan.OlderGeneratorHeader(text)
}

// scanProject walks root/.claude/rules, subfolders included, for the project-owned rule files
// (regular `*.md` files without a generated header) and keeps those whose `paths:` globs match one
// of relpaths. keys are the valid table keys, true for those whose table globs matched. Only plain
// folders are walked (a link or other entry that is not a .md file is logged, not followed); a
// file is read as readRule reads it (inside the folder, regular, at most MaxRuleBytes), its first
// headBytes first, so a generated file is not read whole. A skipped file is logged by name, never
// by content, except a table key that cannot be read: the table's reader logs that one when it is
// sent. A missing folder is no match; a cancelled ctx ends the walk with what was found.
func scanProject(ctx context.Context, root string, keys map[string]bool, relpaths []string) projectScan {
	scan := projectScan{handWritten: map[string]bool{}}
	dir := rulesDir(root)
	folder, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return scan
	}
	seen := 0
	var walk func(abs, rel string) bool
	walk = func(abs, rel string) bool {
		entries, err := os.ReadDir(abs)
		if err != nil {
			if rel != "" {
				skipProjectRule(ctx, root, rel, errorName(err))
			}
			return true
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return false
			}
			name := e.Name()
			relName := name
			if rel != "" {
				relName = rel + "/" + name
			}
			isDir := e.Type() == fs.ModeDir // a link or a junction is never walked
			if !isDir && !strings.HasSuffix(name, ".md") {
				if e.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
					skipProjectRule(ctx, root, relName, "link not walked")
				}
				continue
			}
			if !isDir {
				if seen++; seen > MaxProjectFiles {
					logEvent(ctx, map[string]any{"outcome": "too_many_project_rules", "root": pycompat.Path(root), "max": MaxProjectFiles})
					return false
				}
			}
			if reason := badSegment(name); reason != "" {
				skipProjectRule(ctx, root, relName, reason)
				continue
			}
			if isDir {
				if !walk(filepath.Join(abs, name), relName) {
					return false
				}
				continue
			}
			scan.add(ctx, root, folder, relName, keys, relpaths)
		}
		return true
	}
	walk(dir, "")
	return scan
}

// add reads one candidate file and records it when it is project-owned.
func (scan *projectScan) add(ctx context.Context, root, folder, name string, keys map[string]bool, relpaths []string) {
	matchedKey, isKey := keys[name]
	text, err := readInside(folder, filepath.Join(rulesDir(root), filepath.FromSlash(name)))
	if err != nil {
		if !isKey {
			skipProjectRule(ctx, root, name, errorName(err))
		}
		return
	}
	if generated(text) {
		return
	}
	if matchedKey {
		scan.handWritten[name] = true
	}
	patterns, reason := frontmatterPaths(text)
	if reason != "" {
		skipProjectRule(ctx, root, name, reason)
		return
	}
	if _, _, ok := firstMatch(patterns, relpaths); ok {
		scan.matched = append(scan.matched, projectRule{name: name, patterns: patterns})
	}
}

// readInside is the text of path when it resolves to a regular file inside folder (a resolved
// path) of at most MaxRuleBytes, decoded with replacement. Its first headBytes are read first: a
// generated file is returned as that head only (generated reports it), never read whole.
func readInside(folder, path string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if _, ok := relative(target, folder); !ok {
		return "", valueError("outside .claude/rules")
	}
	head, err := fileio.Head(target, headBytes)
	if errors.Is(err, fileio.ErrNotRegular) {
		return "", valueError("not a file")
	} else if err != nil {
		return "", err
	}
	if text := pycompat.DecodeReplace(head); generated(text) {
		return text, nil
	}
	data, err := readRegular(target)
	if err != nil {
		return "", err
	}
	return pycompat.DecodeReplace(data), nil
}

// frontmatterPaths is the `paths:` globs of a rule file's frontmatter as Claude Code reads them
// (https://code.claude.com/docs/en/memory, "Rule frontmatter reference"): a YAML list, block
// (`- glob`) or flow (`[a, b]`), or one string that is a comma-separated list; items quoted
// (double or single) or bare. No frontmatter, no `paths:` key, or an empty or null value is no
// globs and no reason. Anything else (a map, a number, a block scalar, a repeated key, an opener
// without a closer before a `paths:` line) is a reason to skip the file, never its content.
func frontmatterPaths(text string) ([]any, string) {
	lines, _, ok := mdscan.FrontMatter(text)
	if !ok {
		all := strings.Split(text, "\n")
		if mdscan.IsDelimiter(all[0]) && hasPathsLine(all[1:]) {
			return nil, "unparsable frontmatter"
		}
		return nil, ""
	}
	value, block, found, reason := pathsEntry(lines)
	if reason != "" || !found {
		return nil, reason
	}
	var items []string
	switch {
	case value != "" && len(block) > 0:
		return nil, "unusable paths value"
	case value == "" || isNull(value):
		for _, l := range block {
			item, isItem := strings.CutPrefix(strings.TrimSpace(l), "-")
			if !isItem || (item != "" && item[0] != ' ' && item[0] != '\t') {
				return nil, "unusable paths value"
			}
			s, ok := scalar(stripComment(strings.TrimSpace(item)))
			if !ok {
				return nil, "unusable paths value"
			}
			items = append(items, s)
		}
	case value[0] == '[':
		if value[len(value)-1] != ']' {
			return nil, "unusable paths value"
		}
		for _, part := range splitOutside(value[1:len(value)-1], true) {
			if part = strings.TrimSpace(part); part == "" {
				continue
			}
			s, ok := scalar(part)
			if !ok {
				return nil, "unusable paths value"
			}
			items = append(items, s)
		}
	default:
		s, ok := scalar(value)
		if !ok {
			return nil, "unusable paths value"
		}
		for _, part := range splitOutside(s, false) {
			if part = strings.TrimSpace(part); part != "" {
				items = append(items, part)
			}
		}
	}
	patterns := make([]any, len(items))
	for i, s := range items {
		patterns[i] = s
	}
	return patterns, ""
}

// hasPathsLine reports whether a top-level `paths:` key line is among lines.
func hasPathsLine(lines []string) bool {
	for _, l := range lines {
		if key, _, ok := strings.Cut(strings.TrimRight(l, "\r"), ":"); ok && strings.TrimRight(key, " \t") == "paths" {
			return true
		}
	}
	return false
}

// pathsEntry finds the top-level `paths:` key of the frontmatter lines: its inline value (comment
// dropped) and the lines under it up to the next top-level key (blank and comment lines dropped).
func pathsEntry(lines []string) (value string, block []string, found bool, reason string) {
	inPaths := false
	for _, raw := range lines {
		l := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(l)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if l[0] != ' ' && l[0] != '\t' && l[0] != '-' { // a top-level key
			key, rest, hasColon := strings.Cut(l, ":")
			inPaths = hasColon && strings.TrimRight(key, " \t") == "paths" && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
			if inPaths {
				if found {
					return "", nil, true, "repeated paths key"
				}
				found, value = true, stripComment(strings.TrimSpace(rest))
			}
			continue
		}
		if inPaths {
			block = append(block, l)
		}
	}
	return value, block, found, ""
}

func isNull(v string) bool { return v == "~" || v == "null" || v == "Null" || v == "NULL" }

// stripComment drops a YAML comment: a "#" at the start or after a blank, outside quotes.
func stripComment(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// splitOutside splits s at the commas outside brace groups (and outside quotes when quoted).
func splitOutside(s string, quoted bool) []string {
	var parts []string
	var quote byte
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case quoted && (c == '"' || c == '\''):
			quote = c
		case c == '{':
			depth++
		case c == '}' && depth > 0:
			depth--
		case c == ',' && depth == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// scalar is the string of one YAML scalar: double-quoted (JSON escapes), single-quoted (” is a
// quote) or plain; false for anything that is no string (a collection, an anchor, a tag, a block
// scalar, a number, a bool, null, an unclosed quote).
func scalar(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	switch s[0] {
	case '"':
		var out string
		if len(s) < 2 || s[len(s)-1] != '"' || json.Unmarshal([]byte(s), &out) != nil {
			return "", false
		}
		return out, true
	case '\'':
		if len(s) < 2 || s[len(s)-1] != '\'' {
			return "", false
		}
		inner := s[1 : len(s)-1]
		if strings.Contains(strings.ReplaceAll(inner, "''", ""), "'") {
			return "", false
		}
		return strings.ReplaceAll(inner, "''", "'"), true
	case '[', ']', '{', '}', '&', '*', '!', '|', '>', '%', '@', '`', '-':
		if s[0] != '-' || s == "-" || s[1] == ' ' {
			return "", false
		}
	}
	if strings.Contains(s, ": ") || strings.HasSuffix(s, ":") || isNull(s) {
		return "", false
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return "", false
	}
	switch strings.ToLower(s) {
	case "true", "false", ".inf", "-.inf", ".nan":
		return "", false
	}
	return s, true
}
