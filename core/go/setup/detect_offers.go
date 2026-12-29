package setup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/docs"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// detectConfig: the Git root has no buenzli.toml (core/process/rule-delivery.md section 5: one config for every project; the
// Git root holds the core rules and the docs and spec answers). Without Git there is no project
// root (a start folder like $HOME is not a project), so the item is silent. Where the Git root is
// the Elixir stack root, the Elixir items (elixir.package, then elixir.config) own the config,
// so this item stays silent there and one config offer is printed, not two. A Mix root below the
// Git root keeps its own config; the Git root still gets this offer.
func detectConfig(_ context.Context, p Probe) (Result, error) {
	root := p.Top
	if root == "" {
		return Result{}, nil
	}
	if r := p.StackRoots["elixir"]; r != "" && project.SameDir(root)(r) {
		return Result{Root: root}, nil
	}
	cfg := filepath.Join(root, configName)
	if _, err := os.Lstat(cfg); fileio.IsNotExist(err, cfg) {
		return Result{Missing: true, Root: root}, nil
	} else if err != nil {
		return Result{}, err
	}
	return Result{Root: root}, nil
}

// agentFiles are the instruction files that Claude Code or Codex loads from a project's root (slash
// paths; https://code.claude.com/docs/en/memory and Codex's AGENTS.md guide, read 2026-12-29). One
// of them is enough: an existing file is the project's own and is never offered a replacement. A
// personal CLAUDE.local.md is not the project's file and does not count.
var agentFiles = []string{"CLAUDE.md", ".claude/CLAUDE.md", "AGENTS.md", ".claude/AGENTS.md", "AGENTS.override.md"}

// detectAgentFile: the Git root has none of agentFiles. A name that exists in any form counts as
// present, a dangling symlink too: something is meant to stand there. Silent in a linked worktree,
// whose branch may only lack the file that the main checkout has or was asked for.
func detectAgentFile(_ context.Context, p Probe) (Result, error) {
	root := p.Top
	if root == "" {
		return Result{}, nil
	}
	for _, name := range agentFiles {
		path := filepath.Join(root, filepath.FromSlash(name))
		if _, err := os.Lstat(path); err == nil {
			return Result{Root: root}, nil
		} else if !fileio.IsNotExist(err, path) {
			return Result{}, err
		}
	}
	linked, err := project.LinkedWorktree(root)
	if err != nil {
		return Result{}, err
	}
	return Result{Missing: !linked, Root: root}, nil
}

// offerRoot is the root of the docs and spec offers: the Git root, with a buenzli.toml that pins
// 0.5 or newer (its ref, else a stack reader of Options.PinnedVersions; core/process/rule-delivery.md section 5: a 0.4 reader refuses the
// answer keys). ok is false when there is nothing to offer (no Git, no config, an older or unknown
// pin). An unparsable config, a reader error and an invalid [docs] or [spec] answer are errors:
// the item is skipped with one log line (fail open).
func offerRoot(p Probe) (root string, cfg configState, ok bool, err error) {
	root = p.Top
	if root == "" {
		return "", cfg, false, nil
	}
	cfg, err = readConfig(p, root)
	if err != nil || !cfg.exists {
		return "", cfg, false, err
	}
	pin, err := pinnedVersion(p.pinned, root, cfg)
	if err != nil {
		return "", cfg, false, err
	}
	if !pinAllowsOffers(pin) {
		return "", cfg, false, nil
	}
	if cfg.choicesErr != nil {
		return "", cfg, false, cfg.choicesErr
	}
	return root, cfg, true, nil
}

// docsChanges and specChanges name what each format version changed (the bump line, asked once
// per version); a version without an entry is not offered as a bump.
var (
	docsChanges = map[int]string{
		1: "decision record numbers are unique and never reused, records carry MADR front matter (status through the written status map, partial supersession, amendments), every other doc a status line, and the docs and decision indexes are generated",
	}
	specChanges = map[int]string{
		1: "one status line per spec (> **Status (date):** current — <state>, or history — shipped in <sha> | superseded by <path>) and a flow table or a not-applicable line (without a UI: the \"Structure and boundaries\" table or its line)",
	}
)

// bumpText is the offer for a recorded answer older than the current format: what changed since.
func bumpText(kind string, have, current int, changes map[int]string) string {
	var parts []string
	for v := have + 1; v <= current; v++ {
		if c, ok := changes[v]; ok {
			parts = append(parts, fmt.Sprintf("version %d: %s", v, c))
		}
	}
	recorded := fmt.Sprintf("for %s format version %d", kind, have)
	if have == 0 {
		recorded = "without a format version"
	}
	return fmt.Sprintf("buenzli.toml records the %s answer %s; the %s format changed since (%s).",
		kind, recorded, kind, strings.Join(parts, "; "))
}

