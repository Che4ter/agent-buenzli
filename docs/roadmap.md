> **Status (2026-12-10):** current — the forward plan, one status line per item.

# Roadmap

- **0.4.0:** done, tagged `v0.4.0`: the restructure and the Elixir currency plan (see [ADR-0005](decisions/0005-0-4-0-ships-after-p4.md)).
- **Spec phase (was 0.4.0-P7):** moved out of 0.4.0; it ships in 0.5.0 (the P5 line below).
- **0.5.0:** release candidate rc.1 next (owner publishes). Zero setup (the plugin detects what is missing and the agent sets it up after a yes) and the hooks and `fetch-rules` in Go (see [ADR-0004](decisions/0004-hooks-in-go-from-0-5-0.md), [ADR-0008](decisions/0008-gates-run-the-project-pinned-binary.md), [ADR-0009](decisions/0009-supported-version-range.md)). The migrations of projects A and B follow rc.1, pinned to its tag.
- **0.5.x, check work:** the new check candidates from projects A and B (an async-handler exit check, a `Process.alive?` assert check, a raw-HTML refute check, a log refute in async tests, a spec return-shape check, the ECTO-24, ECTO-27 and LV-20 ratchets) stay planned checks in their rule lines and come with the rework of the low-precision checks (owner, 2026-12-10); then the refresh against the official guidelines.
- **After 0.5.0, initial stacks (owner, 2026-12-08):** Go, Rust, Android and PHP, each as its own release; none is in 0.5.0. Go is the first of them (owner, 2026-12-09); the order of the other three is open. Then a GitHub Copilot research step (hooks in Copilot, marketplace format) and a check of the Claude Code VS Code extension (hooks, context display, `/plugin install`, Windows).
- **Later, WordPress stack:** planned, as its own release; its place in the order against PHP is open.
- **After 0.5.0, Windows on a real machine:** 0.5.0 is checked on GitHub runners only; the interactive install, the Codex trust click-through, SmartScreen and a real user profile come after (the P0b Windows checklist).
- **Open, install source size:** Codex clones the whole install-source history; the owner decides after the first release shows the real size (see [ADR-0007](decisions/0007-release-pipeline-and-install-source.md)).
- **Later, one generator:** merging the two rule generators; deferred (see [ADR-0001](decisions/0001-one-rule-config.md)).
- **Later, a coordinator-validation step in the workflow template:** planned.
- **Done in 0.5.0 (P2):** the plugin trees are built into a folder at release time and never committed (see [ADR-0006](decisions/0006-one-go-binary.md), [ADR-0007](decisions/0007-release-pipeline-and-install-source.md)).
- **Done in 0.5.0 (P3):** the binary outside the plugin: the Mix package downloads and verifies it, and the setup action, `install.sh` and `install.ps1` deliver it for every other stack (the setup-check item that offers the CI step is P4).
- **Done in 0.5.0 (P5, spec phase):** built: the SPEC rules, `buenzli spec-check`, the post-edit hook, the Elixir flow reminder, `mix buenzli.spec_check` and the optional gate setup item. The spec review trial: steps 1 and 2 passed (step 2 after one rubric fix and a rerun), step 3 is pending in this run, step 4 (the Codex arm) is an owner item.
- **Dogfooding (owner, 2026-12-08):** once the Go checks exist, the repo runs them on its own Go code (the hooks and `fetch-rules` of 0.5.0), in `scripts/check` and CI.
