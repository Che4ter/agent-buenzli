package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// stacksOff is the id a no to a stack that buenzli.toml leaves out is kept under.
const stacksOff = "core.stacks_off"

// detectStacks: a stack detected at the Git root (the same folder) whose name `stacks` of that
// root's buenzli.toml does not list, so fetch-rules delivers none of its rules. The Elixir stack
// is left to its own items, as in detectConfig, except in a file with `stacks = []`, which switches
// the Elixir hooks off, and in one that `stacks` is missing from and that needs elixir to be valid:
// beside another stack's code, or with `repo` or `ref`. A file with
// `repo` and `ref`, no `stacks` and no stack at the root is reported too: fetch-rules refuses it.
// Without a config core.config makes the offer. The vars problem and fix carry the text; applied
// to the file, the fix gives one that fetch-rules accepts. Where the version the project pins is
// older than this plugin, the pinned playbook may not have the stack yet, so the fix also moves the
// pin, or says to merge the refresh branch first (olderPinFix).
func detectStacks(ctx context.Context, p Probe) (Result, error) {
	root := p.Top
	if root == "" {
		return Result{}, nil
	}
	cfg, err := readConfig(p, root)
	if err != nil {
		return Result{}, err
	}
	res := Result{Root: root}
	if !cfg.exists {
		return res, nil
	}
	if cfg.StacksRefused {
		return Result{}, errStacksNotStrings
	}
	var missing []string
	for _, name := range stacksAt(p, root) {
		if !cfg.Lists(name) {
			missing = append(missing, name)
		}
	}
	needsElixir := len(missing) > 0 || cfg.HasRepo || cfg.HasRef
	if elixirAt(p, root) && (cfg.NoStacks() || !cfg.HasStacks && needsElixir) {
		missing = append([]string{"elixir"}, missing...)
	}
	switch {
	case len(missing) > 0:
		res.Missing = true
		res.Vars = missingStacks(cfg, missing)
		if cfg.NoStacks() {
			// More than the rules is missing then, so a no to the rules alone does not cover it.
			res.Vars["problem"] += " The empty list also switches off any hooks of that stack."
			res.DeclineAs = stacksOff
		}
		res.Vars["fix"] = olderPinFix(ctx, p, root, cfg, missing, res.Vars["fix"])
	case !cfg.HasStacks && cfg.HasRepo && cfg.HasRef:
		res.Missing = true
		res.Vars = map[string]string{
			"problem": "The buenzli.toml at {root} has `repo` and `ref` but no `stacks`, so fetch-rules refuses it and no rules are delivered.",
			"fix":     stacksFix(append([]string{"add `stacks = []` (the core rules)"}, elixirOnly(cfg)...), "{buenzli} fetch-rules --root {root}"),
		}
	}
	return res, nil
}

// stacksAt lists the detected stacks other than elixir whose code is at root itself.
func stacksAt(p Probe, root string) []string {
	var names []string
	for _, name := range p.Stacks {
		if name != "elixir" && project.SameDir(root)(p.StackRoots[name]) {
			names = append(names, name)
		}
	}
	return names
}

// elixirAt reports whether Elixir code was detected at root itself.
func elixirAt(p Probe, root string) bool {
	return project.SameDir(root)(p.StackRoots["elixir"])
}

// exampleConfig is the Elixir config with every rule entry, where a file without one takes them.
const exampleConfig = "https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/buenzli.toml.example"

// missingStacks is the text for the stacks to add. What else the edit needs depends on whether the
// resulting list holds elixir (the check of projconfig: then `otp_app` with the core rules, no
// `repo` or `ref`, and the Mix task writes every stack's rules) or not (`repo` and `ref`).
func missingStacks(cfg configState, missing []string) map[string]string {
	names := quotedList(missing)
	edits, command := stackEdits(cfg, missing)
	return map[string]string{
		"problem": "This project has code at its Git root for a stack that `stacks` of the buenzli.toml at {root} does not list (" + names + "), so that stack's rules are not delivered.",
		"fix":     stacksFix(edits, command),
	}
}

