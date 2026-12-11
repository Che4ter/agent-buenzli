// Package pathrules is the path-matched rules hook for harnesses without native path rules
// (Codex; Claude Code loads `.claude/rules/` itself).
//
// Matched reads `<root>/.claude/rules/glob-table.json` (core/process/rule-delivery.md section 5)
// and returns the keys whose globs match an edited path, sorted bytewise by name: key order in
// the table is not part of the contract (OQ 37). The table is project data: a key that is not a
// plain `*.md` file name (no "/", "\", "..", leading "." or NUL) is skipped and logged, a missing,
// unreadable or malformed table is no match (logged once per call). The table and every rule are
// read only as regular files of at most MaxRuleBytes bytes (a FIFO or device never blocks the
// hook). An edited path is matched relative to the root as given and as resolved, with the
// edit's folder taken as given and as resolved (a root reached through a symlink).
//
// Handle (post_edit) sends the matched rule files whole, in that order, up to
// options["budget_chars"] (default 24,000 characters: Unicode code points; rule INPUT-03); from the first rule that does not fit on, the rest are named
// ("Read
// .claude/rules/<name> before the next edit."). A rule is read only inside `.claude/rules/` (a
// symlink that leaves the folder is skipped and logged) and is sent once per (root, session) and
// content hash; the state lives in <data_dir>/path-rules/<sha256>.json (folder 0700, file 0600,
// written by an atomic replace, so two hooks of one session at once may both send a rule but
// never corrupt the state; on Windows the modes carry no permissions and the private promise is the user's
// profile folder, as in instlog). Without a data dir or a session id every match is sent every time.
// Never fails on project data or state.
package pathrules

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/globs"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

const (
	// Table is the glob table's file name inside .claude/rules.
	Table = "glob-table.json"
	// DefaultBudget is the default budget_chars (a count of Unicode code points).
	DefaultBudget = 24000
	// MaxRuleBytes is the largest rule or table that is read (a count of bytes).
	MaxRuleBytes = 1024 * 1024
)

func logEvent(ctx context.Context, record map[string]any) {
	hooklog.Event(ctx, record, "path_rules")
}

// valueError is a failure whose message is logged as is (kept byte-identical with 0.4.0 output; tests pin it); any other error
// is logged by its kind.
type valueError string

func (e valueError) Error() string { return string(e) }

func errorName(err error) string {
	var v valueError
	if errors.As(err, &v) {
		return v.Error()
	}
	return string(errkind.Of(err))
}

// relative is path relative to base as a "/"-separated string, by segments (no filesystem access,
// like Path.relative_to); "." when they are equal; false when path is not under base.
func relative(path, base string) (string, bool) {
	ps, bs := strings.Split(pycompat.Path(path), "/"), strings.Split(pycompat.Path(base), "/")
	if len(bs) > len(ps) {
		return "", false
	}
	for i := range bs {
		if ps[i] != bs[i] {
			return "", false
		}
	}
	if len(ps) == len(bs) {
		return ".", true
	}
	return strings.Join(ps[len(bs):], "/"), true
}

func rulesDir(root string) string { return filepath.Join(root, ".claude", "rules") }

func validKey(key string) bool {
	return strings.HasSuffix(key, ".md") && utf8.RuneCountInString(key) > 3 &&
		!strings.HasPrefix(key, ".") && !strings.Contains(key, "..") &&
		!strings.ContainsAny(key, "/\\\x00")
}

// readRegular is the bytes of path when it is a regular file of at most MaxRuleBytes. It is opened
// non-blocking and checked on the open descriptor, so a FIFO or device never blocks the hook.
func readRegular(path string) ([]byte, error) {
	data, err := fileio.Read(path, MaxRuleBytes)
	var big *fileio.TooLargeError
	switch {
	case errors.Is(err, fileio.ErrNotRegular):
		return nil, valueError("not a file")
	case errors.As(err, &big):
		return nil, valueError("too large")
	}
	return data, err
}

