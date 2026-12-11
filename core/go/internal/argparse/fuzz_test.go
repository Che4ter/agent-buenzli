package argparse

import (
	"slices"
	"strings"
	"testing"
)

// fuzzOptions are the options of argparseLike and plain together: help, a boolean, value options
// and a Once option.
var fuzzOptions = []Option{
	{Names: []string{"-h", "--help"}, Help: true},
	{Names: []string{"--check"}},
	{Names: []string{"--root"}, Value: true},
	{Names: []string{"--stack"}, Value: true},
	{Names: []string{"--plan"}, Value: true, Once: true},
	{Names: []string{"--staged"}},
}

// fuzzConfig is a Config from the bits of mode: bits 0-1 the EqualsMode, bits 2-3 the UnknownMode
// (3 reads as 0 in both), bits 4-6 the flags.
func fuzzConfig(mode uint8) Config {
	return Config{
		Options:        fuzzOptions,
		Equals:         EqualsMode(mode & 3 % 3),
		Unknown:        UnknownMode(mode >> 2 & 3 % 3),
		Positionals:    mode&0x10 != 0,
		DashIsNoValue:  mode&0x20 != 0,
		EmptyIsNoValue: mode&0x40 != 0,
	}
}

// The modes of argparseLike (EqualsAll, UnknownCollect, DashIsNoValue) and plain (EqualsValues,
// Positionals).
const (
	argparseMode = 0x20 | 1<<2 | 2
	plainMode    = 0x10 | 1
)

// FuzzParse: Parse never panics, and gives a result or one *Error whose fields fit its Kind. The
// arguments are the fuzz text split at NUL.
func FuzzParse(f *testing.F) {
	for _, seed := range []struct {
		mode uint8
		args []string
	}{
		{argparseMode, []string{"--root", "a", "--check", "--stack=x", "--stack", "y"}},
		{argparseMode, []string{"--bogus", "p", "--check", "-x"}},
		{argparseMode, []string{"--bogus", "--root"}},
		{argparseMode, []string{"--root", "-"}},
		{argparseMode, []string{"--help="}},
		{argparseMode, []string{"--bogus", "-h", "--root"}},
		{argparseMode, []string{"--bogus=1", "-h=x"}},
		{plainMode, []string{"a", "--root", "-x", "b", "-"}},
		{plainMode, []string{"--staged=x"}},
		{plainMode, []string{"--plan=", "--plan", "b", "--plan", ""}},
		{plainMode, []string{"--plan", "a", "--plan", "b", "--bogus"}},
		{0x40, []string{"--root", ""}},
		{0x10 | 2<<2, []string{"--root=x", "-r", "--root", "--bogus"}},
	} {
		f.Add(seed.mode, strings.Join(seed.args, "\x00"))
	}
	f.Fuzz(func(t *testing.T, mode uint8, joined string) {
		var args []string
		if joined != "" {
			args = strings.Split(joined, "\x00")
		}
		c := fuzzConfig(mode)
		r, err := Parse(c, args)
		if err == nil {
			for _, a := range r.Args {
				if !slices.Contains(args, a) {
					t.Errorf("Parse(%q) positional %q is no argument", args, a)
				}
			}
			for name := range r.values {
				if c.find(name) == nil || c.find(name).Names[0] != name {
					t.Errorf("Parse(%q) set %q, no option's first name", args, name)
				}
			}
			return
		}
		if err.Error() == "" {
			t.Errorf("Parse(%q) error %+v has no text", args, err)
		}
		switch err.Kind {
		case Unknown:
			if len(err.Args) == 0 || err.Option != "" {
				t.Errorf("Parse(%q) Unknown error %+v: want arguments and no option", args, err)
			}
		case MissingValue, ExplicitValue, Repeated:
			if err.Option == "" || err.OptionNames == "" || c.find(err.Option) == nil {
				t.Errorf("Parse(%q) error %+v: want the option named", args, err)
			}
		default:
			t.Errorf("Parse(%q) error kind %d, want one of the four", args, err.Kind)
		}
	})
}
