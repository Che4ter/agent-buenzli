// Command buenzli is the agent-buenzli binary.
package main

import (
	"os"

	"github.com/Che4ter/agent-buenzli/core/go/cli"
	"github.com/Che4ter/agent-buenzli/core/go/digest"
	"github.com/Che4ter/agent-buenzli/core/go/dispatch"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/instlog"
	"github.com/Che4ter/agent-buenzli/core/go/pathrules"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/credochanged"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/flowreminder"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/setupcheck"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/specresolve"
)

// Every handler and stack detector dispatch.json may name is registered here (the golden cases' test.* handlers are
// added by main_goldentest.go in the goldentest build only).
func init() {
	dispatch.Register("core.path_rules", pathrules.Handle)
	dispatch.Register("core.digest", digest.Handle)
	dispatch.Register("core.digest_bundled", digest.HandleBundled)
	dispatch.Register("core.instlog", instlog.Handle)
	dispatch.Register("core.spec_phase", speccheck.Handle)
	dispatch.Register("core.setup_check", setup.Handle)
	dispatch.Register("elixir.credo_changed", credochanged.Handle)
	dispatch.Register("elixir.flow_reminder", flowreminder.Handle)
	// Setup detectors of the core items (core/stack.toml [[setup]]).
	setup.RegisterCore()
	setupcheck.RegisterDetectors()
	setup.RegisterPinnedVersion("elixir", setupcheck.PinnedVersion)
	// Stack detectors (stack.toml `detect`): a stack's hooks run only where its detector finds a root.
	stacks.Register("elixir.mix_root", setupcheck.MixRoot)
	fetchrules.RegisterInit("elixir", setupcheck.InitPart)
	// fetch-rules' umbrella warning reads mix.exs through the Elixir stack's one reader (core imports no stack).
	fetchrules.IsUmbrella = mixscan.UmbrellaFile
	// `buenzli spec-check` (no dispatch.json at hand): a resolver registered with its stack's detector name;
	// the CLI builds the stack definitions from these (pinned to stacks/elixir/stack.toml by a test).
	speccheck.RegisterResolver("elixir", specresolve.Detector, specresolve.New())
}

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
