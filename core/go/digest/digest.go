// Package digest is rule digest selection and delivery: one selection for both harnesses.
//
// Select: $BUENZLI_DIGEST (that one file); else the nearest `.claude/rules` holding `digest.md` or a
// `*-digest.md` from the start folder up to its Git worktree root (the start folder only outside
// Git); else, only when that walk found no digest, the newest `<start>/.worktrees/*/.claude/rules`
// (or the older `<start>/.claude/worktrees/*/.claude/rules`) holding a digest (by the folder's own
// mtime, ties by path bytewise; hidden worktree folders are skipped). The digests of the chosen
// folder are sorted by name bytewise (OQ 37), the same in every locale; hidden files and dangling
// links are no digests.
//
// Two hooks deliver it (OQ 43), so two installed packages send one digest and one preamble:
//   - Handle (core): the project digests; with none readable, guidance when $BUENZLI_DIGEST names no
//     readable file, when the selection found digests that cannot be read (marker or not), or when
//     $BUENZLI_PROJECT_ROOT is set and no stack that bundles a digest is there (a dispatch.json
//     that declares stacks: the detector's answer, options["bundle_stacks"] against
//     HookEnv.Stacks; otherwise a marker, options["bundle_markers"], from the start up to the
//     root); else silent.
//   - HandleBundled (stack): with no project digest, no $BUENZLI_DIGEST and the stack present (a
//     dispatch.json that declares stacks runs the hook only then; otherwise the marker file
//     options["marker"] from the start up to the root), the stack's bundled digest (options["file"], relative to the hooks folder); when that
//     file is unreadable, the "did not load" guidance instead.
//
// Both log one delivery record through instlog. A digest is decoded as UTF-8 with every invalid
// subpart replaced by U+FFFD (rule INPUT-01: the replacement is not logged, as before; kept
// byte-identical with 0.4.0 output), and read with universal newlines.
package digest

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/instlog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/userdirs"
)

// The texts sent to the agent; kept byte-identical with 0.4.0 output, tests pin them.
const (
	preamble = "Read the project's CLAUDE.md or AGENTS.md and matching path-scoped rules before " +
		"editing. Project-specific rules take precedence over the upstream Bünzli guidance."
	notLoaded        = "Bünzli did not load a rule digest. "
	overrideGuidance = "Check that BUENZLI_DIGEST names a readable file, or unset it to use project " +
		"discovery."
)

var harnessNames = map[model.Harness]string{model.Claude: "Claude Code", model.Codex: "Codex"}

func worktreeGuidance(harness model.Harness) string {
	name, ok := harnessNames[harness]
	if !ok {
		name = string(harness)
	}
	return "Start " + name + " in the intended worktree " +
		"(BUENZLI_PROJECT_ROOT applies only outside any Git repository), or set " +
		"BUENZLI_DIGEST for the session."
}

// IsName reports whether a file of a rules folder is a digest by its name.
func IsName(name string) bool {
	return !strings.HasPrefix(name, ".") && (name == "digest.md" || strings.HasSuffix(name, "-digest.md"))
}

// logSkipped is the hook log line of a digest file or rules folder that cannot be read.
func logSkipped(ctx context.Context, path string, err error) {
	hooklog.Event(ctx, map[string]any{"event": "digest", "outcome": "skipped", "file": path, "error": string(errkind.Of(err))}, "digest")
}

// stat is os.Stat with the log line of a path that is there and cannot be looked at. One that is
// not there, or lies below a file, is no error.
func stat(ctx context.Context, path string) (os.FileInfo, bool) {
	info, err := os.Stat(path)
	if err == nil {
		return info, true
	}
	if !fileio.IsNotExist(err, path) && !fileio.IsNotDir(err, path) {
		logSkipped(ctx, path, err)
	}
	return nil, false
}

// digestsIn lists the digests of a rules folder, sorted by name bytewise. A folder that is there
// and cannot be listed has none, with one log line.
func digestsIn(ctx context.Context, rules string) []string {
	entries, err := os.ReadDir(rules)
	if err != nil {
		if !fileio.IsNotExist(err, rules) {
			logSkipped(ctx, rules, err)
		}
		return nil
	}
	var names []string
	for _, e := range entries {
		if !IsName(e.Name()) {
			continue
		}
		if info, ok := stat(ctx, filepath.Join(rules, e.Name())); ok && info.Mode().IsRegular() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names) // Go compares strings bytewise
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = filepath.Join(rules, n)
	}
	return out
}

// walk is start, then its parents up to root; start only outside Git (root "") or outside root.
// root is matched as the same folder (os.SameFile), whatever the spelling of start (a link, an 8.3
// short name, another letter case).
func walk(start, root string) []string {
	out := []string{start}
	if root == "" || !project.Inside(root, start) {
		return out
	}
	isRoot := project.SameDir(root)
	for cur := start; !isRoot(cur); {
		parent := filepath.Dir(cur)
		if parent == cur {
			return out
		}
		out = append(out, parent)
		cur = parent
	}
	return out
}

