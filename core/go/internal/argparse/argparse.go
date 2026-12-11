// Package argparse is the one argument parser of the buenzli subcommands. A subcommand declares
// its options and a Config; Parse reads the arguments in order and returns the options seen, the
// positionals and the first usage error. Each subcommand words its own messages from the Error,
// so the same parser serves argparse-style wording (fetch-rules) and the plain wording of the
// other subcommands.
//
// The standard flag package is not used: it accepts the single-dash form of every option and
// stops at the first positional, and the subcommands reject the one and accept interspersed
// positionals.
package argparse

import (
	"slices"
	"strings"
)

// Option is one option of a subcommand.
type Option struct {
	// Names are the option's spellings, for example "-h" and "--help"; the first is the key of
	// Result and all of them, joined with "/", the name an Error gives.
	Names []string
	// Value marks an option that takes a value: the next argument, or the text after "=" when
	// Config.Equals allows it.
	Value bool
	// Once makes an occurrence a Repeated error while the option already holds a non-empty value
	// (an empty value counts as not given, so "--plan= --plan b" is b); otherwise the last value
	// wins and every value is kept (Result.Values). The check runs in order, after the value is
	// read, so an earlier error comes first and a later one after it.
	Once bool
	// Help makes the option stop the parse: Result.Help is set and the arguments after it are not
	// read.
	Help bool
}

// EqualsMode says which "--name=value" arguments are split at the first "=".
type EqualsMode int

const (
	// EqualsNone splits no argument: "--root=x" is an unknown argument.
	EqualsNone EqualsMode = iota
	// EqualsValues splits an argument only when its name is an option that takes a value; any
	// other "--name=value" is unknown as a whole.
	EqualsValues
	// EqualsAll splits every argument that starts with "--" (argparse): a value given to an option
	// that takes none is an ExplicitValue error, and an unknown name leaves the whole argument
	// unknown.
	EqualsAll
)

// UnknownMode says what happens to an argument that starts with "-" (other than "-" alone) and is
// no option.
type UnknownMode int

const (
	// UnknownFail stops the parse at the first unknown argument.
	UnknownFail UnknownMode = iota
	// UnknownCollect gathers every unknown argument and reports them together after the parse
	// (argparse: "unrecognized arguments: a b"); an error found earlier in the parse comes first.
	UnknownCollect
	// UnknownPositional keeps the argument as a positional.
	UnknownPositional
)

// Config is how one subcommand reads its arguments.
type Config struct {
	Options []Option
	Equals  EqualsMode
	Unknown UnknownMode
	// Positionals allows arguments that do not start with "-" ("-" alone included); without it
	// they are unknown arguments under Unknown.
	Positionals bool
	// DashIsNoValue makes a following argument that starts with "-" (other than "-" alone) no
	// value: the option is a MissingValue error (argparse).
	DashIsNoValue bool
	// EmptyIsNoValue makes an empty following argument no value: the option is a MissingValue
	// error.
	EmptyIsNoValue bool
}

// Kind is the kind of a usage error.
type Kind int

const (
	// Unknown is an argument that is no option, or a positional where none is allowed.
	Unknown Kind = iota + 1
	// MissingValue is an option that takes a value at the end of the arguments, or before an
	// argument that is no value under the Config.
	MissingValue
	// ExplicitValue is "--name=value" for an option that takes no value (EqualsAll only).
	ExplicitValue
	// Repeated is an occurrence of a Once option that already holds a non-empty value.
	Repeated
)

// Error is the first usage error of a parse.
type Error struct {
	Kind Kind
	// Option is the option's name as the argument spelled it ("--help"); OptionNames are all its
	// names joined with "/", as argparse names it ("-h/--help"). Both are empty for Unknown.
	Option, OptionNames string
	// Args are the unknown arguments: the first, or with UnknownCollect all of them in order.
	Args []string
	// Value is the explicit value of an ExplicitValue error.
	Value string
}

// Error gives a short description; the subcommands word their own messages from the fields.
func (e *Error) Error() string {
	switch e.Kind {
	case Unknown:
		return "unknown arguments: " + strings.Join(e.Args, " ")
	case MissingValue:
		return e.Option + " needs a value"
	case ExplicitValue:
		return e.Option + " takes no value"
	default:
		return e.Option + " given twice"
	}
}

// Result is what a parse read.
type Result struct {
	// Help is set when a Help option stopped the parse.
	Help bool
	// Args are the positionals in order.
	Args   []string
	values map[string][]string
}

// Has reports whether the option with first name name was given.
func (r Result) Has(name string) bool {
	_, ok := r.values[name]
	return ok
}

// Value is the last value of the option with first name name, and whether it was given.
func (r Result) Value(name string) (string, bool) {
	vs, ok := r.values[name]
	if !ok {
		return "", false
	}
	return vs[len(vs)-1], true
}

// Values are every value of the option with first name name, in order.
func (r Result) Values(name string) []string {
	return r.values[name]
}

// HasHelp reports whether "-h" or "--help" is any of args, values included: the subcommands that
// print their help whatever else the arguments hold check this before they parse.
func HasHelp(args []string) bool {
	return slices.Contains(args, "-h") || slices.Contains(args, "--help")
}

// Parse reads args under c.
func Parse(c Config, args []string) (Result, *Error) {
	r := Result{values: map[string][]string{}}
	var unknown []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := a, "", false
		if c.Equals != EqualsNone && strings.HasPrefix(a, "--") {
			if n, v, ok := strings.Cut(a, "="); ok {
				if o := c.find(n); o != nil && (c.Equals == EqualsAll || o.Value) {
					name, val, hasVal = n, v, true
				}
			}
		}
		o := c.find(name)
		if o == nil {
			if (!isDashed(a) && c.Positionals) || (isDashed(a) && c.Unknown == UnknownPositional) {
				r.Args = append(r.Args, a)
				continue
			}
			if c.Unknown == UnknownCollect {
				unknown = append(unknown, a)
				continue
			}
			return r, &Error{Kind: Unknown, Args: []string{a}}
		}
		names := strings.Join(o.Names, "/")
		if !o.Value && hasVal {
			return r, &Error{Kind: ExplicitValue, Option: name, OptionNames: names, Value: val}
		}
		if o.Help {
			r.Help = true
			return r, nil
		}
		if o.Value && !hasVal {
			if i+1 >= len(args) || (c.DashIsNoValue && isDashed(args[i+1])) || (c.EmptyIsNoValue && args[i+1] == "") {
				return r, &Error{Kind: MissingValue, Option: name, OptionNames: names}
			}
			i++
			val = args[i]
		}
		key := o.Names[0]
		if vs := r.values[key]; o.Once && len(vs) > 0 && vs[len(vs)-1] != "" {
			return r, &Error{Kind: Repeated, Option: name, OptionNames: names}
		}
		r.values[key] = append(r.values[key], val)
	}
	if len(unknown) > 0 {
		return r, &Error{Kind: Unknown, Args: unknown}
	}
	return r, nil
}

// find is the option one of whose names is name, or nil.
func (c Config) find(name string) *Option {
	for i := range c.Options {
		if slices.Contains(c.Options[i].Names, name) {
			return &c.Options[i]
		}
	}
	return nil
}

// isDashed reports whether a looks like an option: it starts with "-" and is not "-" alone.
func isDashed(a string) bool {
	return strings.HasPrefix(a, "-") && a != "-"
}
