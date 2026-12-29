package speccheck

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// gitTimeout bounds each read-only git call (unit: time.Duration).
const gitTimeout = 10 * time.Second

type stagedChange struct {
	status byte   // A, M, D, R, C, T
	path   string // the new path of a rename or copy
	old    string // the old path of a rename
}

// CheckStaged checks what is staged in the index of the repository that holds root: SPEC-09 (a
// spec added, modified or renamed into place together with files outside the allow-list; a
// deletion never triggers it) and SPEC-01 (with g.NoUI: SPEC-10), SPEC-02 and SPEC-08 on every staged spec and plan,
// read from the index, not the work tree. It always looks at the whole commit, whatever folder root
// is: paths are relative to the Git toplevel (findings name them so), and the globs match them (a path inside root also by its root-relative path). A
// plan's `**Spec:**` path stays relative to root. starts are extra folders to detect stacks from
// (the CLI passes the working folder); the spec's folder and root are always starts. Git is only
// read. An error (not a repository, a git that fails, a cancelled context) is the CLI's exit 2.
func (o Options) CheckStaged(ctx context.Context, root string, g Globs, starts ...string) ([]Finding, []Note, error) {
	top, rootPrefix, err := gitToplevel(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	out, errOut, code, err := gitrun.Run(ctx, top, []string{"diff", "--cached", "--name-status", "-M", "-z"}, gitTimeout, true)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read the Git index: %w", err)
	}
	if code != 0 {
		return nil, nil, fmt.Errorf("cannot read the Git index: %s", strings.TrimSpace(string(errOut)))
	}
	changed, specs, plans := sortStaged(parseNameStatus(out), g, rootPrefix)

	// A commit that concludes a merge holds everything of the other branch in its diff against HEAD
	// (hooks cannot see the merge base): SPEC-09 is skipped, the specs and plans are still checked.
	_, _, mergeCode, mergeErr := gitrun.Run(ctx, top, []string{"rev-parse", "-q", "--verify", "MERGE_HEAD"}, gitTimeout, false)
	merging := mergeErr == nil && mergeCode == 0

	var findings []Finding
	var notes []Note
	if len(specs) > 0 && !merging {
		findings = outsideAllowList(specs[0], changed, g, rootPrefix)
	}
	idx := stagedIndex{top: top}
	for _, rel := range specs {
		if err := ctx.Err(); err != nil {
			return findings, notes, err
		}
		data, small, err := idx.show(ctx, rel)
		if err != nil {
			LogSkipped(ctx, rel, err)
			notes = append(notes, Note{Rel: rel, Text: "not checked: cannot read the staged file", Unchecked: true})
			continue
		}
		dirs := append([]string{filepath.Dir(filepath.Join(top, filepath.FromSlash(rel)))}, starts...)
		f, n, err := o.checkSpecData(ctx, top, rel, data, small, g, o.detectStacks(ctx, append(dirs, root, top), top))
		findings, notes = append(findings, f...), append(notes, n...)
		if err != nil {
			return findings, notes, err
		}
	}
	// A plan reads its spec (a path relative to root) from the index; a spec that is not staged is
	// read from the work tree.
	readSpec := func(rel string) ([]byte, bool, error) {
		if data, small, err := idx.show(ctx, path.Join(rootPrefix, rel)); err == nil {
			return data, small, nil
		}
		return ReadCapped(filepath.Join(root, filepath.FromSlash(rel)))
	}
	// The plan that a flow is built in must be in the commit's index: a commit never names one that the
	// repository does not have.
	readPlan := func(rel string) ([]byte, bool, error) { return idx.show(ctx, path.Join(rootPrefix, rel)) }
	for _, rel := range plans {
		if err := ctx.Err(); err != nil {
			return findings, notes, err
		}
		data, small, err := idx.show(ctx, rel)
		if err != nil {
			LogSkipped(ctx, rel, err)
			notes = append(notes, Note{Rel: rel, Text: "not checked: cannot read the staged file", Unchecked: true})
			continue
		}
		f, n, err := checkPlanData(ctx, rel, planDirFromRoot(rootPrefix, rel), data, small, g, readers{spec: readSpec, plan: readPlan})
		findings, notes = append(findings, f...), append(notes, n...)
		if err != nil {
			return findings, notes, err
		}
	}
	return findings, notes, nil
}