// worktreeRules are the rules folders the worktrees below start would have.
func worktreeRules(ctx context.Context, start string) []string {
	var found []string
	for _, base := range []string{filepath.Join(start, ".worktrees"), filepath.Join(start, ".claude", "worktrees")} {
		entries, err := os.ReadDir(base)
		if err != nil {
			if !fileio.IsNotExist(err, base) {
				logSkipped(ctx, base, err)
			}
			continue
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				found = append(found, filepath.Join(base, e.Name(), ".claude", "rules"))
			}
		}
	}
	return found
}

// newestFirst keeps the folders that exist, newest folder mtime first, ties by path bytewise.
func newestFirst(ctx context.Context, folders []string) []string {
	type stamped struct {
		mtime int64
		path  string
	}
	var list []stamped
	for _, f := range folders {
		if info, ok := stat(ctx, f); !ok || !info.IsDir() {
			continue
		}
		st, err := os.Lstat(f)
		if err != nil {
			continue
		}
		list = append(list, stamped{st.ModTime().UnixNano(), f})
	}
	slices.SortFunc(list, func(a, b stamped) int {
		if a.mtime != b.mtime {
			return cmp.Compare(b.mtime, a.mtime)
		}
		return cmp.Compare(a.path, b.path)
	})
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = s.path
	}
	return out
}

// Select is the digest files for start (root "" = no Git root).
func Select(ctx context.Context, start, root string) []string {
	if override := os.Getenv("BUENZLI_DIGEST"); override != "" {
		path := pycompat.Path(userdirs.Expand(override))
		if fileio.IsFile(path) {
			return []string{path}
		}
		return nil
	}
	for _, dir := range walk(start, root) {
		if files := digestsIn(ctx, filepath.Join(dir, ".claude", "rules")); len(files) > 0 {
			return files
		}
	}
	for _, rules := range newestFirst(ctx, worktreeRules(ctx, start)) {
		if files := digestsIn(ctx, rules); len(files) > 0 {
			return files
		}
	}
	return nil
}

// joinPath is Path(dir) / name: an absolute name replaces dir.
func joinPath(dir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}

func markerFound(start, root string, markers []string) bool {
	var names []string
	for _, m := range markers {
		if m != "" {
			names = append(names, m)
		}
	}
	for _, dir := range walk(start, root) {
		for _, m := range names {
			if fileio.IsFile(joinPath(dir, m)) {
				return true
			}
		}
	}
	return false
}

// Bundled is [file] when there is no $BUENZLI_DIGEST, Select finds nothing and marker exists from
// start up to root; else nil.
func Bundled(ctx context.Context, start, root, marker, file string) []string {
	if !noProjectDigest(ctx, start, root) {
		return nil
	}
	if markerFound(start, root, []string{marker}) {
		return []string{file}
	}
	return nil
}

// noProjectDigest: no $BUENZLI_DIGEST and Select finds no project digest, the condition for a
// stack's bundled digest.
func noProjectDigest(ctx context.Context, start, root string) bool {
	return os.Getenv("BUENZLI_DIGEST") == "" && len(Select(ctx, start, root)) == 0
}

// MaxDigestBytes caps one digest file (rule INPUT-03); a larger one is skipped with a log line. Only
// 10,000 characters of a digest are sent anyway.
const MaxDigestBytes = 1024 * 1024

type loadedDigest struct{ path, body string }

func load(ctx context.Context, paths []string) []loadedDigest {
	var out []loadedDigest
	for _, p := range paths {
		data, err := fileio.Read(p, MaxDigestBytes)
		if err != nil {
			logSkipped(ctx, p, err)
			continue
		}
		out = append(out, loadedDigest{p, pycompat.UniversalNewlines(pycompat.DecodeReplace(data))})
	}
	return out
}

