// The post_edit hook of the spec phase: `core.spec_phase`.
//
// Handle runs the spec checker (SPEC-01, SPEC-02) on an edited file that matches the spec globs and
// the plan checker (SPEC-08) on one that matches the plan globs (the [spec] table of buenzli.toml,
// else the defaults), and answers the findings, then the notes, as context. It only reads and never
// blocks: an unreadable file is skipped with one log line (INPUT-01), an invalid [spec] table logs
// one line and the default globs apply. Where the project has no generated
// `.claude/rules/core-spec.md`, the bundled rules (options {"file": "<hooks-relative file>"}) are
// added to the first matching edit of a session; the state file is the one of core/go/pathrules
// (<data dir>/spec-phase/, keyed by root and session; no data dir or no session id: every time).
// A clean spec with no notes in a project that has the generated copy produces nothing.
package speccheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pathrules"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// BundledRules is the state key of the bundled rule file.
const bundledRules = "core-spec.md"

// handleTimeout bounds one Handle call (unit: time.Duration; a var so tests set it short).
var handleTimeout = 8 * time.Second

// Handle is the post_edit hook `core.spec_phase`.
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) model.Decision {
	if ev.Kind != "post_edit" || len(ev.Edits) == 0 {
		return model.Decision{}
	}
	root := firstNonEmpty(ev.Root, ev.Start, ev.Cwd)
	if root == "" {
		return model.Decision{}
	}
	ctx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()
	rep := env.Explain
	g, err := LoadGlobs(root)
	if err != nil {
		LogSkipped("buenzli.toml", err)
		rep.Line(2, "buenzli.toml: [spec] unusable (%v), default globs", err)
		g = DefaultGlobs()
	}
	type target struct {
		rel  string
		plan bool
		dir  string
	}
	var targets []target
	seen := map[string]bool{}
	for _, e := range ev.Edits {
		rel, ok := relUnder(root, e.Path)
		if !ok || seen[rel] {
			continue
		}
		seen[rel] = true
		switch {
		case g.IsSpec(rel):
			targets = append(targets, target{rel, false, filepath.Dir(e.Path)})
		case g.IsPlan(rel):
			targets = append(targets, target{rel, true, filepath.Dir(e.Path)})
		}
	}
	rep.Line(2, "spec globs: %s; plan globs: %s", strings.Join(g.Specs, ", "), strings.Join(g.Plans, ", "))
	if len(targets) == 0 {
		rep.Line(2, "decision: nothing (no edited file is a spec or a plan)")
		return model.Decision{}
	}
	st := pathrules.NewState(env.DataDir, "spec-phase", "spec_phase", root, ev.SessionID)
	already := st.Sent()
	added := map[string]string{}
	var lines, noteLines []string
	type pending struct{ line, key, digest string }
	var notes []pending
	for _, tg := range targets {
		var findings []Finding
		var ns []Note
		var err error
		if tg.plan {
			rep.Line(2, "plan: %s", tg.rel)
			findings, ns, err = CheckPlan(ctx, root, tg.rel)
		} else {
			rep.Line(2, "spec: %s", tg.rel)
			findings, ns, err = CheckSpec(ctx, root, tg.rel, presentStacks(env, tg.dir, root))
		}
		if err != nil { // a cancelled context or deadline: say so, never fail
			ns = append(ns, Note{Rel: tg.rel, Text: "not checked: " + err.Error(), Transient: true})
		}
		for _, f := range findings {
			lines = append(lines, f.String())
			rep.Line(4, "finding: %s", f.String())
		}
		for _, n := range ns {
			// A static note goes out once per session and (file, text); a note about this run
			// (deadline, incomplete index, unreadable file) every time and is never recorded.
			p := pending{line: n.Rel + ": note: " + n.Text}
			if !n.Transient {
				p.key = "note:" + n.Rel + "\x00" + n.Text
				p.digest = sum(p.key)
				if already[p.key] == p.digest {
					rep.Line(4, "note (already sent this session): %s: %s", n.Rel, n.Text)
					continue
				}
			}
			notes = append(notes, p)
		}
	}
	// Findings always go out. A note goes out, and is recorded, only while the running text fits
	// what is left of the harness budget (like the rules); a note that does not fit waits.
	capped := env.Budget.Max > 0
	text := strings.Join(lines, "\n")
	for _, p := range notes {
		next := p.line
		if text != "" {
			next = text + "\n" + p.line
		}
		if capped && env.Budget.Len(next) > env.Room {
			rep.Line(4, "note (does not fit the budget now, tried again on the next edit): %s", p.line)
			continue
		}
		text = next
		noteLines = append(noteLines, p.line)
		rep.Line(4, "note: %s", p.line)
		if p.key != "" {
			added[p.key] = p.digest
		}
	}
	lines = append(lines, noteLines...)
	var out []string
	findingsText := strings.Join(lines, "\n")
	if len(lines) > 0 {
		out = append(out, findingsText)
	}
	if rules, file, digest, send := bundledRulesToSend(env, root, already); send {
		// like the path rules: the rules go out, and count as sent, only when they fit what is
		// left of the harness budget after the findings; else the next edit tries again
		used := 0
		if len(lines) > 0 {
			used = env.Budget.Len(findingsText) + 2
		}
		if env.Budget.Max > 0 && used+env.Budget.Len(rules) > env.Room {
			rep.Line(2, "decision: the bundled rules do not fit the budget now, tried again on the next edit")
		} else if rep.Enabled() {
			rep.Line(2, "decision: would send the bundled rules (%s)", file)
		} else {
			out = append(out, rules)
			added[file] = digest
		}
	}
	if rep.Enabled() {
		if len(out) == 0 {
			rep.Line(2, "decision: nothing (clean, rules not needed)")
		}
		return model.Decision{}
	}
	st.Add(added)
	return model.Decision{Context: out}
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// bundledRulesToSend is the bundled rule text and its state key and digest, and whether it goes out
// now: the project has no generated copy and this session has not had it.
func bundledRulesToSend(env model.HookEnv, root string, already map[string]string) (text, file, digest string, send bool) {
	if _, err := os.Stat(filepath.Join(root, ".claude", "rules", "core-spec.md")); err == nil {
		return "", "", "", false
	}
	file, _ = env.Options["file"].(string)
	if file == "" {
		file = bundledRules
	}
	if filepath.Base(file) != file || env.PluginRoot == "" {
		return "", "", "", false
	}
	data, err := fileio.Read(filepath.Join(env.PluginRoot, file), MaxFileBytes)
	if err != nil {
		LogSkipped(file, err)
		return "", "", "", false
	}
	digest = sum(string(data))
	if already[file] == digest {
		return "", "", "", false
	}
	return "Spec-phase rules (bundled; this project has no .claude/rules/core-spec.md), binding:\n" + strings.TrimRight(string(data), "\n"), file, digest, true
}

// presentStacks are the stacks dispatch detected, each with its root; without a detection result
// (a dispatch file that declares no stacks) the registered resolvers' detectors run.
func presentStacks(env model.HookEnv, dir, root string) []Stack {
	if env.Stacks == nil {
		return detectStacks([]string{dir, root}, root)
	}
	var out []Stack
	for _, name := range env.Stacks {
		r := env.StackRoots[name]
		if r == "" {
			r = root
		}
		out = append(out, Stack{name, r})
	}
	return out
}

// relUnder is path relative to root as a "/"-separated string, false when it is outside. The root
// is tried as given and resolved, the path as given and with its folder resolved (a root reached
// through a symlink).
func relUnder(root, path string) (string, bool) {
	bases := []string{root}
	if r := project.Lenient(root); r != root {
		bases = append(bases, r)
	}
	paths := []string{path, filepath.Join(project.Lenient(filepath.Dir(path)), filepath.Base(path))}
	for _, p := range paths {
		for _, b := range bases {
			rel, err := filepath.Rel(b, p)
			if err != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
				continue
			}
			return rel, true
		}
	}
	return "", false
}

func firstNonEmpty(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}