type entry struct {
	key      string
	patterns any
}

// readTable is the glob table's entries in file order (a repeated key keeps its first place and
// its last value, as a map keeps it); false, logged, when there is no usable table.
func readTable(ctx context.Context, root string) ([]entry, bool) {
	fail := func(err string) ([]entry, bool) {
		logEvent(ctx, map[string]any{"outcome": "no_table", "root": pycompat.Path(root), "error": err})
		return nil, false
	}
	data, err := readRegular(filepath.Join(rulesDir(root), Table))
	if err != nil {
		return fail(errorName(err))
	}
	if !utf8.Valid(data) {
		return fail("invalid utf-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return fail(err.Error())
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return fail("not an object")
	}
	var entries []entry
	index := map[string]int{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return fail(err.Error())
		}
		key, _ := keyTok.(string)
		var value any
		if err := dec.Decode(&value); err != nil {
			return fail(err.Error())
		}
		if i, seen := index[key]; seen {
			entries[i].patterns = value
		} else {
			index[key] = len(entries)
			entries = append(entries, entry{key, value})
		}
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return fail(err.Error())
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fail("extra data after the table")
	}
	return entries, true
}

// Matched is the keys of the glob table whose globs match any of relpaths, sorted bytewise.
func Matched(ctx context.Context, root string, relpaths []string) []string {
	entries, ok := readTable(ctx, root)
	if !ok {
		return []string{}
	}
	found, skipped := []string{}, []string{}
	for _, e := range entries {
		list, isList := e.patterns.([]any)
		if !validKey(e.key) || !isList {
			skipped = append(skipped, e.key)
			continue
		}
		if matchesAny(list, relpaths) {
			found = append(found, e.key)
		}
	}
	if len(skipped) > 0 {
		logEvent(ctx, map[string]any{"outcome": "skipped_keys", "root": pycompat.Path(root), "keys": skipped})
	}
	slices.Sort(found) // bytewise: Go compares strings by bytes
	return found
}

func matchesAny(patterns []any, relpaths []string) bool {
	_, _, ok := firstMatch(patterns, relpaths)
	return ok
}

// firstMatch is the first glob (in table order) and the path it matched.
func firstMatch(patterns []any, relpaths []string) (glob, path string, ok bool) {
	for _, p := range patterns {
		g, isString := p.(string)
		if !isString {
			continue
		}
		for _, path := range relpaths {
			if globs.Matches(g, path) {
				return g, path, true
			}
		}
	}
	return "", "", false
}

// explainMatches reports, per rule file that matched, the glob and the edited path (explain only).
func explainMatches(ctx context.Context, rep *explain.Report, root string, relpaths []string, names []string) {
	entries, ok := readTable(ctx, root)
	if !ok {
		return
	}
	for _, name := range names {
		for _, e := range entries {
			if list, isList := e.patterns.([]any); e.key == name && isList {
				if glob, path, hit := firstMatch(list, relpaths); hit {
					rep.Line(2, "match: %s (glob %s, path %s)", name, glob, path)
				}
			}
		}
	}
}

// readRule is the text of rules/<name> when it resolves to a regular file inside the rules folder.
func readRule(ctx context.Context, rules, name string) (string, bool) {
	text, err := func() (string, error) {
		folder, err := filepath.EvalSymlinks(rules)
		if err != nil {
			return "", err
		}
		target, err := filepath.EvalSymlinks(filepath.Join(rules, name))
		if err != nil {
			return "", err
		}
		if _, ok := relative(target, folder); !ok {
			return "", valueError("outside .claude/rules")
		}
		data, err := readRegular(target)
		if err != nil {
			return "", err
		}
		return pycompat.DecodeReplace(data), nil
	}()
	if err != nil {
		logEvent(ctx, map[string]any{"outcome": "unreadable_rule", "rule": name, "error": errorName(err)})
		return "", false
	}
	return text, true
}

