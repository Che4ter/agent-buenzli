package setupcheck

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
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
		"elixir.review_file":   detectReviewFile,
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
	if _, err := tomlfile.Decode(string(data), &c); err != nil {
		return setup.Result{}, fmt.Errorf("read buenzli.toml: %w", err)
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
	lockTag     = regexp.MustCompile(`^\s*"` + mixscan.Dependency + `":.*\btag:\s*"([^"]*)"`)
	lockEntry   = regexp.MustCompile(`^\s*"` + mixscan.Dependency + `":`)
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

// lockedTag is the tag of the :buenzli_elixir entry in lock, the text of a mix.lock; "" for none. The
// error is always nil (setup.Probe.UncommittedPin takes a reader that can fail).
func lockedTag(lock []byte) (string, error) {
	for line := range strings.SplitSeq(string(lock), "\n") {
		if m := lockTag.FindStringSubmatch(line); m != nil {
			return m[1], nil
		}
		if lockEntry.MatchString(line) {
			break
		}
	}
	return "", nil
}

// readPin reads the version the project pins: the tag of the mix.lock entry, else (a sha or branch
// pin, how 0.4 consumers pin) the @version of the checkout in the deps folder (MIX_DEPS_PATH
// honoured).
func readPin(root string) (pinned, error) {
	lockPath := filepath.Join(root, "mix.lock")
	lock, err := mixscan.ReadCapped(lockPath)
	switch {
	case err == nil:
		if tag, _ := lockedTag(lock); tag != "" {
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

// movedTag returns the tag of the one :buenzli_elixir dependency of the mix.exs files of root when
// it is the release tag to or newer, else "": only mix.lock is behind then, and `buenzli refresh`,
// which reads mix.exs, has nothing to do. Where the files hold no one readable tag it gives "" too:
// the command reads them again and says why it cannot move them.
func movedTag(ctx context.Context, root, to string) string {
	var tags []string
	for _, path := range mixFiles(ctx, root) {
		raw, code := mixscan.Join(mixscan.Lines(ctx, path))
		for _, open := range mixscan.Dependencies(code) {
			from, end, reason := mixscan.Tag(raw, code, open)
			if reason != "" {
				return ""
			}
			tags = append(tags, raw[from:end])
		}
	}
	if len(tags) != 1 {
		return ""
	}
	have, herr := versions.Parse(tags[0])
	want, werr := versions.Parse(to)
	if herr != nil || werr != nil || have.Compare(want) < 0 {
		return ""
	}
	return tags[0]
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

// slowRefresh ends a fix that names the command: it builds every dependency of the project (mixrefresh bounds it
// to 20 minutes).
const slowRefresh = " The refresh can take up to 20 minutes: run it in the background; a `Branch:` line means the branch is made."

// refreshPin is setup.Probe.Refresh for the pin at root, with `mix deps.update` as the fix when
// mix.exs is moved already, and the uncommitted change where HEAD's mix.lock has another tag. Only a lock tag is a pin `buenzli refresh` moves, so a sha or branch
// pin gets no offer.
func refreshPin(ctx context.Context, p setup.Probe, root string, pin pinned) (setup.Refresh, bool) {
	if !pin.FromTag {
		return setup.Refresh{}, false
	}
	refresh, ok := p.Refresh(ctx, root, pin.Version, "")
	if !ok {
		return setup.Refresh{}, false
	}
	if tag := movedTag(ctx, root, refresh.To); tag != "" {
		refresh.Moved = tag
		refresh.Fix = "mix.exs pins " + tag + " already, mix.lock does not: run mix deps.update buenzli_elixir and mix buenzli.rules_sync."
	} else if !refresh.Waiting && refresh.ByHand == "" {
		if fix := p.UncommittedPin(ctx, root, "mix.lock", pin.Version, lockedTag); fix != "" {
			refresh.Fix, refresh.Uncommitted = fix, true
		} else {
			refresh.Fix += slowRefresh
		}
	}
	return refresh, true
}

// PinRefresh is refreshPin for the pin the project at root holds (setup.Options.PinRefreshes), so
// core.stacks says what the items on that pin say. A pin that cannot be read gets no offer.
func PinRefresh(ctx context.Context, p setup.Probe, root string) (setup.Refresh, bool) {
	pin, err := readPin(root)
	if err != nil {
		return setup.Refresh{}, false
	}
	return refreshPin(ctx, p, root, pin)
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

// olderFix is the fix for a pin older than the supported range that `buenzli refresh` does not move.
// Where a `ref` in buenzli.toml is behind too, the item on it speaks in the same session: a refresh
// branch that waits is merged first, else the two pins move together. A config that cannot be read
// is left to the core items.
func olderFix(ctx context.Context, p setup.Probe, root string, pin pinned) string {
	const steps = " the tag with the adopt skill, step 1, then run mix deps.get and mix buenzli.rules_sync."
	cfg, err := fetchrules.Load(root)
	if err != nil || cfg.Ref == "" {
		return "Bump" + steps
	}
	refresh, ok := p.Refresh(ctx, root, cfg.Ref, cfg.Ref)
	switch {
	case ok && refresh.Waiting:
		return refresh.Fix + " If mix.lock still pins " + pin.Version + " after the merge, bump" + steps
	case ok && refresh.ByHand != "":
		return "Bump" + steps + " `ref` in buenzli.toml is an old pin too: move both to " + refresh.To +
			" in one change, and ask once for this item and the one on `ref`."
	}
	return "Bump" + steps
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
			"fix":     olderFix(ctx, p, root, pin),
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