// gitToplevel is the Git toplevel of root (symlinks resolved) and root's slash path relative to it
// ("." when root is the toplevel or outside it).
func gitToplevel(ctx context.Context, root string) (top, rootPrefix string, err error) {
	topOut, errOut, code, err := gitrun.Run(ctx, root, []string{"rev-parse", "--show-toplevel"}, gitTimeout, false)
	if err != nil {
		return "", "", fmt.Errorf("cannot read the Git index: %w", err)
	}
	if code != 0 {
		return "", "", fmt.Errorf("cannot read the Git index: %s", strings.TrimSpace(string(errOut)))
	}
	top = strings.TrimSpace(string(topOut))
	if resolved, err := filepath.EvalSymlinks(top); err == nil {
		top = resolved
	}
	rootPrefix = "."
	if rel, ok := project.Rel(top, fileio.Lenient(root)); ok {
		rootPrefix = rel
	}
	return top, rootPrefix, nil
}

// sortStaged is every path the commit touches (a deletion included) and the sorted specs and plans
// present after the commit.
func sortStaged(changes []stagedChange, g Globs, rootPrefix string) (changed map[string]bool, specs, plans []string) {
	changed = map[string]bool{}
	for _, c := range changes {
		changed[c.path] = true
		if c.old != "" {
			changed[c.old] = true
		}
		if c.status == 'D' {
			continue
		}
		switch {
		case g.IsSpecAt(c.path, rootPrefix):
			specs = append(specs, c.path)
		case g.IsPlanAt(c.path, rootPrefix):
			plans = append(plans, c.path)
		}
	}
	slices.Sort(specs)
	slices.Sort(plans)
	return changed, specs, plans
}

// outsideAllowList is the SPEC-09 findings on spec: one per changed path, sorted, that is neither
// allowed by the gate allow-list nor a spec or a plan.
func outsideAllowList(spec string, changed map[string]bool, g Globs, rootPrefix string) []Finding {
	var outside []string
	for p := range changed {
		if !g.IsGateAllowedAt(p, rootPrefix) && !g.IsSpecAt(p, rootPrefix) && !g.IsPlanAt(p, rootPrefix) {
			outside = append(outside, p)
		}
	}
	slices.Sort(outside)
	var findings []Finding
	for _, p := range outside {
		findings = append(findings, Finding{spec, 1, "SPEC-09", fmt.Sprintf("the commit adds or changes the spec %s together with `%s`, which is outside the spec allow-list (%s); commit the spec alone, reviewed, before the code", spec, p, strings.Join(g.GateAllow, ", "))})
	}
	return findings
}

// stagedIndex reads files from the Git index of the toplevel top.
type stagedIndex struct{ top string }

// show is the staged content of rel and whether it is within MaxFileBytes.
func (idx stagedIndex) show(ctx context.Context, rel string) ([]byte, bool, error) {
	out, errOut, code, err := gitrun.Run(ctx, idx.top, []string{"show", ":" + rel}, gitTimeout, true)
	if err != nil {
		return nil, true, err
	}
	if code != 0 {
		return nil, true, fmt.Errorf("git show :%s: %s", rel, strings.TrimSpace(string(errOut)))
	}
	return out, len(out) <= MaxFileBytes, nil
}

// parseNameStatus reads `git diff --name-status -z`: `<status>\0<path>\0`, and for a rename or
// copy `R<score>\0<old>\0<new>\0`.
func parseNameStatus(out []byte) []stagedChange {
	fields := strings.Split(string(out), "\x00")
	var changes []stagedChange
	for i := 0; i < len(fields); i++ {
		st := fields[i]
		if st == "" {
			continue
		}
		c := stagedChange{status: st[0]}
		if c.status == 'R' || c.status == 'C' {
			if i+2 >= len(fields) {
				break
			}
			c.old, c.path = fields[i+1], fields[i+2]
			i += 2
			if c.status == 'C' {
				c.old = "" // a copy leaves the source in place
			}
		} else {
			if i+1 >= len(fields) {
				break
			}
			c.path = fields[i+1]
			i++
		}
		changes = append(changes, c)
	}
	return changes
}

// planDirFromRoot is the folder of the toplevel-relative plan path rel, relative to the root
// (rootPrefix is the root relative to the toplevel).
func planDirFromRoot(rootPrefix, rel string) string {
	dir := path.Dir(rel)
	if rootPrefix == "." {
		return dir
	}
	if r, err := filepath.Rel(filepath.FromSlash(rootPrefix), filepath.FromSlash(dir)); err == nil {
		return filepath.ToSlash(r)
	}
	return dir
}
