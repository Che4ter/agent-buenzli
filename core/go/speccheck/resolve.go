package speccheck

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

// Name is a name a spec cell cites. Kind is "module" or "function". Context is the raw Screen cell
// of the row, for a resolver that reads a name relative to the row's screen.
type Name struct {
	Text    string
	Kind    string
	Context string
}

// Resolver judges the names of one stack in two steps (rule INPUT-04): Names recognises what in a
// backtick span is a name (prose, paths and topic strings are not: nil), Resolve looks one name up
// under root. found=false is a finding; a *NoteError or any other error is a note (could not tell);
// a *MissingError is a finding that carries its detail.
type Resolver interface {
	Names(span string) []Name
	Resolve(ctx context.Context, root string, n Name) (found bool, err error)
}

// NoteError makes Resolve report a note instead of a finding.
// Transient marks a note about this run (an incomplete index), not about the spec.
type NoteError struct {
	Msg       string
	Transient bool
}

func (e *NoteError) Error() string { return e.Msg }

// MissingError makes Resolve report a finding with a detail (for example the arities that exist).
type MissingError struct{ Msg string }

func (e *MissingError) Error() string { return e.Msg }

// Stack is a stack present in the project: its name and the root its detector found (a Mix root in
// a monorepo is a subfolder of the Git root). Resolve gets this root.
type Stack struct{ Name, Root string }

type registration struct {
	detect string
	r      Resolver
}

var (
	resolversMu sync.RWMutex
	resolvers   = map[string]registration{}
)

// RegisterResolver makes a stack's resolver known by stack name, with the name of the stack's
// detector (stack.toml `detect`), from which the CLI builds the stack definitions it detects with.
// It is the layering seam: core imports no stack, so the binary's wiring registers each resolver.
func RegisterResolver(stack, detect string, r Resolver) {
	resolversMu.Lock()
	defer resolversMu.Unlock()
	resolvers[stack] = registration{detect, r}
}

func resolverFor(stack string) (Resolver, bool) {
	resolversMu.RLock()
	defer resolversMu.RUnlock()
	reg, ok := resolvers[stack]
	return reg.r, ok
}

// Defs are the stack definitions of the registered resolvers, by stack name.
func Defs() []stacks.Def {
	resolversMu.RLock()
	defer resolversMu.RUnlock()
	var defs []stacks.Def
	for name, reg := range resolvers {
		defs = append(defs, stacks.Def{Name: name, Detect: reg.detect})
	}
	slices.SortStableFunc(defs, func(a, b stacks.Def) int { return cmp.Compare(a.Name, b.Name) })
	return defs
}
