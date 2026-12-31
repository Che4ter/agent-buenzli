package mixrefresh

import (
	"bytes"
	"context"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// noAppsString is why the option apps_path: of an umbrella is not read.
const noAppsString = "has an apps_path: that is not one plain string"

var (
	// appsPathOption and appsOption are the options of a project in both forms of a keyword list.
	appsPathOption = regexp.MustCompile(`\bapps_path:|\{\s*:apps_path\s*,`)
	appsOption     = regexp.MustCompile(`\bapps:|\{\s*:apps\s*,`)
	// placeOption is an option that says where Mix keeps its lock file, dependencies and builds, in both
	// forms; group 1 or 2 is the name.
	placeOption = regexp.MustCompile(`\b(lockfile|deps_path|build_path):|\{\s*:(lockfile|deps_path|build_path)\s*,`)
	// quotedOption is one of these names written as a quoted atom, in both forms; group 1 or 2 is the
	// name. The scanner blanks the quoted part, so it is matched in the text as written.
	quotedOption = regexp.MustCompile(`["'](apps_path|apps|lockfile|deps_path|build_path)["']:|\{\s*:["'](apps_path|apps|lockfile|deps_path|build_path)["']\s*,`)
	// appsPathLiteral is the option apps_path: with a plain string: no escape, no interpolation, no heredoc.
	appsPathLiteral = regexp.MustCompile(`^apps_path:\s+"([^"\\#\r\n]+)"`)
)

// pin is the one release tag of the :buenzli_elixir dependency of a project.
type pin struct {
	File    string // the mix.exs that holds it, slash-separated and relative to the project's folder
	Version string // the tag as written
	data    []byte // the text of File
	at      int    // where Version starts in data
}

// replace returns the text of p.File with the release tag to; no other byte changes.
func (p pin) replace(to string) []byte {
	return slices.Concat(p.data[:p.at], []byte(to), p.data[p.at+len(p.Version):])
}

// readPin finds the pin in the mix.exs of root and, in an umbrella, of its apps. found is false
// when none of them has the dependency. Every form but one dependency with one literal release tag
// is a *refresh.Refused, whose steps move the pin to the release tag to by hand; p is then the pin as far
// as it was read.
func readPin(ctx context.Context, files refreshplan.Files, to string) (p pin, found bool, err error) {
	names, err := mixFiles(ctx, files, to)
	if err != nil {
		return pin{}, false, err
	}
	if err := files.Fetch(ctx, names, setup.MaxFileBytes); err != nil {
		return pin{}, false, err
	}
	var holders []string // the file of each dependency
	for _, file := range names {
		data, _, err := readSource(ctx, files, file, to) // no text when it is not there
		if err != nil {
			return pin{}, false, err
		}
		raw, code := mixscan.Join(mixscan.Decode(data))
		for _, open := range mixscan.Dependencies(code) {
			holders = append(holders, file)
			if len(holders) > 1 {
				continue // refused below
			}
			from, end, reason := mixscan.Tag(raw, code, open)
			if reason != "" {
				return pin{}, false, refused(file, to, "the :buenzli_elixir dependency in %s %s", file, reason)
			}
			p = pin{File: file, Version: raw[from:end], data: data, at: fileOffset(data, raw, from)}
		}
	}
	if len(holders) > 1 {
		where := strings.Join(slices.Compact(holders), " and ")
		return pin{}, false, refused(where, to, "%d :buenzli_elixir dependencies, not one, in %s", len(holders), where)
	}
	if len(holders) == 0 {
		return pin{}, false, nil
	}
	if _, err := versions.Parse(p.Version); err != nil {
		return p, false, refused(p.File, to, "%s pins the tag %q, not a release", p.File, p.Version)
	}
	name, err := movedPlace(ctx, files, to)
	if err != nil {
		return pin{}, false, err
	}
	if name != "" {
		return p, false, refused(p.File, to, "%s has the option %s:, so Mix may work outside the temporary copy of the project", mixExs, name)
	}
	return p, true, nil
}

// movedPlace returns the option of the root's mix.exs that moves mix.lock, deps or _build, "" without one.
func movedPlace(ctx context.Context, files refreshplan.Files, to string) (string, error) {
	data, _, err := readSource(ctx, files, mixExs, to)
	if err != nil {
		return "", err
	}
	raw, code := mixscan.Join(mixscan.Decode(data))
	if m := placeOption.FindStringSubmatch(code); m != nil {
		return m[1] + m[2], nil
	}
	quoted := quotedOptions(raw, code)
	for _, name := range []string{"lockfile", "deps_path", "build_path"} {
		if quoted[name] {
			return name, nil
		}
	}
	return "", nil
}

// mixFiles returns the mix.exs of root and, in an umbrella, those its apps can have,
// slash-separated and relative to root.
func mixFiles(ctx context.Context, files refreshplan.Files, to string) ([]string, error) {
	data, _, err := readSource(ctx, files, mixExs, to) // no text when it is not there
	if err != nil {
		return nil, err
	}
	names := []string{mixExs}
	raw, code := mixscan.Join(mixscan.Decode(data))
	dir, umbrella, reason := appsDir(raw, code)
	if !umbrella {
		return names, nil
	}
	if reason != "" {
		return nil, refused(mixExs, to, "the umbrella in %s %s", mixExs, reason)
	}
	noFolder := refused(mixExs, to, "the apps_path: in %s names no folder in HEAD that can be read", mixExs)
	if !filepath.IsLocal(filepath.FromSlash(dir)) {
		return nil, noFolder
	}
	apps, found, err := files.List(ctx, path.Clean(filepath.ToSlash(dir)))
	if err != nil {
		return nil, unlinked(err, dir, to)
	}
	if !found {
		return nil, noFolder
	}
	for _, app := range apps {
		names = append(names, path.Join(dir, app, mixExs))
	}
	return names, nil
}

// appsDir returns the folder of the apps of an umbrella as written, or why the root's mix.exs does not
// say it in a form that is read. Mix takes every folder in it as an app only without the option
// apps: (umbrella_apps in lib/mix/lib/mix/project.ex, Elixir 1.20.5).
func appsDir(raw, code string) (dir string, umbrella bool, reason string) {
	options := appsPathOption.FindAllStringIndex(code, -1)
	quoted := quotedOptions(raw, code)
	if len(options) == 0 && !quoted["apps_path"] {
		return "", false, ""
	}
	if quoted["apps"] || appsOption.MatchString(code) {
		return "", true, "names its apps with apps:, which is not read"
	}
	if quoted["apps_path"] || len(options) > 1 {
		return "", true, noAppsString
	}
	at := options[0][0]
	value := appsPathLiteral.FindStringSubmatchIndex(raw[at:])
	if value == nil {
		return "", true, noAppsString
	}
	// nothing but blank code up to the end of the option
	if rest := strings.TrimLeft(code[at+value[1]:], " \t\n"); rest == "" || !strings.Contains(",]", rest[:1]) {
		return "", true, noAppsString
	}
	return raw[at+value[2] : at+value[3]], true, ""
}

// quotedOptions returns the names of quotedOption that are options in the text.
func quotedOptions(raw, code string) map[string]bool {
	names := map[string]bool{}
	for _, m := range quotedOption.FindAllStringSubmatchIndex(raw, -1) {
		if code[m[1]-1] == ' ' { // the ":" or "," is in a comment or a string
			continue
		}
		names[raw[max(m[2], m[4]):max(m[3], m[5])]] = true // the group that did not match is -1
	}
	return names
}

// fileOffset returns the byte of data that raw[at] was read from; raw is the text of data with "\n"
// for each "\r\n".
func fileOffset(data []byte, raw string, at int) int {
	start := 0
	for range strings.Count(raw[:at], "\n") {
		start += bytes.IndexByte(data[start:], '\n') + 1
	}
	return start + at - (strings.LastIndexByte(raw[:at], '\n') + 1)
}