// listsElixir reports whether `stacks` holds elixir once missing is added.
func listsElixir(cfg configState, missing []string) bool {
	return slices.Contains(missing, "elixir") || cfg.Lists("elixir")
}

// stackEdits are the edits of the buenzli.toml that add the missing stacks, and the run that then
// writes the rules.
func stackEdits(cfg configState, missing []string) ([]string, string) {
	names := quotedList(missing)
	edits := []string{"add " + names + " to `stacks`"}
	if !cfg.HasStacks {
		edits = []string{"add `stacks = [" + names + "]`"}
	}
	command := "{buenzli} fetch-rules --root {root}"
	if listsElixir(cfg, missing) {
		command = "mix buenzli.rules_sync in {root}"
		if !cfg.CoreOff && !cfg.HasOTPApp {
			edits = append(edits, "add `otp_app = \"<app>\"` (the `app:` of mix.exs)")
		}
		if cfg.HasRepo || cfg.HasRef {
			edits = append(edits, "remove "+repoAndRef(cfg))
		}
		if len(cfg.ElixirFiles) == 0 {
			edits = append(edits, "add the [[elixir.files]] rule entries of "+exampleConfig+" (not its modules), with the app's name for demo_app")
		}
	} else {
		edits = append(edits, elixirOnly(cfg)...)
		if !cfg.HasRepo {
			edits = append(edits, "add `repo = \""+fetchrules.DefaultRepo+"\"`")
		}
		if !cfg.HasRef {
			edits = append(edits, "add `ref = \"<tag>\"` (<tag>: the newest release tag, not a -rc one)")
		}
	}
	return edits, command
}

// olderPinFix is the fix for the missing stacks, told the version the project pins: today, the fix
// without it, unless that version is older than this binary's release or cannot be compared with it.
// A pin that `buenzli refresh` can move is moved by it before the edits, one whose refresh branch
// waits is merged first (branchThere), and any other is set among the edits.
func olderPinFix(ctx context.Context, p Probe, root string, cfg configState, missing []string, today string) string {
	// The pin that holds after the edits: a list with elixir loses `ref`, and mix.lock pins.
	elixir := listsElixir(cfg, missing)
	pin, ref, kept := cfg.Ref, cfg.Ref, "`ref`"
	if elixir {
		pin, ref, kept = "", "", "the tag of `buenzli_elixir` in mix.exs"
		if read, ok := p.pinned["elixir"]; ok {
			var err error
			if pin, err = read(root); err != nil {
				skipFile(p, filepath.Join(root, "mix.lock"), err) // no version: today's text
				return today
			}
		}
	}
	if pin == "" {
		return today
	}
	to, tag, release := versions.Release(cmp.Or(p.binary, version.String()))
	target := strconv.Quote(tag)
	if !release {
		target = "the newest release tag (not a -rc one)"
	}
	from, err := versions.Parse(pin)
	switch {
	case (err != nil || !release) && elixir:
		return today + " If the Mix task answers `stacks/<name>/ not found in the dependency checkout`, set the tag of `buenzli_elixir` in mix.exs to " +
			target + ", run `mix deps.update buenzli_elixir` and the Mix task again."
	case err != nil || !release:
		return today + " If `fetch-rules` answers that `stacks/<name>/ does not exist`, set `ref` to " + target + " and run it again."
	case from.Compare(to) >= 0:
		return today
	}
	edits, command := stackEdits(cfg, missing)
	var refresh Refresh
	var refreshes bool
	if !elixir {
		refresh, refreshes = p.Refresh(ctx, root, pin, ref)
	} else if of := p.pinRefresh["elixir"]; of != nil {
		refresh, refreshes = of(ctx, p, root)
	}
	if refreshes && refresh.Uncommitted {
		return refresh.Fix + " The new entry of `stacks` comes after that: start a new session then, and the check says how."
	}
	if refreshes && refresh.Moved != "" {
		return "The pinned playbook may be older than the stack, so the pin moves first. " + refresh.Fix +
			" If an item on this pin is in this session too, it is the same run: do it once for both. Then ask the user; on a yes " +
			editStep(edits) + thenRun(command)
	}
	if refreshes && !refresh.Waiting {
		merged := "that branch"
		if refresh.ByHand != "" {
			merged = "that"
		}
		return refreshFirst(refresh) + " Only after " + merged + " is merged, ask the user; on a yes " + editStep(edits) + thenRun(command)
	}
	branch, err := p.refreshBranch(ctx, root, pin)
	if branch != "" {
		// a branch whose commit is here already is in nobody's way: the edits move the pin
		if old := p.branchThere(ctx, root, branch, pin); old.step != "" {
			return old.tell + " On their yes " + old.step + " first; do not run the refresh again and leave " +
				kept + " as it is. After that " + editStep(edits) + thenRun(command)
		}
	}
	var first string
	if err != nil {
		skipFile(p, root, err)
		first = fmt.Sprintf("If a branch buenzli/refresh-v%d.%d.<patch> exists, merge that one first, on the user's yes, and leave %s as it is in place of the step below that sets it. ",
			to.Major, to.Minor, kept)
	}
	if !elixir {
		return first + stacksFix(append(edits, "set `ref` to "+target), command)
	}
	return first + "Ask the user; on a yes " + editStep(edits) +
		". Set the tag of `buenzli_elixir` in mix.exs to " + target + " and run `mix deps.update buenzli_elixir`" + thenRun(command)
}

