package argparse

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// argparseLike is a Config in the argparse style of fetch-rules.
var argparseLike = Config{
	Options: []Option{
		{Names: []string{"-h", "--help"}, Help: true},
		{Names: []string{"--check"}},
		{Names: []string{"--root"}, Value: true},
		{Names: []string{"--stack"}, Value: true},
	},
	Equals:        EqualsAll,
	Unknown:       UnknownCollect,
	DashIsNoValue: true,
}

// plain is a Config with positionals, a Once option and the first unknown option an error.
var plain = Config{
	Options: []Option{
		{Names: []string{"--root"}, Value: true},
		{Names: []string{"--plan"}, Value: true, Once: true},
		{Names: []string{"--staged"}},
	},
	Equals:      EqualsValues,
	Positionals: true,
}

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config Config
		args   []string
		help   bool
		pos    []string
		values map[string][]string
		err    *Error
	}{
		{name: "values and booleans", config: argparseLike, args: []string{"--root", "a", "--check", "--stack=x", "--stack", "y"},
			values: map[string][]string{"--root": {"a"}, "--check": {""}, "--stack": {"x", "y"}}},
		{name: "unknown arguments are collected", config: argparseLike, args: []string{"--bogus", "p", "--check", "-x"},
			err: &Error{Kind: Unknown, Args: []string{"--bogus", "p", "-x"}}},
		{name: "an earlier error comes before the collected ones", config: argparseLike, args: []string{"--bogus", "--root"},
			err: &Error{Kind: MissingValue, Option: "--root", OptionNames: "--root"}},
		{name: "a dashed argument is no value", config: argparseLike, args: []string{"--root", "--check"},
			err: &Error{Kind: MissingValue, Option: "--root", OptionNames: "--root"}},
		{name: "a lone dash is a value", config: argparseLike, args: []string{"--root", "-"},
			values: map[string][]string{"--root": {"-"}}},
		{name: "explicit value on a boolean", config: argparseLike, args: []string{"--help="},
			err: &Error{Kind: ExplicitValue, Option: "--help", OptionNames: "-h/--help", Value: ""}},
		{name: "help stops the parse", config: argparseLike, args: []string{"--bogus", "-h", "--root"}, help: true},
		{name: "an unknown name keeps the whole argument", config: argparseLike, args: []string{"--bogus=1", "-h=x"},
			err: &Error{Kind: Unknown, Args: []string{"--bogus=1", "-h=x"}}},
		{name: "positionals interspersed", config: plain, args: []string{"a", "--root", "-x", "b", "-"},
			pos: []string{"a", "b", "-"}, values: map[string][]string{"--root": {"-x"}}},
		{name: "the first unknown option stops", config: plain, args: []string{"--bogus", "--other"},
			err: &Error{Kind: Unknown, Args: []string{"--bogus"}}},
		{name: "equals only for value options", config: plain, args: []string{"--staged=x"},
			err: &Error{Kind: Unknown, Args: []string{"--staged=x"}}},
		{name: "empty equals value", config: plain, args: []string{"--root="},
			values: map[string][]string{"--root": {""}}},
		{name: "once", config: plain, args: []string{"--plan=a", "--plan", "b"},
			err: &Error{Kind: Repeated, Option: "--plan", OptionNames: "--plan"}},
		{name: "once after an empty value", config: plain, args: []string{"--plan=", "--plan", "b", "--plan", ""},
			err: &Error{Kind: Repeated, Option: "--plan", OptionNames: "--plan"}},
		{name: "an empty value then one", config: plain, args: []string{"--plan", "", "--plan=b"},
			values: map[string][]string{"--plan": {"", "b"}}},
		{name: "the repeat comes before a later error", config: plain, args: []string{"--plan", "a", "--plan", "b", "--bogus"},
			err: &Error{Kind: Repeated, Option: "--plan", OptionNames: "--plan"}},
		{name: "a missing value comes before the repeat", config: plain, args: []string{"--plan", "a", "--plan"},
			err: &Error{Kind: MissingValue, Option: "--plan", OptionNames: "--plan"}},
		{name: "no equals form", config: Config{Options: plain.Options}, args: []string{"--root=x"},
			err: &Error{Kind: Unknown, Args: []string{"--root=x"}}},
		{name: "empty is no value", config: Config{Options: plain.Options, EmptyIsNoValue: true}, args: []string{"--root", ""},
			err: &Error{Kind: MissingValue, Option: "--root", OptionNames: "--root"}},
		{name: "unknown options as positionals", config: Config{Options: plain.Options, Positionals: true, Unknown: UnknownPositional},
			args: []string{"--root=x", "-r", "--root", "--bogus"}, pos: []string{"--root=x", "-r"}, values: map[string][]string{"--root": {"--bogus"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Parse(tc.config, tc.args)
			if diff := cmp.Diff(tc.err, err); diff != "" {
				t.Fatalf("Parse(%q) error mismatch (-want +got):\n%s", tc.args, diff)
			}
			if err != nil {
				return
			}
			if r.Help != tc.help {
				t.Errorf("Parse(%q).Help = %v, want %v", tc.args, r.Help, tc.help)
			}
			if diff := cmp.Diff(tc.pos, r.Args); diff != "" {
				t.Errorf("Parse(%q).Args mismatch (-want +got):\n%s", tc.args, diff)
			}
			for name, want := range tc.values {
				if diff := cmp.Diff(want, r.Values(name)); diff != "" {
					t.Errorf("Values(%q) mismatch (-want +got):\n%s", name, diff)
				}
			}
			if !tc.help && len(r.values) != len(tc.values) {
				t.Errorf("Parse(%q) set %v, want %v", tc.args, r.values, tc.values)
			}
		})
	}
}

func TestResultValue(t *testing.T) {
	r, err := Parse(argparseLike, []string{"--stack", "a", "--stack", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Value("--stack"); got != "b" || !ok {
		t.Errorf("Value(--stack) = %q, %v; want \"b\", true", got, ok)
	}
	if got, ok := r.Value("--root"); got != "" || ok {
		t.Errorf("Value(--root) = %q, %v; want \"\", false", got, ok)
	}
	if !r.Has("--stack") || r.Has("--check") {
		t.Errorf("Has: --stack %v, --check %v; want true, false", r.Has("--stack"), r.Has("--check"))
	}
}

func TestHasHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"--root", "-h"}, true},
		{[]string{"x", "--help"}, true},
		{[]string{"--help=x", "-help"}, false},
		{nil, false},
	} {
		t.Run(fmt.Sprint(tc.args), func(t *testing.T) {
			if got := HasHelp(tc.args); got != tc.want {
				t.Errorf("HasHelp(%q) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}
