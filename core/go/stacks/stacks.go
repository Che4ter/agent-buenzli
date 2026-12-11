// Package stacks decides which stacks a project has, so one plugin can carry every stack and run a
// stack's hooks only where that stack is present (ADR 0006).
//
// A stack is declared by a Def: its name, the name of a registered Detector (stack.toml `detect`)
// and the marker file names it looks for (stack.toml `markers`; documentation and `buenzli explain`
// only, the detector decides). Present runs the detectors of the defs against the start folders
// of an event. A detector only stats and reads files; an error counts as "absent" and is logged
// once per stack (rule INPUT-01: a broken file system never breaks a session). A def without a
// detector is always present. The core hooks are not a stack: they always run.
package stacks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
)

// Def is one stack of dispatch.json's top-level "stacks" list.
type Def struct {
	Name    string
	Detect  string   // a registered detector name, "" = always present
	Markers []string // the files the detector looks for (docs, explain)
}

// Detector returns the root of its stack found from start, "" when there is none. top is the Git
// toplevel of the project, "" without Git (the detector then stops below
// $HOME, as the walk always did). An error means "could not tell"; Present counts it as absent. ctx carries the run's
// logger (hooklog.FromContext).
type Detector func(ctx context.Context, start, top string) (root string, err error)

var (
	registryMu sync.RWMutex
	registry   = map[string]Detector{}
)

// Register makes a detector callable by name from dispatch.json (`detect`). It is the layering
// seam: core imports no stack, so a stack's detector is registered by the binary's wiring.
func Register(name string, d Detector) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[name] = d
}

func detector(name string) (Detector, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	d, ok := registry[name]
	return d, ok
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
}

// Detect is, for each def, whether its stack is present and why: the one detection both the hooks and
// `buenzli explain` use, so the report says exactly what the hooks decide. ctx carries the log of
// the run (hooklog.FromContext).
func Detect(ctx context.Context, starts []string, top string, defs []Def) []Finding {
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
		d, ok := detector(def.Detect)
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
