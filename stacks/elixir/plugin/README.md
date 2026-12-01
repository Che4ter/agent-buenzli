# buenzli-elixir (Claude Code plugin)

A Claude Code plugin (`.claude-plugin/plugin.json`), `buenzli-elixir` in the `agent-buenzli` marketplace (repo root `.claude-plugin/marketplace.json`): the hook in `hooks/` (registered by `hooks/hooks.json`, fails open) and the skills in `skills/`. Plugins cannot ship rules or CLAUDE.md, so rule texts reach a project through `mix guardrails.rules_sync` of the checks package, which writes `.claude/rules/` from `stacks/elixir/rules/` and the chosen `stacks/elixir/modules/` ([core/process/rule-delivery.md](../../../core/process/rule-delivery.md)). The language-free hooks `instructions-log.sh` and `digest-inject.sh` live in `core/plugin/` (plugin `buenzli-core`).

Install: `claude plugin install buenzli-elixir@agent-buenzli --scope project` after adding the marketplace (root [README.md](../../../README.md#install)). Hand registration still works: merge `hooks/settings.snippet.json` into the project's `.claude/settings.local.json` and replace `<playbook>` with the path of a playbook checkout.

Tests live outside the plugin folder (it is copied into every user's plugin cache): `sh stacks/elixir/test/plugin/credo_changed_unit_test.sh` (the hook's pure parts), `sh stacks/elixir/test/plugin/credo_changed_test.sh` (hook, in a temp fixture project) and `sh stacks/elixir/test/plugin/skill_names_test.sh` (skills stay generic).