// refreshFirst is the refresh that comes before the edits of `stacks`. The item on the pin speaks
// of the same run, so it asks what that item asks and no more.
func refreshFirst(refresh Refresh) string {
	const (
		older = "The pinned playbook may be older than the stack, so the pin moves first. "
		run   = "run {buenzli} refresh --root {root}."
		onNo  = " On a no, here or to that item, change nothing for this item: the stack needs the newer pin."
	)
	if refresh.ByHand != "" {
		return older + askMove(refresh.To) + " " + refresh.ByHand + " If an item on this pin is in this session too, it is the same move: do it once for both." + onNo
	}
	var first, no string
	switch refresh.consent {
	case runAuto:
		first = autoRun + run
	case runAsk:
		first = refresh.ask + " {buenzli} refresh --root {root}."
		no = onNo
	default:
		first = "Run {buenzli} refresh --root {root}."
	}
	return older + first + " It moves the pin to " + refresh.To +
		" and commits it with the rules on a new branch; the merge is the user's decision. If an item on this pin is in this session too, " +
		"it is the same run: do it once for both, as that item says." + no + refreshRefused
}

// quotedList is names as the items of a TOML array.
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = strconv.Quote(name)
	}
	return strings.Join(quoted, ", ")
}

// elixirOnly are the removals of what the config holds that is allowed only where `stacks` lists
// elixir.
func elixirOnly(cfg configState) []string {
	var edits []string
	if cfg.HasOTPApp {
		edits = append(edits, "remove `otp_app`")
	}
	if cfg.HasElixir {
		edits = append(edits, "remove the [elixir] tables")
	}
	return edits
}

// stacksFix is the one order of actions: the edits, the run that writes the rules, the commit.
func stacksFix(edits []string, command string) string {
	return "Ask the user; on a yes " + editStep(edits) + thenRun(command)
}

// editStep is the edits of buenzli.toml as one sentence without its end.
func editStep(edits []string) string {
	return "edit the buenzli.toml at {root}, keeping every other line (a new top-level line goes above the first table): " + strings.Join(edits, "; ")
}

// thenRun ends a fix: the run that writes the rules, the commit.
func thenRun(command string) string {
	return ". Then run " + command + " and propose the commit."
}

var errStacksNotStrings = errors.New(configName + ": `stacks` is not a list of strings")
