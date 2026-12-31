package pathrules

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/digest"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// MaxProjectFiles is how many .md files the walk of the project's own rule files looks at, the
// skipped ones included; the rest is not read (logged once).
const MaxProjectFiles = 256

// MaxProjectEntries is how many folder entries the walk of .claude/rules lists (a count of
// entries: files of any name, folders and links, the root's included); a folder that would pass
// it is not used and the walk ends there (logged once).
const MaxProjectEntries = 4096

// headBytes is how much of a file the walk reads (a count of bytes): a generated header and the
// `paths:` frontmatter must lie in it, and a file no longer than it is kept to be sent.
const headBytes = 64 * 1024

// ruleText is what the walk read of a file: its first headBytes, decoded, and whether that is the
// whole file.
type ruleText struct {
	text  string
	whole bool
}

// projectRule is a project-owned rule file whose `paths:` globs matched an edited path: its
// "/"-separated name under .claude/rules, its globs, and its text when the walk read it whole
// ("" otherwise: it is read again when it is sent).
type projectRule struct {
	name     string
	patterns []any
	text     string
}

// projectScan is what the walk of .claude/rules found: the matched project-owned files in walk
// order, the project-owned files among the table keys whose table globs matched, and the text of
// those keys the walk read whole.
type projectScan struct {
	matched     []projectRule
	handWritten map[string]bool
	texts       map[string]string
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
// folders are walked (a link or other entry that is not a .md file is logged, not followed), and
// at most MaxProjectEntries entries are listed; a file is checked as readRule checks it (inside
// the folder, regular, at most MaxRuleBytes) and only its first headBytes are read. A skipped
// file is logged by name, never
// by content, except a table key that cannot be read: the table's reader logs that one when it is
// sent. A missing folder is no match; a cancelled ctx ends the walk with what was found.
func scanProject(ctx context.Context, root string, keys map[string]bool, relpaths []string) projectScan {
	scan := projectScan{handWritten: map[string]bool{}, texts: map[string]string{}}
	dir := rulesDir(root)
	folder, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return scan
	}
	seen, listed := 0, 0
	var walk func(abs, rel string) bool
	walk = func(abs, rel string) bool {
		entries, more, err := fileio.ReadDirN(abs, MaxProjectEntries-listed)
		if err != nil {
			if rel != "" {
				skipProjectRule(ctx, root, rel, errorName(err))
			}
			return true
		}
		if more {
			logEvent(ctx, map[string]any{"outcome": "too_many_project_entries", "root": pycompat.Path(root), "max": MaxProjectEntries})
			return false
		}
		listed += len(entries)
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

// readableHeader reports whether the generated text has the header version this binary reads
// (core/process/rule-delivery.md section 5: an unknown one is refused).
func readableHeader(text string) bool {
	_, version := mdscan.GeneratedHeader(text)
	return strings.TrimLeft(version, "0") == "1"
}

// everyPath are the globs of a rule file that neither its `paths:` nor the glob table scopes: it holds
// for every file.
var everyPath = []any{"**"}

// add reads one candidate file and records it when it is project-owned, or when it is a generated
// file without `paths:` (the glob table does not list those).
func (scan *projectScan) add(ctx context.Context, root, folder, name string, keys map[string]bool, relpaths []string) {
	matchedKey, isKey := keys[name]
	rule, err := readInside(folder, filepath.Join(rulesDir(root), filepath.FromSlash(name)))
	if err != nil {
		if !isKey {
			skipProjectRule(ctx, root, name, errorName(err))
		}
		return
	}
	isGenerated := generated(rule.text)
	if isGenerated && (isKey || !readableHeader(rule.text)) {
		return
	}
	text := ""
	if rule.whole {
		text = rule.text
	}
	if matchedKey {
		scan.handWritten[name] = true
		if rule.whole {
			scan.texts[name] = text
		}
	}
	patterns, reason := frontmatterPaths(rule)
	if reason != "" {
		if !isGenerated {
			skipProjectRule(ctx, root, name, reason)
		}
		return
	}
	switch {
	case len(patterns) == 0 && !isKey && !digest.IsName(name): // the table scopes a file it lists
		patterns = everyPath
	case isGenerated: // scoped, and the table does not list it: a file its generator no longer writes
		return
	}
	if _, _, ok := firstMatch(patterns, relpaths); ok {
		scan.matched = append(scan.matched, projectRule{name: name, patterns: patterns, text: text})
	}
}

// readInside is the first headBytes of path, decoded with replacement, when it resolves to a
// regular file inside folder (a resolved path); the file is opened once. A generated file is
// returned as that head whatever its size (generated reports it); any other file over
// MaxRuleBytes is an error. whole is decided by the bytes read, never by the size, so a file that
// grows meanwhile is never taken whole when it was cut.
func readInside(folder, path string) (ruleText, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ruleText{}, err
	}
	if !project.Inside(folder, target) {
		return ruleText{}, valueError("outside .claude/rules")
	}
	f, err := fileio.Open(target)
	if errors.Is(err, fileio.ErrNotRegular) {
		return ruleText{}, valueError("not a file")
	} else if err != nil {
		return ruleText{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ruleText{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, headBytes+1))
	if err != nil {
		return ruleText{}, err
	}
	rule := ruleText{text: pycompat.DecodeReplace(data[:min(len(data), headBytes)]), whole: len(data) <= headBytes}
	if generated(rule.text) {
		return rule, nil
	}
	if info.Size() > MaxRuleBytes {
		return ruleText{}, valueError("too large")
	}
	return rule, nil
}

// frontmatterPaths is the `paths:` globs of a rule file's frontmatter as Claude Code reads them
// (https://code.claude.com/docs/en/memory, "Rule frontmatter reference"): a YAML list, block
// (`- glob`) or flow (`[a, b]`), or one string that is a comma-separated list; items quoted
// (double or single) or bare. No frontmatter, no `paths:` key, or an empty or null value is no
// globs and no reason. Anything else (a map, a number, a block scalar, a repeated key, an opener
// without a closer before a `paths:` line) is a reason to skip the file, never its content. Only
// the head is read: when it is not the whole file its last line is dropped (it may be cut, and a
// cut "----" would read as the closer), and a frontmatter that does not end in it is skipped
// too: the rest may scope the file.
func frontmatterPaths(rule ruleText) ([]any, string) {
	text := rule.text
	if !rule.whole {
		text = text[:strings.LastIndexByte(text, '\n')+1]
	}
	lines, _, ok := mdscan.FrontMatter(text)
	if !ok {
		all := strings.Split(text, "\n")
		switch {
		case !mdscan.IsDelimiter(all[0]) || rule.whole && !hasPathsLine(all[1:]):
			return nil, ""
		case !rule.whole:
			return nil, "frontmatter over 64 KiB"
		}
		return nil, "unparsable frontmatter"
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
			s, ok := scalar(stripComment(strings.TrimSpace(item), false))
			if !ok {
				return nil, "unusable paths value"
			}
			items = append(items, s)
		}
	case isFlow(value):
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
// dropped; a flow list may open on the next line and goes on until its closing bracket) and the lines under
// it up to the next top-level key (blank and comment lines dropped).
func pathsEntry(lines []string) (value string, block []string, found bool, reason string) {
	inPaths := false
	var flow []string // the parts of a flow list so far
	open := 0         // its brackets that are not closed yet
	add := func(part string) {
		part = stripComment(part, true)
		flow, open = append(flow, part), open+flowDepth(part)
	}
	for _, raw := range lines {
		l := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(l)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inPaths && (open > 0 || l[0] != '[' && isFlow(trimmed) && value == "" && len(flow)+len(block) == 0) {
			add(trimmed)
			continue
		}
		if l[0] != ' ' && l[0] != '\t' && l[0] != '-' { // a top-level key
			key, rest, hasColon := strings.Cut(l, ":")
			inPaths = hasColon && strings.TrimRight(key, " \t") == "paths" && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
			if inPaths {
				if found {
					return "", nil, true, "repeated paths key"
				}
				found = true
				if rest = strings.TrimSpace(rest); isFlow(rest) {
					add(rest)
				} else {
					value = stripComment(rest, false)
				}
			}
			continue
		}
		if inPaths {
			block = append(block, l)
		}
	}
	if open > 0 {
		return "", nil, true, "unusable paths value"
	}
	if len(flow) > 0 {
		value = strings.Join(flow, " ")
	}
	return value, block, found, ""
}

// flowDepth is how many brackets s, part of a flow list, opens and does not close, outside quoted
// scalars.
func flowDepth(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
		default:
			i = quotedEnd(s, i, true)
		}
	}
	return depth
}

func isNull(v string) bool { return v == "~" || v == "null" || v == "Null" || v == "NULL" }

// isFlow reports whether the inline value v opens a flow list.
func isFlow(v string) bool { return strings.HasPrefix(v, "[") }

// quotedEnd is the index of the last byte of the quoted scalar that opens at s[i], and i itself when
// none does. A quote opens a scalar only where one starts: at the start of s and, in a flow list,
// behind its bracket or a comma. Anywhere else it is a character of a bare scalar (`lib/it's/**`).
// An unclosed scalar ends with s.
func quotedEnd(s string, i int, flow bool) int {
	quote := s[i]
	if quote != '"' && quote != '\'' {
		return i
	}
	before := strings.TrimRight(s[:i], " \t")
	if before != "" && (!flow || !strings.HasSuffix(before, "[") && !strings.HasSuffix(before, ",")) {
		return i
	}
	for i++; i < len(s); i++ {
		switch {
		case quote == '"' && s[i] == '\\':
			i++
		case s[i] != quote:
		case quote == '\'' && i+1 < len(s) && s[i+1] == quote: // '' is a quote inside
			i++
		default:
			return i
		}
	}
	return len(s) - 1
}

// stripComment drops a YAML comment: a "#" at the start or after a blank, outside quoted scalars.
// flow says that s is part of a flow list.
func stripComment(s string, flow bool) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
		i = quotedEnd(s, i, flow)
	}
	return s
}

// splitOutside splits s at the commas outside brace groups (and outside quoted scalars when quoted:
// s is then the inside of a flow list).
func splitOutside(s string, quoted bool) []string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '{':
			depth++
		case c == '}' && depth > 0:
			depth--
		case c == ',' && depth == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		case quoted:
			i = quotedEnd(s, i, true)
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
