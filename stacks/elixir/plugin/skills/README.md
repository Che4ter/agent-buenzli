# skills/

- `adopt/`: the Adopt steps of `stacks/elixir/README.md` as an agent checklist (confirm with the user, pin the latest `main` sha, dependency, Credo config, baseline, modules, `rules:` config, `mix guardrails.rules_sync`, core rules, verify); the SessionStart `setup-check` hook points to it.
- `phoenix-liveview-dataflow/`: the LiveView data-flow digest (each rule with its rule id and, where one exists, its check) plus the LiveView self-review checklist, for implementers and LiveView-specialist reviewers.
- `stacks/elixir/test/plugin/skill_names_test.sh`: keeps the skills generic (only `MyApp`, `PhoenixGuardrails` and library module names; only `guardrails.*` tasks; no review-finding ids).

Still to write: `lv-inventory` (LiveView inventory worksheet), `write-path-review`, `drift-audit`, `finding-to-check`.
