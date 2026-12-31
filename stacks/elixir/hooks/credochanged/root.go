package credochanged

import (
	"context"
	"path/filepath"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// findRoot is the folder where the project runs Credo for the file at path, or "": the nearest Mix
// project above it (a mix.exs and a lib folder), and for an app of an umbrella the nearest of the
// app and the umbrella roots around it whose mix.exs lists the package, else the nearest that lists
// Credo. The adopt skill sets an umbrella up in its root; a project may do it in each app.
func findRoot(ctx context.Context, path string) string {
	near := ""
	for d := filepath.Dir(path); filepath.Dir(d) != d; d = filepath.Dir(d) { // the filesystem root is never a Mix root
		if fileio.IsFile(filepath.Join(d, "mix.exs")) && fileio.IsDir(filepath.Join(d, "lib")) {
			near = d
			break
		}
	}
	if near == "" {
		return ""
	}
	withCredo := ""
	for d := near; filepath.Dir(d) != d; d = filepath.Dir(d) {
		mix := filepath.Join(d, "mix.exs")
		if !fileio.IsFile(mix) {
			continue
		}
		lines := mixscan.Lines(ctx, mix)
		if d != near && !holdsApp(lines, d, near) {
			continue
		}
		_, code := mixscan.Join(lines)
		if len(mixscan.Dependencies(code)) > 0 {
			return d
		}
		if withCredo == "" && mixscan.HasCredo(code) {
			withCredo = d
		}
	}
	if withCredo != "" {
		return withCredo
	}
	return near
}

// holdsApp reports that lines, the mix.exs of the folder dir, make it an umbrella whose apps folder
// holds app.
func holdsApp(lines []mixscan.Line, dir, app string) bool {
	apps := mixscan.AppsDir(lines)
	if apps == "" {
		return false
	}
	rel, ok := project.Rel(filepath.Join(dir, filepath.FromSlash(apps)), app)
	return ok && rel != "."
}

// generated reports whether the file is code that a tool put there: below a node_modules folder, or
// below deps, _build, .elixir_ls or priv/static of a Mix project. Only the folders below top, the
// project root, count; all without one.
func generated(top, file string) bool {
	for d := filepath.Dir(file); d != top && filepath.Dir(d) != d; d = filepath.Dir(d) {
		owner := filepath.Dir(d)
		switch filepath.Base(d) {
		case "node_modules":
			return true
		case "deps", "_build", ".elixir_ls":
		case "static":
			if filepath.Base(owner) != "priv" {
				continue
			}
			owner = filepath.Dir(owner)
		default:
			continue
		}
		if fileio.IsFile(filepath.Join(owner, "mix.exs")) {
			return true
		}
	}
	return false
}
