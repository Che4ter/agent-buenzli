# Contributing to agent-buenzli

**Contributions arrive as issues, not pull requests.** This public repository is an export of a
private workspace, and its `main` is overwritten by every export, so a pull request cannot be
merged or kept. The maintainer lands accepted proposals from the private workspace and credits
the issue in the CHANGELOG. This page is for people; coding agents working in the private
workspace read [CLAUDE.md](CLAUDE.md), which holds the same contracts in the form an agent
follows. Security problems go through [SECURITY.md](SECURITY.md), not an issue.

## What a good issue contains

Use the issue forms (rule or check proposal, bug). Whatever the kind, an issue says:

- **Problem:** what goes wrong when an agent (or a person) writes this code today.
- **Evidence:** what happened and what fixed it, with a minimal invented example. Not a paste from a private project.
- **Official source:** a link to the official documentation or standard, for the version in question.
- **Proposal:** for a rule, the rule line you suggest (below) and the file it belongs in; for a check, the hit, non-hit and marker cases it needs; for a bug, the command, the input and the output.
- **The id:** leave it to the maintainer, who runs `scripts/next-rule-id <PREFIX>` when landing the rule. A placeholder such as `<PREFIX>-NN` is fine in the issue.

## Proposing a rule

1. **Pick the file.** A rule that names no language goes in `core/rules/`. Otherwise it belongs in the stack's rule file for its layer: see the layer tables in [stacks/elixir/rules/README.md](stacks/elixir/rules/README.md), [stacks/android/README.md](stacks/android/README.md#layer-globs), [stacks/go/README.md](stacks/go/README.md#layer-globs) and [stacks/rust/rules/README.md](stacks/rust/rules/README.md); an opt-in topic goes in the stack's `modules/`. Name the file in the issue.
2. **Write one line** in the grammar of [core/templates/rule-file-template.md](core/templates/rule-file-template.md): `- **<PREFIX>-NN** One checkable sentence with the API names. *prevents* the defect. *(check: Name)*`. The annotation is `check`, `planned check`, `test` or `review: <question>`; a rule a mechanical check can enforce is worth more than one only a reviewer can judge.
3. **The maintainer assigns the id** (the next free one of the prefix, from `scripts/next-rule-id <PREFIX>`) and validates the line with `scripts/check-rule-lines`.
4. **The digest** (`stacks/<stack>/rules/digest.md`) changes only when the rule is one of the few every agent must see; most rules do not touch it.
5. **The CHANGELOG** (the root `CHANGELOG.md`, under the area heading; the per-area CHANGELOGs are frozen at 0.4.0) gets one entry; for a check, with its expected baseline effect.

## Proposing a check

A Credo check in `stacks/elixir/checks/` needs tests for a hit, a non-hit and the marker cases, and a row in the precision table. It becomes a hard failure only at 80 % measured precision or better with at least 5 classified hits (the rule, with its exception for project-specific checks: [stacks/elixir/checks/README.md](stacks/elixir/checks/README.md#precision); process: [core/process/checks.md](core/process/checks.md)). A rule and its check cite each other: the rule line ends in `*(check: <Name>)*`, the check's moduledoc cites the rule id. An issue describes those cases; the maintainer writes or reviews the code.

A process paragraph, a template or a new stack is proposed the same way; "For X read Y" in [CLAUDE.md](CLAUDE.md) says which files it touches.

## Rule ids are permanent

Ids are never renumbered, re-prefixed or reused. A retired rule keeps its id and is marked retired. Moving a rule between files does not edit its text or its id line. Other contracts (the marker grammar, the generated-rules formats, names) are listed in [CLAUDE.md](CLAUDE.md); changing one is a breaking change and needs a CHANGELOG entry (with a migration script for marker changes).

## Nothing from a private project

No project, customer or person names, local paths, hosts, code or file:line references from any project, and no numbers per named project (write "project A / B"). Examples are written for the issue, never copied. Read your text for this before you post it. The maintainer runs a denylist scan over every export; it prints only the file and line of a hit.

## For maintainers: tests

Run from the repository root; run what a change touches before it lands:

- Elixir checks: `cd stacks/elixir/checks && mix deps.get && BUENZLI_BIN=<built binary> BUENZLI_BIN_UNVERIFIED=1 mix test --warnings-as-errors && mix format --check-formatted && mix compile --warnings-as-errors && mix credo --strict` (build the binary with `scripts/build-binary <out>`)
- Elixir plugin: `sh stacks/elixir/test/hooks/credo_changed_test.sh` (needs go or `BUENZLI_BIN`; the Elixir suites run with `BUENZLI_BIN_UNVERIFIED=1`) and `sh stacks/elixir/test/skills/skill_names_test.sh`
- Go (hooks and `fetch-rules`, `core/go/`; golden cases `harnesses/test/fixtures/golden/`): `go test -race ./...` and `go test -race -tags goldentest ./core/go/testhooks/ ./core/go/cmd/buenzli/` with the Go of `.tool-versions` (`GOTOOLCHAIN=local`)
- Rust (hooks, setup items and README blocks of `stacks/rust/`): `go test ./stacks/rust/...` skips the tests on the real tools when one is missing; with the Rust version of `harnesses/toolchains.txt` (Clippy and rustfmt) first on `PATH`, `go test -count=1 -tags rusttools -run '^TestReal' ./stacks/rust/...` and `go test -count=1 -tags rusttools -run '^TestBanPaths$' ./stacks/rust/hooks/lintsetup/` (needs the network)
- All Python tests (builds, scripts, docs guards): `.venv/bin/python -m pytest -q`; the builders alone: `.venv/bin/python -m pytest -q harnesses`
- Delivery table of `core/process/rule-delivery.md` against the `stack.toml` files: `.venv/bin/python -m pytest -q harnesses/test/test_delivery_table.py` (included in the run above)
- Rule delivery for other stacks: `sh scripts/test/fetch-rules-test.sh`
- Rule lines: `scripts/check-rule-lines` on the tree; the scripts' own tests: `sh scripts/test/check-rule-lines-test.sh` and `sh scripts/test/next-rule-id-test.sh`
- Plugins: `claude plugin validate .` and `scripts/check-plugin-version` (every `plugin.json`, `@version` of the Elixir package, the newest root `CHANGELOG.md` heading and the marker `<!-- checked: v<X.Y.Z> -->` on line 1 of `README.md` equal `VERSION`)
- Pinned tools: `scripts/check-freshness` (needs the network; red for a known security problem that a newer version fixes, and for a newer version that has been out for more than 14 days)
- Export tooling (the tests use invented lists and need no private files): `sh scripts/test/denylist-scan-test.sh`, `sh scripts/test/export-stage-test.sh`, `sh scripts/test/public-release-test.sh`

Do not change versions; the release stamps them, see "Releases" in [core/process/public-release.md](core/process/public-release.md).

By contributing you agree that your contribution may be used under the MIT license of this repository ([LICENSE](LICENSE)).
