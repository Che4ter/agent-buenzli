package clippycommit

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// withWorkspace runs Clippy once more, on the whole workspace of u, in the time that alone, the run
// on the packages of u, left; the zero answer when nothing needs it. It is the build of the
// project's own gate, so the features are the ones that the project compiles with, and cargo finds
// built what the gate or an earlier run built. It notes the packages without a changed file that use
// one of u and do not compile, or that were not built.
func (r *run) withWorkspace(ctx context.Context, u unit, alone answer) answer {
	if !alone.res.finished || len(u.meta.Packages) == len(u.pkgs) {
		return answer{}
	}
	var from []cargoproj.Package // the changed packages that others may no longer compile with
	open := false                // a package was not fully built alone
	for _, p := range u.pkgs {
		if f, broken := alone.broken[p.ID]; broken && isConfig(f) {
			return answer{} // it stops every package
		}
		open = open || !r.settled(p, alone)
		if slices.ContainsFunc(u.files, func(file string) bool { return ofLibrary(u.meta, p, file) }) {
			from = append(from, p)
		}
	}
	users := slices.DeleteFunc(usersOf(u.meta, from), func(d cargoproj.Package) bool {
		return slices.ContainsFunc(u.pkgs, func(p cargoproj.Package) bool { return p.ID == d.ID })
	})
	// What a compile error stopped may build with the features that the other members switch on.
	if len(users) == 0 && (!open || len(alone.broken) == 0) {
		return answer{}
	}
	both := r.clippy(ctx, u, workspaceArgs(u.meta))
	r.tellUsers(ctx, u, from, users, alone, both)
	return both
}

// settled reports whether the run a tells all about the package p: every target of it was built.
func (r *run) settled(p cargoproj.Package, a answer) bool {
	if _, broken := a.broken[p.ID]; broken {
		return false
	}
	missing, _ := r.unbuilt(p, a.res, a.stopped)
	return len(missing) == 0 || a.res.success
}

// tellUsers notes what the run a on the workspace tells about users, the packages that use one of
// from. An error without a place, such as the linker's, one in Clippy's configuration and a build
// script that fails are no compile error of the package: it was not built. Which packages were not
// built is told once for the same changed packages and reason, without those that use a package
// whose compile error is told: that is why they were not built.
func (r *run) tellUsers(ctx context.Context, u unit, from, users []cargoproj.Package, alone, a answer) {
	late := a.outcome == "" || a.outcome == "timeout"
	var open, broken []cargoproj.Package
	for _, p := range users {
		f, isBroken := a.res.broken[p.ID]
		switch {
		case isBroken && len(f.Places) > 0 && !isConfig(f):
			broken = append(broken, p)
			r.breaksTogether(ctx, u, p, f)
		case isBroken || !r.settled(p, a):
			open = append(open, p)
		}
	}
	if !late {
		told := a // the run whose errors in the changed packages are told
		if !a.res.finished {
			told = alone
		}
		reasons := slices.Clone(broken)
		for _, p := range u.pkgs {
			if _, isBroken := told.broken[p.ID]; isBroken {
				reasons = append(reasons, p)
			}
		}
		explained := usersOf(u.meta, reasons)
		open = slices.DeleteFunc(open, func(p cargoproj.Package) bool {
			return slices.ContainsFunc(explained, func(e cargoproj.Package) bool { return e.ID == p.ID })
		})
	}
	if len(open) > 0 {
		reason := usersNotBuilt
		if late {
			reason = usersLate
		}
		r.skipped = r.note(ctx, r.skipped, u.meta.Root, reason, strings.Join(names(from), ", "), r.usersLine(u.meta, names(open), late))
	}
	cargoproj.LogEvent(ctx, hookName, map[string]any{"workspace": u.meta.Root, "step": "workspace", "outcome": cmp.Or(a.outcome, "timeout"), "users": len(users),
		"broken": len(broken), "not_built": len(open), "code": a.out.Code, "seconds": a.seconds})
}

// names is the names of pkgs, fit for a message.
func names(pkgs []cargoproj.Package) []string {
	out := make([]string, len(pkgs))
	for i, p := range pkgs {
		out[i] = cargoproj.OneLine(p.Name, maxName)
	}
	return out
}

// breaksTogether notes the compile error f of p in a build of the whole workspace of u. The key
// holds the error, since a later commit may break the same package in another way.
func (r *run) breaksTogether(ctx context.Context, u unit, p cargoproj.Package, f finding) {
	text := cargoproj.OneLine(p.Name, maxName) + " (" + r.compileError(u, f) + ")"
	r.packages[brokenTogether] = r.note(ctx, r.packages[brokenTogether], u.meta.Root, brokenTogether, p.Name+": "+f.Text, text)
}

// usersOf is the packages of m that use one of from, directly or through others, in the order of m.
// A package that only its tests use from is one, but what uses that package is not.
func usersOf(m cargoproj.Metadata, from []cargoproj.Package) []cargoproj.Package {
	reached := map[string]bool{} // by folder: what is built with it may not compile
	for _, p := range from {
		reached[filepath.Dir(p.Manifest)] = true
	}
	users := make([]bool, len(m.Packages))
	for grew := true; grew; {
		grew = false
		for i, p := range m.Packages {
			dir := filepath.Dir(p.Manifest)
			if slices.ContainsFunc(p.DependsOn, func(d string) bool { return reached[d] }) {
				users[i] = true
				if !reached[dir] {
					reached[dir], grew = true, true
				}
			}
		}
	}
	var out []cargoproj.Package
	for i, p := range m.Packages {
		if users[i] || slices.ContainsFunc(p.TestsDependOn, func(d string) bool { return reached[d] }) {
			out = append(out, p)
		}
	}
	return out
}

// ofLibrary reports whether the file belongs to the package p of m and may be part of its library or
// build script, as far as the folders of its targets tell: the innermost one that holds the file
// counts. A file below none of them may be a module of any.
func ofLibrary(m cargoproj.Metadata, p cargoproj.Package, file string) bool {
	if !p.HasLib() || !owns(m, p, file) {
		return false
	}
	file = realPath(file)
	library, innermost := true, -1
	for _, t := range p.Targets {
		root := realPath(t.SrcPath)
		dir := filepath.Dir(root)
		own := !slices.ContainsFunc(t.Kinds, func(k string) bool { return k == "bin" || k == "example" || k == "test" || k == "bench" })
		if root == file {
			return own
		}
		if !fileio.Within(dir, file) || len(dir) < innermost {
			continue
		}
		library = own || len(dir) == innermost && library
		innermost = len(dir)
	}
	return library
}

// owns reports whether p is the innermost package of m that holds the file.
func owns(m cargoproj.Metadata, p cargoproj.Package, file string) bool {
	file = realPath(file)
	dir := realPath(filepath.Dir(p.Manifest))
	return fileio.Within(dir, file) && !slices.ContainsFunc(m.Packages, func(q cargoproj.Package) bool {
		inner := realPath(filepath.Dir(q.Manifest))
		return len(inner) > len(dir) && fileio.Within(inner, file)
	})
}
