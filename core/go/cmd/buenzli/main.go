// Buenzli is the agent-buenzli binary.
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

func main() {
	wire()
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// wire plugs the binary together, once, before the first command runs. Core imports no stack, so
// every stack package reaches core through a Register seam here: every handler dispatch.json may
// name, the stack detectors, the Elixir setup detectors, pinned-version reader, init part, umbrella
// reader and spec resolver. The goldentest build adds the golden cases' test.* handlers and
// detectors and a shorter setup deadline (main_goldentest.go); the release build adds nothing
// (main_release.go).
func wire() {
	dispatch.Register("core.path_rules", pathrules.Handle)
	dispatch.Register("core.digest", digest.Handle)
	dispatch.Register("core.digest_bundled", digest.HandleBundled)
	dispatch.Register("core.instlog", instlog.Handle)
	dispatch.Register("core.spec_phase", speccheck.Handle)
	dispatch.Register("core.setup_check", setup.Handler(setupOptions()))
	dispatch.Register("elixir.credo_changed", credochanged.Handle)
	dispatch.Register("elixir.flow_reminder", flowreminder.Handle)
	// Setup detectors of the Elixir items (the core items' detectors are built into package setup).
	setupcheck.RegisterDetectors()
	setup.RegisterPinnedVersion("elixir", setupcheck.PinnedVersion)
	// Stack detectors (stack.toml `detect`): a stack's hooks run only where its detector finds a root.
	stacks.Register("elixir.mix_root", setupcheck.MixRoot)
	fetchrules.RegisterInit("elixir", setupcheck.InitPart)
	// fetch-rules' umbrella warning reads mix.exs through the Elixir stack's one reader.
	fetchrules.RegisterUmbrellaReader(mixscan.UmbrellaFile)
	// `buenzli spec-check` (no dispatch.json at hand): a resolver registered with its stack's detector name;
	// the CLI builds the stack definitions from these (pinned to stacks/elixir/stack.toml by a test).
	speccheck.RegisterResolver("elixir", specresolve.Detector, specresolve.New())
	wireTestHooks()
}
