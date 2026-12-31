// Package stacks decides which stacks a project has, so one plugin can carry every stack and run a
// stack's hooks only where that stack is present (ADR 0006).
//
// A stack is declared by a Def: its name, the name of its Detector (stack.toml `detect`)
// and the marker file names it looks for (stack.toml `markers`; documentation and `buenzli explain`
// only, the detector decides). Present runs the detectors of the defs against the start folders
// of an event. A detector only stats and reads files; an error counts as "absent" and is logged
// once per stack (rule INPUT-01: a broken file system never breaks a session). A def without a
// detector is always present. A project whose buenzli.toml says `stacks = []` wants no stack: the
// stack is still found (Finding.Off), its hooks leave the files of that project alone. The core
// hooks are not a stack: they always run.
package stacks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// Def is one stack of dispatch.json's top-level "stacks" list.
type Def struct {
	Name    string
	Detect  string   // the detector's name (a key of Detect's table), "" = always present
	Markers []string // the files the detector looks for (docs, explain)
}

// Detector returns the root of its stack found from start, "" when there is none. top is the Git
// toplevel of the project, "" without Git (the detector then stops below
// $HOME, as the walk always did). An error means "could not tell"; Present counts it as absent. ctx carries the run's
// logger (hooklog.FromContext).
type Detector func(ctx context.Context, start, top string) (root string, err error)

// FileRoot is a Detector for the stack name: the nearest folder of project.Ancestors that holds a
// regular file of one of names (project.Nearest). A project with Git whose root buenzli.toml lists the
// stack has it even when the walk finds no such file (the packages are nested): the root is then top.
// Shell events, which detect from the working folder or that of a commit, rely on this.
func FileRoot(name string, names ...string) Detector {
	return func(ctx context.Context, start, top string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		root, err := project.Nearest(start, top, names...)
		if root != "" || top == "" {
			return root, err
		}
		if pc, cerr := projconfig.Read(top); cerr == nil && pc.Written().Lists(name) {
			return top, nil
		}
		return "", err
	}
}

func logStack(ctx context.Context, name, reason, err string) {
	record := map[string]any{"outcome": "error", "reason": reason, "stack": name}
	if err != "" {
		record["error"] = err
	}
	hooklog.Event(ctx, record, "stacks")
}

// panicError is the error of a detector that panicked with value.
type panicError struct{ value any }

func (e panicError) Error() string { return fmt.Sprintf("panic: %v", e.value) }

// Kind is errkind.Panic.
func (panicError) Kind() errkind.Kind { return errkind.Panic }

// run calls d; a panic is an error.
func run(ctx context.Context, d Detector, start, top string) (root string, err error) {
	defer func() {
		if r := recover(); r != nil { // fail-open isolation: one detector's crash is its error, never the hook's
			root, err = "", panicError{r}
		}
	}()
	return d(ctx, start, top)
}

// Finding is what detection says about one declared stack.
type Finding struct {
	Name    string
	Present bool
	Root    string   // the root the detector found ("" when absent or when the def has no detector)
	Start   string   // the start folder that found it
	Markers []string // the def's marker names that exist in Root
	Detect  string   // the detector's name ("" = always present)
	Err     error    // the detector could not tell (and no other start found the stack)
	Off     string   // the buenzli.toml whose `stacks = []` switches the stack's hooks off at Root, "" when none does
}

// SwitchedOff is the buenzli.toml that switches the hooks of the stack of def off in the project of
// the folder dir, "" when none does or the stack is not there. top is as for a Detector.
func SwitchedOff(ctx context.Context, detectors map[string]Detector, def Def, dir, top string) string {
	d, ok := detectors[def.Detect]
	if !ok {
		return ""
	}
	root, err := run(ctx, d, dir, top)
	if err != nil || root == "" {
		return ""
	}
	return switchedOff(ctx, d, root, top)
}

// switchedOff is the buenzli.toml that says `stacks = []` for the stack of d at root: the nearest
// one with a `stacks` key, from root up to top (without Git only root's own), when the stack has
// code beside that file. At a Git root without code of the stack the empty list only means that the
// root has no stack; those below it keep theirs. A file that cannot be read or parsed says nothing
// here; the setup check reports it.
func switchedOff(ctx context.Context, d Detector, root, top string) string {
	atTop := project.SameDir(top)
	for dir := root; ; dir = filepath.Dir(dir) {
		if pc, err := projconfig.Read(dir); err == nil {
			if cfg := pc.Written(); cfg.HasStacks {
				if !cfg.NoStacks() {
					return ""
				}
				if at, err := run(ctx, d, dir, top); err != nil || !project.SameDir(dir)(at) {
					return ""
				}
				return filepath.Join(dir, projconfig.Name)
			}
		}
		if top == "" || atTop(dir) || filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// Detect is, for each def, whether its stack is present and why: the one detection both the hooks and
// `buenzli explain` use, so the report says exactly what the hooks decide. ctx carries the log of
// the run (hooklog.FromContext). detectors are the detectors by name (the binary's wiring); a def
// whose detector is not among them is not present, with an error.
func Detect(ctx context.Context, detectors map[string]Detector, starts []string, top string, defs []Def) []Finding {
	var dirs []string
	for _, s := range starts {
		if s != "" && !slices.Contains(dirs, s) {
			dirs = append(dirs, s)
		}
	}
	var out []Finding
	for _, def := range defs {
		f := Finding{Name: def.Name, Detect: def.Detect}
		if def.Detect == "" {
			f.Present = true
			out = append(out, f)
			continue
		}
		d, ok := detectors[def.Detect]
		if !ok {
			logStack(ctx, def.Name, "unknown detector", "")
			f.Err = fmt.Errorf("unknown detector %s", def.Detect)
			out = append(out, f)
			continue
		}
		for _, start := range dirs {
			root, err := run(ctx, d, start, top)
			if err != nil {
				if f.Err == nil {
					f.Err = err
				}
				continue
			}
			if root != "" {
				f.Present, f.Root, f.Start, f.Err = true, root, start, nil
				f.Off = switchedOff(ctx, d, root, top)
				for _, m := range def.Markers {
					if _, err := os.Stat(filepath.Join(root, m)); err == nil {
						f.Markers = append(f.Markers, m)
					}
				}
				break
			}
		}
		if !f.Present && f.Err != nil {
			logStack(ctx, def.Name, "stack detection", string(errkind.Of(f.Err)))
		}
		out = append(out, f)
	}
	return out
}
