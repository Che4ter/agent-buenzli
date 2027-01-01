package setup

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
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
// to the file, the fix gives one that fetch-rules accepts. Where the pinned playbook does not have the
// stack yet, the fix is to move the pin first (pinFirst).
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
		res.Vars["fix"] = pinFirst(ctx, p, root, cfg, missing, res.Vars["fix"])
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

// missingStacks is the text for the stacks to add. What else the edit needs depends on whether the
// resulting list holds elixir (the check of projconfig: then no `repo` or `ref`, and the Mix task
// writes every stack's rules) or not (`repo` and `ref`).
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
		if len(elixirlist.Names(cfg.parsed)) > 0 && !cfg.CoreOff && !cfg.HasOTPApp {
			edits = append(edits, "add `otp_app = \"<app>\"` (the `app:` of mix.exs)")
		}
		if cfg.HasRepo || cfg.HasRef {
			edits = append(edits, "remove "+repoAndRef(cfg))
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

// pinFirst is the fix for the missing stacks, told the version the project pins: add, the edit of
// `stacks`, wherever the pinned playbook has them. Else the pin moves first, and the edit follows in a
// later session; only where no refresh can be planned the edit moves the pin too.
func pinFirst(ctx context.Context, p Probe, root string, cfg configState, missing []string, add string) string {
	// The pin that holds after the edits: a list with elixir loses `ref`, and mix.lock pins.
	elixir := listsElixir(cfg, missing)
	pin := cfg.Ref
	if elixir {
		pin = ""
		if pinner, ok := p.pinners["elixir"]; ok {
			var err error
			if pin, err = pinner.Pinned(root); err != nil {
				skipFile(p, filepath.Join(root, "mix.lock"), err) // no version
			}
		}
	}
	if pin == "" {
		return add
	}
	target := "the newest release tag (not a -rc one)"
	if _, tag, ok := versions.Release(cmp.Or(p.binary, version.String())); ok {
		target = strconv.Quote(tag)
	}
	from, err := versions.Parse(pin)
	switch {
	case err != nil && elixir:
		return add + " If the Mix task answers `stacks/<name>/ not found in the dependency checkout`, set the tag of `buenzli_elixir` in mix.exs to " +
			target + ", run `mix deps.update buenzli_elixir`, " + elixirlist.ConvertByHand + " and the Mix task again."
	case err != nil:
		return add + " If `fetch-rules` answers that `stacks/<name>/ does not exist`, set `ref` to " + target + " and run it again."
	}
	younger := slices.DeleteFunc(slices.Clone(missing), func(stack string) bool {
		if stack == "elixir" { // which files arrive without a list only a newer version knows
			return len(elixirlist.Names(cfg.parsed)) > 0 || !elixirlist.NeedsList(pin)
		}
		since, err := versions.Parse(p.since[stack])
		return err != nil || from.Compare(since) >= 0
	})
	first := "The pinned playbook " + pin + " does not have " + quotedList(younger) + " yet, so the pin moves first. "
	if u, ok := p.upgrade(root, pin); ok {
		if plan, ok := p.plan(ctx, root, u); ok {
			waiting := plan.Earlier
			if plan.State == refreshplan.Waiting {
				waiting = plan.Branch
			}
			if len(younger) == 0 {
				// Both write buenzli.toml or the rules, so the second one would conflict with the branch.
				if waiting != "" {
					return add + " The branch " + waiting + " is there and changes the same files: if the user wants it, merge it before this edit."
				}
				if plan.State == refreshplan.Merged {
					return add + " " + plan.Into + " has a newer pin already and changes the same files: if the user wants it here, take " + plan.Into + " in before this edit."
				}
				if _, speaks := p.Refresh(ctx, root, pin); speaks {
					return add + " If an item on this pin is in this session too, ask for that one first; on a yes this edit comes after the merge of its branch."
				}
				return add
			}
			if waiting != "" && plan.State == refreshplan.Ready {
				return first +
					tellUser("the branch "+waiting+" is there already and moves it: merge it, or delete it if you do not want it") +
					" Do not run the refresh before that. " + stacksAfter
			}
			u.onNo = " On a no change nothing for this item."
			return first + refreshFix(plan, u) +
				" If an item on this pin is in this session too, it is the same move: do it once for both. " +
				stacksAfter
		}
	}
	if len(younger) == 0 {
		return add
	}
	edits, command := stackEdits(cfg, missing)
	if !elixir {
		return stacksFix(append(edits, "set `ref` to "+target), command)
	}
	return "Ask the user; on a yes " + editStep(edits) +
		". Set the tag of `buenzli_elixir` in mix.exs to " + target + " and run `mix deps.update buenzli_elixir`; " + elixirlist.ConvertByHand + thenRun(command)
}

// stacksAfter ends a fix that moves the pin first.
const stacksAfter = "The entry in `stacks` comes after that: start a new session then, and the check says how."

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
