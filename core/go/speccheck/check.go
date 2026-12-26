package speccheck

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

var codeSpan = regexp.MustCompile("`([^`]+)`")

// ReadCapped reads a regular file of at most MaxFileBytes; the bool is false for a larger one (only
// the cap plus one byte is read and returned). A FIFO, a device or a folder is an error, never a
// blocking open (core/go/fileio).
func ReadCapped(path string) (data []byte, ok bool, err error) {
	data, err = fileio.Head(path, MaxFileBytes+1)
	if err != nil {
		return nil, true, err
	}
	return data, len(data) <= MaxFileBytes, nil
}

// LogSkipped writes the one log line of a file that could not be read (rule INPUT-01), through the
// hooklog.Logger of ctx.
func LogSkipped(ctx context.Context, rel string, err error) {
	hooklog.Event(ctx, map[string]any{"event": "spec_phase", "outcome": "skipped", "file": rel, "error": string(errkind.Of(err))}, "speccheck")
}

// CheckSpec reads root/rel and returns the SPEC-01 (with g.NoUI: SPEC-10) and SPEC-02 findings; present are the stacks
// found, each with its own root (a resolver is looked up for each; it resolves under that root). An unreadable file is a note and one log line, never
// an error; the error is for a cancelled context.
func (o Options) CheckSpec(ctx context.Context, root, rel string, g Globs, present []Stack) ([]Finding, []Note, error) {
	data, small, err := ReadCapped(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		LogSkipped(ctx, rel, err)
		return nil, []Note{{Rel: rel, Text: "not checked: cannot read the file", Transient: true, Unchecked: true}}, nil
	}
	return o.checkSpecData(ctx, root, rel, data, small, g, present)
}

// checkSpecData is CheckSpec on bytes already read (small is false when over the cap; g.NoUI
// asks for SPEC-10 in place of SPEC-01).
func (o Options) checkSpecData(ctx context.Context, root, rel string, data []byte, small bool, g Globs, present []Stack) ([]Finding, []Note, error) {
	// A history spec records what was shipped and is not checked; any other state (or no status
	// line) is checked as before. The ok flag is not needed: no status line gives "" here.
	if state, _ := SpecStatus(data); state == "history" {
		return nil, []Note{{Rel: rel, Text: "skipped: history spec"}}, nil
	}
	if !small { // the file was not read, so no section was checked
		rule := flowSection.rule
		if g.NoUI {
			rule = structureSection.rule
		}
		return []Finding{{rel, 1, rule, "too large to check"}}, nil, nil
	}
	spec, findings := ParseSpec(rel, data)
	if g.NoUI { // `[spec] ui = false`: SPEC-10 in place of SPEC-01; a flow table that is there is still read for SPEC-02
		findings = parseStructure(rel, data)
	}
	var notes []Note
	if len(spec.Rows) == 0 {
		return findings, notes, nil
	}
	type bound struct {
		r    Resolver
		root string
	}
	var rs []bound
	for _, s := range present {
		if r, ok := o.resolverFor(s.Name); ok {
			sroot := s.Root
			if sroot == "" {
				sroot = root
			}
			rs = append(rs, bound{r, sroot})
		}
	}
	if len(rs) == 0 {
		return findings, []Note{{Rel: rel, Text: "SPEC-02 not checked: no resolver for the stacks present"}}, nil
	}
	noted := map[string]bool{}
	for _, row := range spec.Rows {
		screen := row.Cells[columnScreen]
		seen := map[string]bool{}
		for _, col := range checkedColumns {
			cell := row.Cells[col]
			for _, m := range codeSpan.FindAllStringSubmatchIndex(cell, -1) {
				if err := ctx.Err(); err != nil {
					return findings, notes, err
				}
				span := strings.TrimSpace(cell[m[2]:m[3]])
				if strings.HasPrefix(cell[m[1]:], " (new)") || seen[span] {
					continue
				}
				seen[span] = true
				for _, r := range rs {
					names := r.r.Names(span)
					if len(names) == 0 {
						continue
					}
					for _, n := range names {
						n.Context = screen
						found, err := r.r.Resolve(ctx, r.root, n)
						var miss *MissingError
						switch {
						case errors.As(err, &miss):
							findings = append(findings, Finding{rel, row.Line, "SPEC-02", fmt.Sprintf("`%s` (flow %q) is not found: %s; mark a new name `(new)`", span, row.Cells["Flow"], miss.Msg)})
						case err != nil:
							text := "not checked: " + strings.TrimPrefix(err.Error(), "not checked: ")
							if !noted[text] {
								noted[text] = true
								var ne *NoteError
								notes = append(notes, Note{Rel: rel, Text: text, Transient: errors.As(err, &ne) && ne.Transient})
							}
						case !found:
							findings = append(findings, Finding{rel, row.Line, "SPEC-02", fmt.Sprintf("`%s` (flow %q) is not found in the code; mark a new name `(new)`", span, row.Cells["Flow"])})
						}
					}
					break
				}
			}
		}
	}
	return findings, notes, nil
}

// detectStacks are the stacks the resolvers' detectors find from the start folders
// (empty and repeated starts are skipped), each with the root its detector found. When the starts
// find none, the root's child folders are tried (depth 1; not deps, _build, node_modules or hidden).
func (o Options) detectStacks(ctx context.Context, starts []string, root string) []Stack {
	present := o.detectIn(ctx, starts, root)
	if len(present) > 0 {
		return present
	}
	// A monorepo: the spec sits at the top, the stack's marker one folder down. The same detectors
	// (stack markers, then the strict check) run on each child folder of the root.
	entries, err := os.ReadDir(root)
	if err != nil {
		LogSkipped(ctx, root, err)
		return nil
	}
	var children, ambiguous []string
	for _, e := range entries {
		switch name := e.Name(); {
		case !e.IsDir(), strings.HasPrefix(name, "."), name == "deps", name == "_build", name == "node_modules":
		default:
			children = append(children, filepath.Join(root, name))
		}
	}
	// The same stack in more than one child is ambiguous (which root does the spec name?): no
	// stack, so SPEC-02 stays a note.
	var found []Stack
	for _, child := range children {
		for _, st := range o.detectIn(ctx, []string{child}, root) {
			if slices.ContainsFunc(found, func(o Stack) bool { return o.Name == st.Name }) {
				found = slices.DeleteFunc(found, func(o Stack) bool { return o.Name == st.Name })
				ambiguous = append(ambiguous, st.Name)
			} else if !slices.Contains(ambiguous, st.Name) {
				found = append(found, st)
			}
		}
	}
	return found
}

func (o Options) detectIn(ctx context.Context, starts []string, root string) []Stack {
	var present []Stack
	for _, f := range stacks.Detect(ctx, o.Stacks, starts, root, o.Defs()) {
		if f.Present {
			r := f.Root
			if r == "" {
				r = root
			}
			present = append(present, Stack{f.Name, r})
		}
	}
	return present
}

const columnScreen = "Screen (new/existing)"

// The columns whose backtick names SPEC-02 checks.
var checkedColumns = []string{columnScreen, "Reads from", "Writes through, dedupe key", "Reference module, difference"}