// docsOffers is the docs offer per style (docs.Quick, the cheap subset of the inventory).
var docsOffers = map[docs.Style]string{
	docs.StyleNone:  "This project has no docs in the agent-buenzli docs format yet (fewer than 3 Markdown files under docs/). The docs-migrate skill can start them: the docs index, the decision index and status lines on what exists (docs format version %d).",
	docs.StyleOwn:   "This project keeps its docs in its own structure (decision records without MADR front matter, or status lines in another shape). The docs-migrate skill can migrate them to the agent-buenzli docs format version %d in a branch; record numbers, decision text and bodies stay as written.",
	docs.StyleClose: "This project's docs already follow the agent-buenzli docs format (MADR front matter, status lines in the format); only the answer is missing: buenzli.toml records no [docs] choice. The docs-migrate skill records it in a branch, with whatever docs format version %d still asks for.",
}

// detectDocs: the Git-root config pins 0.5 or newer and records no [docs] answer for the current
// docs format. The offer text (var offer) depends on the recorded format and docs.Quick's style.
func detectDocs(ctx context.Context, p Probe) (Result, error) {
	root, cfg, ok, err := offerRoot(p)
	if !ok {
		return Result{}, err
	}
	c := cfg.choices.Docs
	if c.Set && c.Format >= docs.DocsFormat {
		return Result{Root: root}, nil
	}
	vars := map[string]string{"format": strconv.Itoa(docs.DocsFormat)}
	if c.Set {
		vars["offer"] = bumpText("docs", c.Format, docs.DocsFormat, docsChanges)
	} else {
		style, err := docs.Quick(ctx, root)
		if err != nil {
			return Result{}, err
		}
		text, known := docsOffers[style]
		if !known {
			return Result{}, fmt.Errorf("unknown docs style %q", style)
		}
		vars["offer"] = fmt.Sprintf(text, docs.DocsFormat)
	}
	return Result{Missing: true, Root: root, Vars: vars}, nil
}

// specFormatTimeout bounds the Git listing of core.spec_format (the shared deadline bounds it too).
const specFormatTimeout = 4 * time.Second

// detectSpecFormat: the Git-root config pins 0.5 or newer, records no [spec] answer for the
// current spec format, and at least one spec under the [spec] globs is not history (its status
// line says current, it has another or no status line). Shipped and history specs never count.
func detectSpecFormat(ctx context.Context, p Probe) (Result, error) {
	root, cfg, ok, err := offerRoot(p)
	if !ok {
		return Result{}, err
	}
	c := cfg.choices.Spec
	if c.Set && c.Format >= docs.SpecFormat {
		return Result{Root: root}, nil
	}
	g, err := cfg.globs()
	if err != nil {
		return Result{}, err
	}
	open, err := openSpec(ctx, p, root, g)
	if err != nil || !open {
		return Result{Root: root}, err
	}
	vars := map[string]string{"format": strconv.Itoa(docs.SpecFormat)}
	if c.Set {
		vars["offer"] = bumpText("spec", c.Format, docs.SpecFormat, specChanges)
	} else {
		table := "the flow table"
		if g.NoUI {
			table = "the \"Structure and boundaries\" table"
		}
		vars["offer"] = fmt.Sprintf("This project has specs that are not history, and buenzli.toml records no answer for the agent-buenzli spec format version %d (the status line and %s of core-spec.md). The spec-upgrade skill can upgrade the open specs in a branch; shipped and history specs are left as they are.", docs.SpecFormat, table)
	}
	return Result{Missing: true, Root: root, Vars: vars}, nil
}

// openSpec reports whether a spec under the globs (the files Git lists at root: tracked, and
// untracked ones that are not ignored) is not history. At most MaxFiles specs are read, each only
// its first HeaderBytes (the status line is the first non-blank line); a symlink or other
// non-regular file is not read. With no open spec found and something unread the answer is
// "none", never a guess.
func openSpec(ctx context.Context, p Probe, root string, g speccheck.Globs) (bool, error) {
	out, _, code, err := gitrun.Run(ctx, root, []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"}, specFormatTimeout, true)
	if err != nil {
		return false, err
	}
	if code != 0 {
		return false, fmt.Errorf("git ls-files failed (exit %d)", code)
	}
	var specs []string
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel != "" && g.IsSpec(rel) && !slices.Contains(specs, rel) {
			specs = append(specs, rel)
		}
	}
	slices.Sort(specs)
	if len(specs) > MaxFiles {
		skipFile(p, root, fmt.Errorf("more than %d specs, the rest is not read", MaxFiles))
		specs = specs[:MaxFiles]
	}
	for _, rel := range specs {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue // removed since the listing, a symlink or not a file: not read
		}
		data, err := fileio.Head(path, HeaderBytes)
		if err != nil {
			skipFile(p, path, err)
			continue
		}
		if state, ok := speccheck.SpecStatus(data); !ok || state != "history" {
			return true, nil
		}
	}
	return false, nil
}
