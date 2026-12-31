package mixrefresh

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// lockEntry is one line of a mix.lock: Mix writes "%{", then one line `  "app": {...},` per
// dependency, then "}" (Mix.Dep.Lock.write/2, lib/mix/lib/mix/dep/lock.ex, Elixir 1.20.5).
var lockEntry = regexp.MustCompile(`^  "([^"\\]+)": \{`)

// readLock reads the mix.lock in files: the text of each entry by the name of its dependency. A
// missing file and one of another shape are a *refresh.Refused.
func readLock(ctx context.Context, files refreshplan.Files, to string) (map[string]string, error) {
	data, found, err := readSource(ctx, files, mixLock, to)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refused(mixExs, to, "%s is not in HEAD", mixLock)
	}
	unread := refused(mixExs, to, "%s is not written as Mix writes it, one entry per line", mixLock)
	lines := mixscan.Decode(data)
	last := len(lines) - 1
	if last < 1 || lines[0].Raw != "%{" || lines[last].Raw != "}" {
		return nil, unread
	}
	entries := map[string]string{}
	for _, line := range lines[1:last] {
		m := lockEntry.FindStringSubmatchIndex(line.Raw)
		if m == nil {
			return nil, unread
		}
		value := m[1] - 1 // its "{"
		end, ok := mixscan.CloseOf(line.Code, value)
		if !ok || strings.TrimPrefix(line.Raw[end:], ",") != "" {
			return nil, unread
		}
		name := line.Raw[m[2]:m[3]]
		if _, twice := entries[name]; twice {
			return nil, unread
		}
		entries[name] = line.Raw[value:end]
	}
	return entries, nil
}

// compareLocks is a *refresh.Refused that names the entries of a mix.lock, beside the one of
// :buenzli_elixir, that before and after do not share.
func compareLocks(before, after map[string]string, to string) error {
	var differ []string
	for name, value := range before {
		if after[name] != value { // no value is empty
			differ = append(differ, name)
		}
	}
	for name := range after {
		if _, found := before[name]; !found {
			differ = append(differ, name)
		}
	}
	differ = slices.DeleteFunc(differ, func(name string) bool { return name == mixscan.Dependency })
	if len(differ) == 0 {
		return nil
	}
	slices.Sort(differ)
	return refused(mixExs, to, "the update of %s changes other entries of %s: %s", mixscan.Dependency, mixLock, strings.Join(differ, ", "))
}
