package setupcheck

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// The setup detectors of the Elixir items (stacks/elixir/stack.toml [[setup]]). Each answers for the
// Mix root of the session; they only read and fail open (rule INPUT-01: an error is returned, the hook
// logs it and skips the item). Sizes (rule INPUT-03): mix.lock and the checkout's mix.exs are read up to
// setup.MaxFileBytes.

// Detectors are the detectors by their `detect` names, for the binary's wiring
// (setup.Options.Detectors).
func Detectors() map[string]setup.Detector {
	return map[string]setup.Detector{
		"elixir.package":       detectPackage,
		"elixir.config":        detectConfig,
		"elixir.rules":         detectRules,
		"elixir.version":       detectVersion,
		"elixir.rules_refresh": detectRulesRefresh,
		"elixir.ci":            detectCI,
	}
}

// itemRoot is the Mix root of the probe, "" when there is none (or its mix.exs cannot be read: no
// item then, nothing is guessed). The error is a stat error MixRoot could not get past.
func itemRoot(ctx context.Context, p setup.Probe) (string, error) {
	root, err := MixRoot(ctx, p.Start, p.Top)
	if err != nil || root == "" || !readable(ctx, filepath.Join(root, "mix.exs")) {
		return "", err
	}
	return root, nil
}

// applies is the root of an item that has something to say: a Mix root that is not a hand-copy project.
// The answer is computed once per setup run and shared by the detectors (setup.Probe.Memo).
func applies(ctx context.Context, p setup.Probe) (string, error) {
	v, err := p.Memo("elixir.applies\x00"+p.Start+"\x00"+p.Top, func() (any, error) {
		root, err := itemRoot(ctx, p)
		if err != nil || root == "" || handCopy(ctx, p, root) {
			return "", err
		}
		return root, nil
	})
	root, _ := v.(string)
	return root, err
}

// generated is generatedElixir(root), once per setup run.
func generated(ctx context.Context, p setup.Probe, root string) bool {
	v, _ := p.Memo("elixir.generated\x00"+root, func() (any, error) { return generatedElixir(ctx, root), nil })
	return v.(bool)
}

// detectPackage: no {:buenzli_elixir tuple in the root mix.exs or an app's mix.exs.
func detectPackage(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, err := applies(ctx, p)
	if root == "" {
		return setup.Result{}, err
	}
	return setup.Result{Missing: !hasDependency(ctx, root), Root: root}, nil
}

// detectCI: the shared CI-command check (core.ci_command logic), silent where the other Elixir items are.
func detectCI(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, err := applies(ctx, p)
	if root == "" {
		return setup.Result{}, err
	}
	return setup.CICommand(ctx, p)
}

// detectConfig: no buenzli.toml at the Mix root.
func detectConfig(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, err := applies(ctx, p)
	if root == "" {
		return setup.Result{}, err
	}
	cfg := filepath.Join(root, projconfig.Name)
	if _, err := os.Stat(cfg); fileio.IsNotExist(err, cfg) {
		return setup.Result{Missing: true, Root: root}, nil
	} else if err != nil {
		return setup.Result{}, err
	}
	return setup.Result{Root: root}, nil
}

// detectRules: no generated Elixir rule file, or no glob-table.json (the table alone does not prove
// the Elixir files exist: mix buenzli.rules_sync also writes it for the core rules).
func detectRules(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, err := applies(ctx, p)
	if root == "" {
		return setup.Result{}, err
	}
	missing := !generated(ctx, p, root) || !fileio.IsFile(filepath.Join(root, ".claude", "rules", "glob-table.json"))
	return setup.Result{Missing: missing, Root: root}, nil
}

var (
	mixVersion  = regexp.MustCompile(`(?m)^\s*@version\s+"([^"]*)"`)
	checkoutRel = filepath.Join(mixscan.Dependency, "stacks", "elixir", "checks", "mix.exs")
)

// pinned is the version a project pins and where it was read.
type pinned struct {
	Version string // "" when none can be read
	FromTag bool   // the tag: of the mix.lock entry, not the @version of the checkout
}

// PinnedVersion is the version the project at root pins, "" when none can be read: the tag of the
// mix.lock entry, else (a sha or branch pin) the @version of the checkout in the deps folder.
func PinnedVersion(root string) (string, error) {
	pin, err := readPin(root)
	return pin.Version, err
}

