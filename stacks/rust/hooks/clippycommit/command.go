package clippycommit

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// options is what every cargo call of the hook starts with.
var options = []string{"clippy", "--offline", "--locked", "--keep-going", "--message-format=json"}

// args is the arguments of the cargo call that checks pkgs, run in their workspace's folder. The
// packages are named by id, which stays one package when a dependency has the same name.
func args(pkgs []cargoproj.Package) []string {
	out := slices.Clone(options)
	for _, p := range pkgs {
		out = append(out, "-p", spec(p.ID))
	}
	return append(out, targetFlags(pkgs)...)
}

// workspaceArgs is the arguments of the cargo call that checks every package of m.
func workspaceArgs(m cargoproj.Metadata) []string {
	return append(append(slices.Clone(options), "--workspace"), targetFlags(m.Packages)...)
}

// workspaceCommand is handCommand for workspaceArgs.
func workspaceCommand(m cargoproj.Metadata) string {
	return "cargo clippy --locked --workspace " + strings.Join(targetFlags(m.Packages), " ")
}

// oldID is a package id as cargo 1.76 and older print it: name version (source).
var oldID = regexp.MustCompile(`^(\S+) (\S+) \((\S.*)\)$`)

// spec is the package id in the form that -p takes: an old one is source#name@version there, the
// source of a member without its "path+", which cargo 1.75 refuses there.
func spec(id string) string {
	if m := oldID.FindStringSubmatch(id); m != nil {
		return strings.TrimPrefix(m[3], "path+") + "#" + m[1] + "@" + m[2]
	}
	return id
}

// handCommand is the command a person or an agent runs to check what args checks, with readable
// package names, and the versions, since a dependency may have the same name. A run of it builds
// what the hook's next run then finds built.
func handCommand(pkgs []cargoproj.Package) string {
	words := []string{"cargo", "clippy", "--locked"}
	for _, p := range pkgs {
		name := p.Name
		if p.Version != "" {
			name += "@" + p.Version
		}
		words = append(words, "-p", name)
	}
	return strings.Join(append(words, targetFlags(pkgs)...), " ")
}

// targetFlags selects the targets to check. --lib fails when no package has a library; the others
// are accepted without a target of their kind. Not --all-targets: benches may need nightly.
func targetFlags(pkgs []cargoproj.Package) []string {
	flags := []string{"--bins", "--tests", "--examples"}
	if slices.ContainsFunc(pkgs, cargoproj.Package.HasLib) {
		flags = slices.Insert(flags, 0, "--lib")
	}
	return flags
}
