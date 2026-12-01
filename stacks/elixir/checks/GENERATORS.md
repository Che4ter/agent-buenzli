# Mix tasks

The `guardrails.*` tasks come with the `:phoenix_guardrails` dependency (README.md,
"Install"); run them from the project root. Module and app names in the templates are
`MyApp` placeholders where the task does not take them as arguments (the generators derive
the app and web namespaces from their module arguments).

- `guardrails.gen.live_list`, `guardrails.gen.form`, `guardrails.gen.context_write`
  (+ `Mix.Tasks.Guardrails.Gen.Common`): `Mix.Generator` templates in the shape the
  checks require (stream with counts, reset only in `handle_params`, broadcast handlers
  that re-insert one row; changeset form with the `{:error, %Ecto.Changeset{}}` clause;
  one `Repo.transact/2` with a `with` and no catch-all else). Bad arguments (wrong count,
  unknown switch, a module not matching `\A[A-Z]\w*(\.[A-Z]\w*)*\z`, a name not
  `snake_case`) print the usage and exit 2 without writing; the app prefix
  (`<App>.Repo`, `<App>.DataCase`) and the web prefix (`<Web>.ConnCase`,
  `<Web>.LiveAssert`) are the first segments of the module arguments. `live_list` takes
  `--helper Mod.fun` (default `<App>.Messages.ignore`): the generated catch-all
  `handle_info(message, socket)` calls that shared helper (OTP-17) and writes no private
  copy; pass the project's own helper, the one HandleInfoCatchAllViaHelper's `helper:`
  names. The package test
  `test/mix/guardrails_gen_test.exs` runs every check in scope (from
  `config.credo.exs.example`) on the output: zero issues.
- `guardrails.credo_baseline`: print / `--check` / `--write` the per-file baseline
  (`config/guardrails_baseline.exs`, or `GUARDRAILS_BASELINE_FILE`).
- `guardrails.ratchets` (`--write`): the source ratchet counts of
  `PhoenixGuardrails.Ratchets` (TEST_SUPPORT.md), paths from its options.
- `guardrails.rules_sync` (`--check` for CI): writes `.claude/rules/*.md` and
  `glob-table.json` from the `rules:` config in `mix.exs`: the playbook dependency
  (its checkout root, `deps/phoenix_guardrails` unless `deps_path:` moves it, also for
  the `sparse:`/`subdir:` dependency; a path dependency is refused; sources `stacks/elixir/rules/liveview.md`, short form
  `rules/liveview.md`), the upstream `deps/<package>/usage-rules/<name>.md` (written
  `"<package>:<name>"`) and the project's `rules/house/` overlays, under a versioned
  `<!-- GENERATED v1 by mix guardrails.rules_sync; ... -->` header that names every
  source and its commit or version. Config keys: `playbook:`, `house_dir:`,
  `edits_file:` (drop or replace upstream text; a stale entry fails the run),
  `out_dir:` (inside the project, never the overlay folder, the playbook or `deps/`; output names are `[a-z0-9][a-z0-9_.-]*\.md`, no
  duplicates; a symlink at a write target fails the run, files are written through a temp
  file and renamed; the symlink check guards against a stray link, it is not race-proof
  against an attacker writing into these folders at the same moment), `files:` (`{"liveview.md", sources: [...], paths: [...], house: "x.md"}`;
  `paths` hold globs or `:oban_workers`, which expands to the files with `use Oban.Worker`). Source paths and
  `house_dir:` must not contain whitespace. A write deletes generated files the config no
  longer produces; an unknown generated-header version in the folder fails the run. Never
  writes when a source is missing or the playbook is not in `mix.lock`
  (`mix deps.get`). `--check` exits non-zero for a missing, changed or stale file and
  ignores hand-written files without a header. The header and table contract:
  `core/process/rule-delivery.md`, section 5; options and grammar:
  `PhoenixGuardrails.RulesSync`; the package tests
  `test/mix/rules_sync_test.exs` and `test/mix/guardrails_rules_sync_task_test.exs`
  show a fixture. `rules.config.exs.example` is a complete `rules:` config (every rule file
  and module with its globs; `test/mix/rules_config_example_test.exs` keeps it in step).
- `guardrails.sync_usage_rules` (**deprecated**, superseded by `guardrails.rules_sync`;
  still works, not extended): vendor `deps/phoenix/usage-rules/*.md` into
  `.claude/rules/phoenix/` with a `paths:` frontmatter derived from the project's
  `:app`; the project test in TEST_SUPPORT.md guards it.
