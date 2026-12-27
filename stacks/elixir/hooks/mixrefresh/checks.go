package mixrefresh

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// exampleName is the package's Credo config that a project copies.
const exampleName = "config.credo.exs.example"

var (
	// exampleCheck is an entry of the example: `{Module.concat(g, Name)`.
	exampleCheck = regexp.MustCompile(`(?m)^\s*\{Module\.concat\(g, ([A-Z]\w*)\)`)
	word         = regexp.MustCompile(`\w+`)
)

// unknownChecks returns the checks of the example config that no config of the project names, in
// code or in a comment, sorted. It returns none where no config uses the package, and where one
// reads the example itself.
func unknownChecks(example string, configs []string) []string {
	text := strings.Join(configs, "\n")
	if !strings.Contains(text, "Buenzli.Credo") {
		return nil
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.Contains(line, exampleName) && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			return nil
		}
	}
	named := map[string]bool{}
	for _, name := range word.FindAllString(text, -1) {
		named[name] = true
	}
	var out []string
	for _, m := range exampleCheck.FindAllStringSubmatch(example, -1) {
		if !named[m[1]] {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// checksNote names the checks of the new version's example config that the project at root does not
// know. pinFile is the mix.exs that holds the pin; each app of an umbrella can have a config of its
// own. ok is false when there is nothing to say.
func checksNote(ctx context.Context, root, pinFile string) (note refresh.Note, ok bool) {
	unknown := refresh.Note{Text: "Whether a Credo config lacks checks of " + exampleName + " is not known"}
	dirs := []string{".", path.Dir(pinFile)}
	if apps := mixscan.AppsDir(mixscan.Lines(ctx, filepath.Join(root, "mix.exs"))); apps != "" {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(apps)))
		if err != nil {
			unknown.Err = err
			return unknown, true
		}
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, path.Join(apps, e.Name()))
			}
		}
	}
	slices.Sort(dirs)
	var configs, read []string
	for _, dir := range slices.Compact(dirs) {
		for _, name := range []string{".credo.exs", "config/.credo.exs"} {
			file := filepath.Join(root, filepath.FromSlash(path.Join(dir, name)))
			data, err := mixscan.ReadCapped(file)
			if fileio.IsNotExist(err, file) {
				continue
			}
			if err != nil {
				unknown.Err = err
				return unknown, true
			}
			configs = append(configs, string(data))
			read = append(read, path.Join(dir, name))
		}
	}
	file := filepath.Join(root, "deps", mixscan.Dependency, "stacks", "elixir", "checks", exampleName)
	example, err := mixscan.ReadCapped(file)
	if fileio.IsNotExist(err, file) {
		return refresh.Note{}, false // a version without the example at this place
	}
	if err != nil {
		unknown.Err = err
		return unknown, true
	}
	names := unknownChecks(string(example), configs)
	if names == nil {
		return refresh.Note{}, false
	}
	verb := " do not name: "
	if len(read) == 1 {
		verb = " does not name: "
	}
	return refresh.Note{Text: "Checks in " + exampleName + " that " + strings.Join(read, ", ") + verb + strings.Join(names, ", ") +
		". Add them, or name each in a comment with the reason. Rows whose parameters changed: see the CHANGELOG"}, true
}
