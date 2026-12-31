// Buenzli is the agent-buenzli binary.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Che4ter/agent-buenzli/core/go/cli"
	"github.com/Che4ter/agent-buenzli/core/go/digest"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/instlog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pathrules"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/sessionreset"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/Che4ter/agent-buenzli/stacks/android/hooks/gradleproj"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/credochanged"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/flowreminder"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrefresh"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/setupcheck"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/specresolve"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/golayout"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/staticcheckcommit"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/vetchanged"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/clippycommit"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/denycommit"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/fmtchanged"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/lintsetup"
)

// main is the one root context of the binary: Ctrl-C or SIGTERM cancels it, which ends a running
// git or Credo child through its timeout path. The first signal also stops the relay, so a second
// signal gets the default action and ends the binary at once (a handler that ignores ctx cannot
// hold it).
func main() {
	w := wire()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	code := w.Main(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop() // os.Exit runs no deferred call
	os.Exit(code)
}

// wire plugs the binary together, before the first command runs. Core imports no stack, so every
// stack package reaches core through the Wiring built here: every handler dispatch.json may name,
// the stack detectors, the stacks' setup detectors, pinned-version reader, pin mover, init part, umbrella
// reader and spec resolver. The goldentest build adds the golden cases' test.* handlers and
// detectors and a shorter setup deadline (main_goldentest.go); the release build adds nothing
// (main_release.go).
func wire() cli.Wiring {
	w := cli.Wiring{
		Handlers: map[string]model.Handler{
			"core.path_rules":       pathrules.Handle,
			"core.digest":           digest.Handle,
			"core.digest_bundled":   digest.HandleBundled,
			"core.instlog":          instlog.Handle,
			"core.reported_reset":   sessionreset.Handle,
			"elixir.credo_changed":  credochanged.Handler(),
			"elixir.flow_reminder":  flowreminder.Handle,
			"go.vet_changed":        vetchanged.Handler(),
			"go.staticcheck_commit": staticcheckcommit.Handler(),
			"rust.fmt_changed":      fmtchanged.Handler(),
			"rust.clippy_commit":    clippycommit.Handler(),
			"rust.deny_commit":      denycommit.Handler(),
		},
		// Stack detectors (stack.toml `detect`): a stack's hooks run only where its detector finds a root.
		StackDetectors: map[string]stacks.Detector{
			"android.project_root": gradleproj.ProjectRoot,
			"elixir.mix_root":      setupcheck.MixRoot,
			"go.module_root":       golayout.ModuleRoot,
			"rust.package_root":    cargoproj.PackageRoot,
		},
		// Setup detectors of the stacks' items (the core items' detectors are built into package setup).
		SetupDetectors: setupDetectors(setupcheck.Detectors(), golayout.Detectors(), staticcheckcommit.Detectors(), lintsetup.Detectors()),
		PinnedVersions: map[string]func(root string) (string, error){"elixir": setupcheck.PinnedVersion},
		PinRefreshes:   map[string]func(context.Context, setup.Probe, string) (setup.Refresh, bool){"elixir": setupcheck.PinRefresh},
		Movers:         map[string]refresh.Mover{"elixir": mixrefresh.Mover{}},
		Inits:          map[string]fetchrules.InitFunc{"elixir": setupcheck.InitPart, "go": golayout.InitPart, "rust": lintsetup.Init},
		// fetch-rules' umbrella warning reads mix.exs through the Elixir stack's one reader.
		UmbrellaReader: mixscan.UmbrellaFile,
		// a stack's resolver with its stack's detector name (pinned to stacks/elixir/stack.toml by a
		// test); `buenzli spec-check` (no dispatch.json at hand) builds its stack definitions from these
		Resolvers: []speccheck.StackResolver{{Stack: "elixir", Detect: specresolve.Detector, Resolver: specresolve.New()}},
	}
	wireTestHooks(&w)
	// The two handlers built from tables take them after the goldentest additions.
	o := setupOptions()
	o.Detectors, o.PinnedVersions, o.PinRefreshes = w.SetupDetectors, w.PinnedVersions, w.PinRefreshes
	o.RefreshRefusal = refresh.Options{Movers: w.Movers}.Refusal
	w.Handlers["core.setup_check"] = setup.Handler(o)
	w.Handlers["core.spec_phase"] = speccheck.NewHandler(w.StackDetectors, w.Resolvers)
	return w
}

// setupDetectors merges the stacks' setup detector maps; their names are namespaced by stack, so
// a repeated name is a wiring bug and panics at start-up.
func setupDetectors(maps ...map[string]setup.Detector) map[string]setup.Detector {
	out := map[string]setup.Detector{}
	for _, m := range maps {
		for name, d := range m {
			if _, dup := out[name]; dup {
				panic("setup detector wired twice: " + name)
			}
			out[name] = d
		}
	}
	return out
}