// StateName is the state file name of a (root, session): the SHA-256 of the JSON array
// [root, session_id] as pycompat.JSONString writes each element (ASCII escapes, surrogates), joined with ", ".
// The bytes are kept byte-identical with 0.4.0 so the sent-rule state carries over, and tests pin them: do not
// replace this with json.Marshal.
func StateName(root, sessionID string) string {
	text := "[" + pycompat.JSONString(pycompat.Path(root)) + ", " + pycompat.JSONString(sessionID) + "]"
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:]) + ".json"
}

// State is the texts already sent in one (root, session): name -> sha256 of the text. The spec
// phase hook keeps its own through NewState.
type State struct {
	path, root, sessionID, hook string // path "" = no state kept; hook names the log line of a failed write
}

func newState(dataDir, root, sessionID string) *State {
	return NewState(dataDir, "path-rules", "path_rules", root, sessionID)
}

// NewState is the state file <dataDir>/<folder>/<StateName(root, sessionID)>; without a data dir or
// a session id no state is kept (Sent is empty, Add is a no-op). A failed write is logged under hook.
func NewState(dataDir, folder, hook, root, sessionID string) *State {
	s := &State{root: root, sessionID: sessionID, hook: hook}
	if dataDir != "" && sessionID != "" {
		s.path = filepath.Join(dataDir, folder, StateName(root, sessionID))
	}
	return s
}

// Sent is the name -> sha256 map of what was sent.
func (s *State) Sent() map[string]string { return s.sent() }

// Add records what was sent now (never fails: a write error is logged).
func (s *State) Add(ctx context.Context, added map[string]string) { s.add(ctx, added) }

func (s *State) sent() map[string]string {
	out := map[string]string{}
	if s.path == "" {
		return out
	}
	data, err := fileio.Read(s.path, MaxRuleBytes) // a sent mark is far smaller; over the cap it is unusable
	if err != nil {
		return out
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return out
	}
	sent, _ := doc["sent"].(map[string]any)
	for k, v := range sent {
		if str, ok := v.(string); ok {
			out[k] = str
		}
	}
	return out
}

func (s *State) add(ctx context.Context, added map[string]string) {
	if s.path == "" || len(added) == 0 {
		return
	}
	if err := s.write(added); err != nil {
		hooklog.Event(ctx, map[string]any{"outcome": "state_not_written", "error": string(errkind.Of(err))}, s.hook)
	}
}

func (s *State) write(added map[string]string) (err error) {
	folder := filepath.Dir(s.path)
	// create the parents with default modes: only the folder itself is private
	if err := os.MkdirAll(filepath.Dir(folder), 0o777); err != nil {
		return err
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		if info, statErr := os.Stat(folder); statErr != nil || !info.IsDir() {
			return err
		}
	}
	merged := s.sent()
	for k, v := range added {
		merged[k] = v
	}
	doc, err := json.Marshal(map[string]any{"root": pycompat.Path(s.root), "session_id": s.sessionID, "sent": merged})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(folder, ".tmp-*.part")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(doc); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return replace.File(tmp.Name(), s.path)
}

// relpaths is the edited paths relative to base, as given and as resolved.
func relpaths(ev model.Event, base string) []string {
	bases := []string{base}
	if resolved := project.Lenient(base); pycompat.Path(resolved) != pycompat.Path(base) {
		bases = append(bases, resolved)
	}
	found := []string{}
	for _, edit := range ev.Edits {
		// the folder resolved, never the file: a linked file keeps its own name
		paths := []string{edit.Path, filepath.Join(project.Lenient(filepath.Dir(edit.Path)), filepath.Base(edit.Path))}
		if rel, ok := firstRelative(paths, bases); ok {
			found = append(found, rel)
		}
	}
	return found
}

func firstRelative(paths, bases []string) (string, bool) {
	for _, p := range paths {
		for _, b := range bases {
			if rel, ok := relative(p, b); ok {
				return rel, true
			}
		}
	}
	return "", false
}

var integerText = regexp.MustCompile(`^-?[0-9]+$`)

