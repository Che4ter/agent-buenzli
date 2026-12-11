package speccheck

import (
	"cmp"
	"context"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/model"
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

// StackResolver is a stack's resolver with the stack's name and the name of the stack's detector
// (stack.toml `detect`), from which the spec check builds the stack definitions it detects with.
type StackResolver struct {
	Stack, Detect string
	Resolver      Resolver
}

// Options are the tables of the spec check, built by the binary's wiring (cli.Wiring; core imports
// no stack): Stacks are the stack detectors by name, Resolvers the stacks' resolvers.
type Options struct {
	Stacks    map[string]stacks.Detector
	Resolvers []StackResolver
}

// NewHandler is the post_edit hook `core.spec_phase` (Options.Handle) with these tables.
func NewHandler(stacks map[string]stacks.Detector, resolvers []StackResolver) model.Handler {
	return Options{Stacks: stacks, Resolvers: resolvers}.Handle
}

func (o Options) resolverFor(stack string) (Resolver, bool) {
	for _, sr := range o.Resolvers {
		if sr.Stack == stack {
			return sr.Resolver, true
		}
	}
	return nil, false
}

// Defs are the stack definitions of the resolvers, by stack name.
func (o Options) Defs() []stacks.Def {
	var defs []stacks.Def
	for _, sr := range o.Resolvers {
		defs = append(defs, stacks.Def{Name: sr.Stack, Detect: sr.Detect})
	}
	slices.SortStableFunc(defs, func(a, b stacks.Def) int { return cmp.Compare(a.Name, b.Name) })
	return defs
}