func render(loaded []loadedDigest) string {
	if len(loaded) == 0 {
		return ""
	}
	parts := []string{preamble}
	for _, d := range loaded {
		parts = append(parts, "Project rule digest ("+d.path+"), binding:\n"+strings.TrimRight(d.body, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

func guidance(text string) model.Decision {
	return model.Decision{Context: []string{preamble + "\n\n" + notLoaded + text}}
}

func logDelivery(ctx context.Context, ev model.Event, outcome string, delivered []string) {
	record := map[string]any{"event": ev.Kind, "harness": ev.Harness}
	for k, v := range map[string]string{"session_id": ev.SessionID, "agent_id": ev.AgentID, "agent_type": ev.AgentType} {
		if v != "" {
			record[k] = v
		}
	}
	root := ev.Root
	if root == "" {
		root = ev.Start
	}
	if delivered == nil {
		delivered = []string{}
	}
	record["cwd"] = ev.Cwd
	record["project_root"] = root
	record["outcome"] = outcome
	record["delivered_digest_paths"] = delivered
	instlog.Append(ctx, record)
}

func paths(loaded []loadedDigest) []string {
	out := make([]string, len(loaded))
	for i, d := range loaded {
		out[i] = d.path
	}
	return out
}

// Handle is the core hook "digest" (options {"bundle_markers": [...]}).
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	selected := Select(ctx, ev.Start, ev.Root)
	loaded := load(ctx, selected)
	if len(loaded) > 0 {
		d := model.Decision{Context: []string{render(loaded)}}
		if env.Explain.Enabled() {
			for _, l := range loaded {
				env.Explain.Line(2, "project digest: %s", l.path)
			}
			explainDecision(env, "send the project digest", d)
			return model.Decision{}, nil
		}
		logDelivery(ctx, ev, "delivered", paths(loaded))
		return d, nil
	}
	d, why := noDigest(ev, env, selected)
	if env.Explain.Enabled() {
		env.Explain.Line(2, "project digest: none found")
		explainDecision(env, why, d)
		return model.Decision{}, nil
	}
	logDelivery(ctx, ev, "no_digest", nil)
	return d, nil
}

// noDigest is the decision when no project digest could be read: the guidance (and why), or nothing.
func noDigest(ev model.Event, env model.HookEnv, selected []string) (model.Decision, string) {
	if os.Getenv("BUENZLI_DIGEST") != "" {
		return guidance(overrideGuidance), "send guidance: BUENZLI_DIGEST names no readable file"
	}
	if len(selected) > 0 {
		// digests were found but none could be read: say so, marker or not (no bundle applies)
		return guidance(worktreeGuidance(ev.Harness)), "send guidance: the digests found cannot be read"
	}
	if os.Getenv("BUENZLI_PROJECT_ROOT") != "" && !bundleApplies(ev, env) {
		return guidance(worktreeGuidance(ev.Harness)), "send guidance: BUENZLI_PROJECT_ROOT is set and no stack with a bundled digest is present"
	}
	return model.Decision{}, "nothing"
}

// explainDecision reports a hook's decision line and the size of what it would send (explain only).
func explainDecision(env model.HookEnv, what string, d model.Decision) {
	size := 0
	for _, text := range append(append([]string{}, d.Block...), d.Context...) {
		size += env.Budget.Len(text)
	}
	if size > 0 {
		env.Explain.Line(2, "decision: %s (%d %s)", what, size, env.Budget.UnitName())
	} else {
		env.Explain.Line(2, "decision: %s", what)
	}
	env.Explain.Output(size)
}

// options are the entry options of the digest hooks: bundle_stacks and bundle_markers (core.digest;
// the string items of a list, other items dropped, no names when not a list), file and marker
// (digest_bundled; a JSON string, else "").
type options struct {
	bundleStacks, bundleMarkers []string
	file, marker                string
}

func readOptions(o model.Options) options {
	return options{bundleStacks: o.Strings("bundle_stacks", nil), bundleMarkers: o.Strings("bundle_markers", nil),
		file: o.String("file", ""), marker: o.String("marker", "")}
}

// bundleApplies: a stack with a bundled digest is there. With a stacks-declaring dispatch.json
// (env.Stacks not nil) that is the stack detector's answer (options["bundle_stacks"]); without one,
// the marker walk of options["bundle_markers"].
func bundleApplies(ev model.Event, env model.HookEnv) bool {
	opts := readOptions(env.Options)
	if env.Stacks != nil {
		for _, name := range opts.bundleStacks {
			if slices.Contains(env.Stacks, name) {
				return true
			}
		}
		return false
	}
	return markerFound(ev.Start, ev.Root, opts.bundleMarkers)
}

// HandleBundled is the stack hook "digest_bundled" (options {"file": "<hooks-relative path>",
// "marker": "<file name>"}).
func HandleBundled(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	opts := readOptions(env.Options)
	file, marker := opts.file, opts.marker
	if file == "" || marker == "" {
		env.Explain.Line(2, "decision: nothing (the entry names no file or marker)")
		return model.Decision{}, nil
	}
	var selected []string
	if env.Stacks != nil {
		// dispatch ran this hook because its stack is present: no second marker walk
		if noProjectDigest(ctx, ev.Start, ev.Root) {
			selected = []string{pycompat.Path(joinPath(env.PluginRoot, file))}
		}
	} else {
		selected = Bundled(ctx, ev.Start, ev.Root, marker, pycompat.Path(joinPath(env.PluginRoot, file)))
	}
	if len(selected) == 0 {
		if env.Explain.Enabled() {
			env.Explain.Line(2, "decision: skip, the project has its own digest or BUENZLI_DIGEST is set")
		}
		return model.Decision{}, nil
	}
	if loaded := load(ctx, selected); len(loaded) > 0 {
		d := model.Decision{Context: []string{render(loaded)}}
		if env.Explain.Enabled() {
			explainDecision(env, "send the bundled digest "+selected[0], d)
			return model.Decision{}, nil
		}
		logDelivery(ctx, ev, "bundled", selected)
		return d, nil
	}
	d := guidance(worktreeGuidance(ev.Harness))
	if env.Explain.Enabled() {
		explainDecision(env, "send guidance: the bundled digest "+selected[0]+" cannot be read", d)
		return model.Decision{}, nil
	}
	logDelivery(ctx, ev, "no_digest", nil)
	return d, nil
}