// optionInt reads a budget option: only a JSON integer is accepted, not a bool, a string or a
// float (kept byte-identical with 0.4.0 acceptance; tests pin it).
func optionInt(v any) (int, bool) {
	switch n := v.(type) {
	case json.Number:
		if !integerText.MatchString(n.String()) {
			return 0, false
		}
		i, err := strconv.ParseInt(n.String(), 10, 64)
		if err != nil { // beyond int64: the JSON integer is unbounded
			if strings.HasPrefix(n.String(), "-") {
				return math.MinInt64, true
			}
			return math.MaxInt64, true
		}
		return int(i), true
	case int:
		return n, true
	case int64:
		return int(n), true
	}
	return 0, false
}

// budget is options["budget_chars"], DefaultBudget when it is missing or not a non-negative integer.
func budget(options map[string]any) int {
	if i, ok := optionInt(options["budget_chars"]); ok && i >= 0 {
		return i
	}
	return DefaultBudget
}

// room is what is left of the budgets while rules are added; the one place they are counted: the
// budget_chars option in Unicode code points and, when the harness has a cap, Room in the
// harness's unit (env.Budget.Unit). Both count the blocks plus the 2-character separator between them.
type room struct {
	budget, used int
	blocks       int
	harness      model.Budget // Max 0 = no harness cap
	harnessRoom  int
	harnessUsed  int
}

// cost is the cost of adding block: its code points and its harness units, each with the separator.
func (r *room) cost(block string) (chars, units int) {
	chars, units = utf8.RuneCountInString(block), r.harness.Len(block)
	if r.blocks > 0 {
		chars, units = chars+2, units+2
	}
	return chars, units
}

// take reserves the block when it fits both budgets and reports it.
func (r *room) take(block string) bool {
	chars, units := r.cost(block)
	if r.used+chars > r.budget || (r.harness.Max > 0 && r.harnessUsed+units > r.harnessRoom) {
		return false
	}
	r.used += chars
	r.harnessUsed += units
	r.blocks++
	return true
}

func block(name, text string) string {
	return "Path-scoped rule (.claude/rules/" + name + ") for a file you edited, binding:\n" + strings.TrimRight(text, "\n")
}

// Handle is the post_edit hook: the rule files whose globs match an edited path (options
// {"budget_chars": N}).
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PostEdit || len(ev.Edits) == 0 {
		return model.Decision{}, nil
	}
	base := ev.Root
	if base == "" {
		base = ev.Start
	}
	rep := env.Explain
	rels := relpaths(ev, base)
	for _, rel := range rels {
		rep.Line(2, "edited path: %s", rel)
	}
	if len(rels) == 0 {
		rep.Line(2, "decision: nothing (no edited path is inside %s)", base)
		return model.Decision{}, nil
	}
	names := Matched(ctx, base, rels)
	if len(names) == 0 {
		if rep.Enabled() {
			if _, ok := readTable(ctx, base); !ok {
				rep.Line(2, "rule table: none usable at %s", filepath.Join(rulesDir(base), Table))
			} else {
				rep.Line(2, "rule table: %s", filepath.Join(rulesDir(base), Table))
			}
		}
		rep.Line(2, "decision: nothing (no rule file matches)")
		return model.Decision{}, nil
	}
	if rep.Enabled() {
		explainMatches(ctx, rep, base, rels, names)
	}
	st := newState(env.DataDir, base, ev.SessionID)
	budgetLeft := &room{budget: budget(env.Options), harness: env.Budget, harnessRoom: env.Room}
	sel := selectRules(ctx, rep, base, names, st.sent(), budgetLeft)
	sel.fitRestLines(env.Budget, budgetLeft)
	if rep.Enabled() {
		sel.explain(rep, env.Budget)
		return model.Decision{}, nil
	}
	st.add(ctx, sel.added)
	blocks := sel.blocks
	if len(sel.rest) > 0 {
		blocks = append(blocks, restLines(sel.rest))
	}
	if len(blocks) > 0 {
		sentNames := make([]string, 0, len(sel.added))
		for name := range sel.added {
			sentNames = append(sentNames, name)
		}
		slices.Sort(sentNames)
		logEvent(ctx, map[string]any{"outcome": "sent", "root": pycompat.Path(base), "sent": sentNames, "named": sel.rest})
	}
	return model.Decision{Context: blocks}, nil
}

