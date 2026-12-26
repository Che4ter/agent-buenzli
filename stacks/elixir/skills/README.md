# skills/

- `adopt/`: the Adopt steps of `stacks/elixir/README.md` as an agent checklist (confirm with the user, pin the latest release tag, dependency, Credo config, baseline, modules, the `buenzli.toml` config, `mix buenzli.rules_sync` (which also writes the core rules; downloads and checks the `buenzli` binary, or `BUENZLI_BIN` names one), verify, the lines of Phoenix's `AGENTS.md` that contradict a rule, and as an option the library `boundary`); the SessionStart `setup-check` hook points to it.
- `phoenix-liveview-dataflow/`: the LiveView data-flow digest (each rule with its rule id and, where one exists, its check) plus the LiveView self-review checklist, for implementers and LiveView-specialist reviewers.
- `stacks/elixir/test/skills/skill_names_test.sh`: keeps the skills generic (only `MyApp`, `Buenzli` and library module names; only `buenzli.*` tasks; no review-finding ids) and that `adopt` keeps its `AGENTS.md` step.

Still to write: `lv-inventory` (LiveView inventory worksheet), `write-path-review`, `drift-audit`, `finding-to-check`.
