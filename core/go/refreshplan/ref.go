package refreshplan

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// maxRefLines bounds the lines of a buenzli.toml that are tried as its `ref` line (policy): each
// try parses the file again.
const maxRefLines = 8

// refPin is the `ref` of the buenzli.toml in files; found is false for a project without one, whose
// stack pins the playbook elsewhere. to is the release tag the pin is to move to.
func refPin(ctx context.Context, files Files, to string) (pin Pin, found bool, err error) {
	pin.File = projconfig.Name
	data, found, err := files.Read(ctx, projconfig.Name, projconfig.MaxBytes)
	var other *NotFileError
	if errors.As(err, &other) { // a link could lead to the user's working tree
		pin.Refused = &Refused{Reason: projconfig.Name + " is not a regular file in HEAD", Steps: RefSteps(to)}
		return pin, true, nil
	}
	if err != nil || !found {
		return Pin{}, false, err
	}
	parsed, err := projconfig.Parse(data)
	if err != nil {
		return Pin{}, false, err
	}
	cfg, err := elixirlist.Validate(parsed)
	if err != nil || cfg.Ref == "" {
		return Pin{}, false, err
	}
	pin.Version = cfg.Ref
	if _, err := versions.Parse(cfg.Ref); err != nil {
		pin.Refused = &Refused{
			Reason: fmt.Sprintf("%s pins the commit or branch %q, not a release", projconfig.Name, cfg.Ref),
			Steps:  RefSteps(to),
		}
		return pin, true, nil
	}
	if _, err := EditRef(data, to); err != nil && !errors.As(err, &pin.Refused) {
		return Pin{}, false, err
	}
	return pin, true, nil
}

// RefSteps is the move of a `ref` to the release tag to, by hand.
func RefSteps(to string) []string {
	return []string{
		fmt.Sprintf("set ref = %q in %s", to, projconfig.Name),
		"run `buenzli fetch-rules --root .`",
		"commit " + projconfig.Name + " and .claude/rules/",
	}
}

// EditRef returns data, the text of a buenzli.toml, with the value of its top-level `ref`
// replaced by to; no other byte changes. The answer is proven by parsing it again: it holds what
// data holds except `ref`. A text where no single line can be edited that way is a *Refused.
func EditRef(data []byte, to string) ([]byte, error) {
	var before map[string]any
	if _, err := tomlfile.Decode(string(data), &before); err != nil {
		return nil, fmt.Errorf("read %s: %w", projconfig.Name, err)
	}
	refused := func(reason string) error {
		return &Refused{Reason: projconfig.Name + reason, Steps: RefSteps(to)}
	}
	old, ok := before["ref"].(string)
	if !ok {
		return nil, refused(" has no top-level `ref` with a string value")
	}
	line := regexp.MustCompile(`(?m)^\x{FEFF}?[ \t]*ref[ \t]*=[ \t]*["'](` + regexp.QuoteMeta(old) + `)["']`)
	found := line.FindAllSubmatchIndex(data, maxRefLines+1)
	if len(found) > maxRefLines {
		return nil, refused(fmt.Sprintf(" has more than %d lines that look like its `ref` line", maxRefLines))
	}
	before["ref"] = to
	for _, m := range found {
		// m[2]:m[3] is the value
		edited := slices.Concat(data[:m[2]], []byte(to), data[m[3]:])
		var after map[string]any
		if _, err := tomlfile.Decode(string(edited), &after); err == nil && reflect.DeepEqual(before, after) {
			return edited, nil
		}
	}
	return nil, refused(": `ref` is not written as one line `ref = \"<version>\"`")
}