// selection is the outcome of one edit's rule choice: the blocks that go out (in order), the
// names that only get a line, and the state entries of the sent ones.
type selection struct {
	blocks     []string
	rest       []string
	added      map[string]string // name -> digest of the sent rules
	sentOrder  []string
	sentBlocks map[string]string
}

// selectRules takes the matched rules in order: one already sent this session (same digest) is
// left out; the others go out as blocks while they fit budgetLeft, and from the first that does
// not fit on, each is only named.
func selectRules(ctx context.Context, rep *explain.Report, base string, names []string, already map[string]string, budgetLeft *room) selection {
	sel := selection{blocks: []string{}, rest: []string{}, added: map[string]string{}, sentOrder: []string{}, sentBlocks: map[string]string{}}
	for _, name := range names {
		text, ok := readRule(ctx, rulesDir(base), name)
		if !ok {
			continue
		}
		sum := sha256.Sum256([]byte(text))
		digest := hex.EncodeToString(sum[:])
		if already[name] == digest {
			rep.Line(2, "already sent this session: %s", name)
			continue
		}
		b := block(name, text)
		if len(sel.rest) > 0 || !budgetLeft.take(b) {
			sel.rest = append(sel.rest, name)
			continue
		}
		sel.blocks = append(sel.blocks, b)
		sel.sentOrder = append(sel.sentOrder, name)
		sel.sentBlocks[name] = b
		sel.added[name] = digest
	}
	return sel
}

// fitRestLines makes room for the lines naming the rest: they also count against the harness
// room, so while they would not fit, the last sent block moves to the rest (and is not recorded
// as sent).
func (sel *selection) fitRestLines(b model.Budget, budgetLeft *room) {
	for len(sel.rest) > 0 && len(sel.sentOrder) > 0 && b.Max > 0 &&
		budgetLeft.harnessUsed+b.Len(restLines(sel.rest))+2 > budgetLeft.harnessRoom {
		last := sel.sentOrder[len(sel.sentOrder)-1]
		sel.sentOrder = sel.sentOrder[:len(sel.sentOrder)-1]
		sel.blocks = sel.blocks[:len(sel.blocks)-1]
		budgetLeft.harnessUsed -= b.Len(sel.sentBlocks[last])
		if len(sel.sentOrder) > 0 {
			budgetLeft.harnessUsed -= 2 // the separator before it
		}
		delete(sel.added, last)
		sel.rest = append([]string{last}, sel.rest...)
	}
}

// explain reports what the selection would send.
func (sel *selection) explain(rep *explain.Report, b model.Budget) {
	for _, name := range sel.sentOrder {
		rep.Line(2, "decision: send %s (%d %s)", name, b.Len(sel.sentBlocks[name]), b.UnitName())
		rep.Output(b.Len(sel.sentBlocks[name]))
	}
	for _, name := range sel.rest {
		rep.Line(2, "decision: only name %s (\"Read .claude/rules/%s before the next edit.\"), it does not fit the budget", name, name)
	}
	if len(sel.rest) > 0 {
		rep.Output(b.Len(restLines(sel.rest)))
	}
	if len(sel.sentOrder) == 0 && len(sel.rest) == 0 {
		rep.Line(2, "decision: nothing (every matching rule was already sent)")
	}
}

// restLines names the rules that did not fit, one line each.
func restLines(rest []string) string {
	lines := make([]string, len(rest))
	for i, name := range rest {
		lines[i] = "Read .claude/rules/" + name + " before the next edit."
	}
	return strings.Join(lines, "\n")
}
