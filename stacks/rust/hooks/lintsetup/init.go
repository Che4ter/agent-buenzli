package lintsetup

import (
	"context"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
)

// Init is the Rust part of `buenzli fetch-rules --init`, present when "rust" was requested with
// --stack. It writes nothing beside the stack and names the modules that can be added; the default
// code globs reach every source folder of a package.
func Init(_ context.Context, _ string, requested []string) (fetchrules.InitPart, bool, error) {
	if !slices.Contains(requested, "rust") {
		return fetchrules.InitPart{}, false, nil
	}
	note := `rust: modules are opt-in; add those that fit under [modules] in buenzli.toml: rust = ["library", "cli", "async", "http-client", "desktop", "gui-iced"]`
	return fetchrules.InitPart{Stack: "rust", Notes: []string{note}}, true, nil
}
