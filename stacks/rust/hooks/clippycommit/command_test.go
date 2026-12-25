package clippycommit

import (
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

func crate(name string, kinds ...string) cargoproj.Package {
	p := cargoproj.Package{ID: "path+file:///w/" + name + "#0.1.0", Name: name, Version: "0.1.0"}
	for _, k := range kinds {
		p.Targets = append(p.Targets, cargoproj.Target{Kinds: []string{k}})
	}
	return p
}

var commandCases = []struct {
	name      string
	pkgs      []cargoproj.Package
	wantArgs  []string
	wantHands string
}{
	{
		name: "binary only",
		pkgs: []cargoproj.Package{crate("cli", "bin", "test")},
		wantArgs: []string{"clippy", "--offline", "--locked", "--keep-going", "--message-format=json",
			"-p", "path+file:///w/cli#0.1.0", "--bins", "--tests", "--examples"},
		wantHands: "cargo clippy --locked -p cli@0.1.0 --bins --tests --examples",
	},
	{
		name: "binary and library",
		pkgs: []cargoproj.Package{crate("cli", "bin"), crate("app", "lib")},
		wantArgs: []string{"clippy", "--offline", "--locked", "--keep-going", "--message-format=json",
			"-p", "path+file:///w/cli#0.1.0", "-p", "path+file:///w/app#0.1.0", "--lib", "--bins", "--tests", "--examples"},
		wantHands: "cargo clippy --locked -p cli@0.1.0 -p app@0.1.0 --lib --bins --tests --examples",
	},
}

// Cargo before 1.77 prints ids that its -p does not take, and 1.75 refuses "path+" before a
// source with a name.
func TestSpec(t *testing.T) {
	for _, tc := range []struct{ name, id, want string }{
		{"new", "path+file:///w/app#0.1.0", "path+file:///w/app#0.1.0"},
		{"new, folder of another name", "path+file:///w/x y (z)#app@0.1.0", "path+file:///w/x y (z)#app@0.1.0"},
		{"old", "app 0.1.0 (path+file:///w/x%20y)", "file:///w/x%20y#app@0.1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := spec(tc.id); got != tc.want {
				t.Errorf("spec(%q) = %q, want %q", tc.id, got, tc.want)
			}
			if got := args([]cargoproj.Package{{ID: tc.id}}); !slices.Contains(got, tc.want) {
				t.Errorf("args() = %q, want %q in it", got, tc.want)
			}
		})
	}
}

func TestArgs(t *testing.T) {
	for _, tc := range commandCases {
		t.Run(tc.name, func(t *testing.T) {
			got := args(tc.pkgs)
			if !slices.Equal(got, tc.wantArgs) {
				t.Errorf("args() = %q, want %q", got, tc.wantArgs)
			}
			for _, a := range got {
				if a == "--all-targets" || a == "-D" {
					t.Errorf("args() holds %q", a)
				}
			}
		})
	}
}

func TestHandCommand(t *testing.T) {
	for _, tc := range commandCases {
		t.Run(tc.name, func(t *testing.T) {
			got := handCommand(tc.pkgs)
			if got != tc.wantHands {
				t.Errorf("handCommand() = %q, want %q", got, tc.wantHands)
			}
			for _, part := range []string{"--message-format", "path+file", "--offline"} {
				if strings.Contains(got, part) {
					t.Errorf("handCommand() = %q holds %q", got, part)
				}
			}
		})
	}
}
