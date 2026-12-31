package setupcheck

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
)

// initBody is what --init writes below `stacks`: every rule file arrives by itself, so only the
// modules are named (TestInitBodyNamesEveryModule).
const initBody = `# The opt-in rule files; of the two pubsub modules a project takes exactly one. Each is described in
# deps/buenzli_elixir/stacks/elixir/modules/README.md.
# "accessibility", "gen-auth-exceptions", "i18n", "oban", "pubsub-payload", "pubsub-ping-reread"
[modules]
elixir = []
`

// InitPart is the Elixir contributor of `buenzli fetch-rules --init`: present when root is a Mix
// root, an umbrella included. A project that pins a version which does not read what --init writes is
// an error.
func InitPart(ctx context.Context, root string, _ []string) (fetchrules.InitPart, bool, error) {
	mixRoot, err := MixRoot(ctx, root, root)
	if err != nil || mixRoot == "" || mixRoot != root {
		return fetchrules.InitPart{}, false, err
	}
	part := fetchrules.InitPart{Stack: "elixir", Body: initBody}
	if part.Pin, err = PinnedVersion(root); err != nil {
		part.Notes = []string{fmt.Sprintf("elixir: cannot read the pinned version (%v); what only newer versions accept is not written", err)}
	}
	if elixirlist.NeedsList(part.Pin) {
		return fetchrules.InitPart{}, false, fmt.Errorf("%s pins %s, which does not read the buenzli.toml that this version writes: move the tag of `buenzli_elixir` in mix.exs to the newest release and run `mix deps.update buenzli_elixir` first", filepath.Join(root, "mix.lock"), part.Pin)
	}
	return part, true, nil
}
