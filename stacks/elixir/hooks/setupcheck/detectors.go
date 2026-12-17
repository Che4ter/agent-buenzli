package setupcheck

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// The setup detectors of the Elixir items (stacks/elixir/stack.toml [[setup]]). Each answers for the
// Mix root of the session; they only read and fail open (rule INPUT-01: an error is returned, the hook
// logs it and skips the item). Sizes (rule INPUT-03): mix.lock and the checkout's mix.exs are read up to
// setup.MaxFileBytes.

// Detectors are the six detectors by their `detect` names, for the binary's wiring
// (setup.Options.Detectors).
func Detectors() map[string]setup.Detector {
	return map[string]setup.Detector{
		"elixir.package":     detectPackage,
		"elixir.config":      detectConfig,
		"elixir.rules":       detectRules,
		"elixir.review_file": detectReviewFile,
		"elixir.version":     detectVersion,
		"elixir.ci":          detectCI,
	}
}

// itemRoot is the Mix root of the probe, "" when there is none (or its mix.exs cannot be read: no
// item then, nothing is guessed). The error is a stat error MixRoot could not get past.
func itemRoot(ctx context.Context, p setup.Probe) (string, error) {
	root, err := MixRoot(ctx, p.Start, p.Top)
	if err != nil || root == "" || !readable(filepath.Join(root, "mix.exs")) {
		return "", err
	}
	return root, nil
}

// applies is the root of an item that has something to say: a Mix root that is not a hand-copy project.
// The answer is computed once per setup run and shared by the five detectors (setup.Probe.Memo).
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
	cfg := filepath.Join(root, "buenzli.toml")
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

// reviewConfig is the part of buenzli.toml detectReviewFile reads.
type reviewConfig struct {
	Elixir struct {
		Files []struct {
			Name string `toml:"name"`
		} `toml:"files"`
	} `toml:"elixir"`
}

// reviewFileMajor and reviewFileMinor name the first :buenzli_elixir minor whose checkout holds
// stacks/elixir/rules/review.md.
const reviewFileMajor, reviewFileMinor = 0, 7

// detectReviewFile: buenzli.toml lists at least one [[elixir.files]] entry and none named review.md
// (a 0.6 config), and the pinned :buenzli_elixir is 0.7.0 or newer (an older checkout has no
// review.md, and mix buenzli.rules_sync refuses a missing source). Silent without a config
// (elixir.config covers that), without entries, in a hand-copy project, and while the pin is older,
// not a version or unreadable (elixir.version speaks for the pin).
func detectReviewFile(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, err := applies(ctx, p)
	if root == "" {
		return setup.Result{}, err
	}
	cfg := filepath.Join(root, "buenzli.toml")
	data, err := mixscan.ReadCapped(cfg)
	if fileio.IsNotExist(err, cfg) {
		return setup.Result{Root: root}, nil
	}
	if err != nil {
		return setup.Result{}, err
	}
	var c reviewConfig
	if _, err := toml.Decode(string(data), &c); err != nil {
		return setup.Result{}, fmt.Errorf("read buenzli.toml: %v", err)
	}
	if len(c.Elixir.Files) == 0 {
		return setup.Result{Root: root}, nil
	}
	for _, f := range c.Elixir.Files {
		if f.Name == "review.md" {
			return setup.Result{Root: root}, nil
		}
	}
	pin, err := PinnedVersion(root)
	if err != nil || pin == "" {
		return setup.Result{}, err
	}
	v, err := versions.Parse(pin)
	if err != nil || v.Major < reviewFileMajor || v.Major == reviewFileMajor && v.Minor < reviewFileMinor {
		return setup.Result{Root: root}, nil
	}
	return setup.Result{Missing: true, Root: root}, nil
}

var (
	lockTag     = regexp.MustCompile(`^\s*"buenzli_elixir":.*\btag:\s*"([^"]*)"`)
	lockEntry   = regexp.MustCompile(`^\s*"buenzli_elixir":`)
	mixVersion  = regexp.MustCompile(`(?m)^\s*@version\s+"([^"]*)"`)
	checkoutRel = filepath.Join("buenzli_elixir", "stacks", "elixir", "checks", "mix.exs")
)

// PinnedVersion is the version the project pins: the tag of the mix.lock entry, else (a sha or branch
// pin, how 0.4 consumers pin) the @version of the checkout in the deps folder (MIX_DEPS_PATH honoured).
// "" when neither is readable.
func PinnedVersion(root string) (string, error) {
	lockPath := filepath.Join(root, "mix.lock")
	lock, err := mixscan.ReadCapped(lockPath)
	switch {
	case err == nil:
		for _, line := range strings.Split(string(lock), "\n") {
			if m := lockTag.FindStringSubmatch(line); m != nil {
				return m[1], nil
			}
			if lockEntry.MatchString(line) {
				break
			}
		}
	case !fileio.IsNotExist(err, lockPath):
		return "", err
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
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if m := mixVersion.FindSubmatch(data); m != nil {
		return string(m[1]), nil
	}
	return "", nil
}

// detectVersion: the pinned version lies outside the supported range. A pin that is not a version
// (a tag like "nightly") and a pin that cannot be read are silent.
func detectVersion(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root, err := applies(ctx, p)
	if root == "" {
		return setup.Result{}, err
	}
	pin, err := PinnedVersion(root)
	if err != nil || pin == "" {
		return setup.Result{}, err
	}
	v, err := versions.Parse(pin)
	if err != nil {
		return setup.Result{}, nil
	}
	switch versions.Check(v) {
	case versions.ProjectOlder:
		return setup.Result{Missing: true, Root: root, Vars: map[string]string{
			"problem": fmt.Sprintf("buenzli_elixir is pinned to %s; this plugin supports %s.", pin, versions.RangeText()),
			"fix":     "Bump the tag with the adopt skill, step 1, then run mix deps.get and mix buenzli.rules_sync.",
		}}, nil
	case versions.ProjectNewer:
		update := p.Options.String("update_"+string(p.Harness), "")
		if update == "" {
			return setup.Result{}, fmt.Errorf("elixir.version has no update_%s option", p.Harness)
		}
		return setup.Result{Missing: true, Root: root, Vars: map[string]string{
			"problem": fmt.Sprintf("buenzli_elixir is pinned to %s, which is newer than this plugin supports (%s).", pin, versions.RangeText()),
			"fix":     update,
		}}, nil
	}
	return setup.Result{Root: root}, nil
}