// readPin reads the version the project pins: the tag of the mix.lock entry, else (a sha or branch
// pin, how 0.4 consumers pin) the @version of the checkout in the deps folder (MIX_DEPS_PATH
// honoured).
func readPin(root string) (pinned, error) {
	lockPath := filepath.Join(root, "mix.lock")
	lock, err := mixscan.ReadCapped(lockPath)
	switch {
	case err == nil:
		if tag := mixscan.LockedTag(lock); tag != "" {
			return pinned{Version: tag, FromTag: true}, nil
		}
	case !fileio.IsNotExist(err, lockPath):
		return pinned{}, err
	}
	deps := os.Getenv("MIX_DEPS_PATH")
	if deps == "" {
		deps = "deps"
	}
	if !filepath.IsAbs(deps) {
		deps = filepath.Join(root, deps)
	}
	checkout := filepath.Join(deps, checkoutRel)
	data, err := mixscan.ReadCapped(checkout)
	if fileio.IsNotExist(err, checkout) {
		return pinned{}, nil
	}
	if err != nil {
		return pinned{}, err
	}
	if m := mixVersion.FindSubmatch(data); m != nil {
		return pinned{Version: string(m[1])}, nil
	}
	return pinned{}, nil
}

// versionPin is the pin of the project at root and where it lies against the supported range; root
// is "" where the Elixir items have nothing to say, and for a pin that is not a version (a tag like
// "nightly") or cannot be read.
func versionPin(ctx context.Context, p setup.Probe) (root string, pin pinned, check versions.Verdict, err error) {
	root, err = applies(ctx, p)
	if root == "" {
		return "", pinned{}, 0, err
	}
	pin, err = readPin(root)
	if err != nil || pin.Version == "" {
		return "", pinned{}, 0, err
	}
	v, err := versions.Parse(pin.Version)
	if err != nil {
		return "", pinned{}, 0, nil
	}
	return root, pin, versions.Check(v), nil
}

// refreshPin is setup.Probe.Refresh for the pin at root. Only a lock tag is a pin `buenzli refresh`
// moves, so a sha or branch pin gets no offer.
func refreshPin(ctx context.Context, p setup.Probe, root string, pin pinned) (setup.Refresh, bool) {
	if !pin.FromTag {
		return setup.Refresh{}, false
	}
	return p.Refresh(ctx, root, pin.Version)
}

// detectRulesRefresh: the lock tag is inside the supported range and a refresh is offered for it
// (setup.Probe.Refresh).
func detectRulesRefresh(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, pin, check, err := versionPin(ctx, p)
	if root == "" || check != versions.InRange {
		return setup.Result{Root: root}, err
	}
	refresh, ok := refreshPin(ctx, p, root, pin)
	if !ok {
		return setup.Result{Root: root}, nil
	}
	return setup.Result{Missing: true, Root: root, DeclineFor: refresh.Minor, Vars: map[string]string{
		"problem": fmt.Sprintf("buenzli_elixir is pinned to %s; this plugin is %s.", pin.Version, refresh.To),
		"fix":     refresh.Fix,
	}}, nil
}

// detectVersion: the pinned version lies outside the supported range. Where `buenzli refresh` can
// move a lock tag, that is the fix.
func detectVersion(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, pin, check, err := versionPin(ctx, p)
	if root == "" || check == versions.InRange {
		return setup.Result{Root: root}, err
	}
	older := fmt.Sprintf("buenzli_elixir is pinned to %s; this plugin supports %s.", pin.Version, versions.RangeText())
	if refresh, ok := refreshPin(ctx, p, root, pin); ok {
		return setup.Result{Missing: true, Root: root, Vars: map[string]string{"problem": older, "fix": refresh.Fix}}, nil
	}
	if check == versions.ProjectOlder {
		return setup.Result{Missing: true, Root: root, Vars: map[string]string{
			"problem": older,
			"fix":     "Set the newest release tag as in the adopt skill, step 1, and run `mix deps.update buenzli_elixir`; " + elixirlist.ConvertByHand + "; run `mix buenzli.rules_sync`.",
		}}, nil
	}
	update := p.Options.String("update_"+string(p.Harness), "")
	if update == "" {
		return setup.Result{}, fmt.Errorf("elixir.version has no update_%s option", p.Harness)
	}
	return setup.Result{Missing: true, Root: root, Vars: map[string]string{
		"problem": fmt.Sprintf("buenzli_elixir is pinned to %s, which is newer than this plugin supports (%s).", pin.Version, versions.RangeText()),
		"fix":     update,
	}}, nil
}
