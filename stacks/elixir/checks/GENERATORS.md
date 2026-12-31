# Mix tasks

The `buenzli.*` tasks come with the `:buenzli_elixir` dependency (README.md,
"Install"); run them from the project root. Module and app names in the templates are
`MyApp` placeholders where the task does not take them as arguments (the generators derive
the app and web namespaces from their module arguments).

- `buenzli.gen.live_list`, `buenzli.gen.form`, `buenzli.gen.context_write`
  (+ `Mix.Tasks.Buenzli.Gen.Common`): `Mix.Generator` templates in the shape the
  checks require (stream with ids and a count, reset only in `handle_params`, broadcast handlers
  that re-insert one row; changeset form with the `{:error, %Ecto.Changeset{}}` clause;
  one `Repo.transact/2` with a `with` and no catch-all else). They presume a Phoenix 1.8
  app with a configured scope (`mix phx.gen.auth` writes one): every context call, the
  subscription included, passes `socket.assigns.current_scope` first, and the context
  function of `context_write` starts with `%Scope{} = scope` (`<App>.Accounts.Scope`). The
  functions and broadcast messages the views expect are those of `mix phx.gen.live`
  (`get_note!(scope, id)`, `change_note(scope, note, attrs)`,
  `update_note(scope, note, attrs)`, `list_notes(scope)`, `subscribe_notes(scope)`;
  `{:created | :updated | :deleted, row}`); each task's `mix help` states its part. A view
  goes to `lib/<app>_web/live/`, its test to `test/<app>_web/live/`. Bad arguments (wrong count,
  unknown switch, a module not matching `\A[A-Z]\w*(\.[A-Z]\w*)*\z`, a name not
  `snake_case`) print the usage and exit 2 without writing; the app prefix
  (`<App>.Repo`, `<App>.DataCase`) and the web prefix (`<Web>.ConnCase`) are the first segments of the module arguments. `live_list` cuts
  one `s` off the list name for the singular, or takes it from `--singular NAME`, and takes
  `--helper Mod.fun` (default `<App>.Messages.ignore`): the generated catch-all
  `handle_info(message, socket)` calls that shared helper (OTP-17) and writes no private
  copy; pass the project's own helper, the one HandleInfoCatchAllViaHelper's `helper:`
  names (the task prints one for a project without it). `live_list --edit PATH` adds rows that are edited in place, several at once: a
  LiveComponent per open row (`<LiveView>.Editor`) owns the row, the text and the version, the
  open rows stand in the URL, and a deleted row stays until its editor is closed (deleted while the connection is down, its text
  is lost and the page says so). The package test
  `test/mix/buenzli_gen_test.exs` runs every check in scope (from
  `config.credo.exs.example`) on the output (zero issues), and compiles it without a warning against an app with the
  context of `phx.gen.live` (`test/fixtures/scoped_app.ex.txt`).
- `buenzli.gen.local_time App.LocalTime [--order dmy|ymd]`: the app's one module for local times
  (ELX-09, SPEC-12): `parse/3` (text, zone, range; no default range, refusals say why and name the
  day that was read), `format/2`, `day/2` and `day_bounds/2`, with tests that run as they are once
  a time zone database is configured. The package's own tests run it against
  `test/fixtures/zurich_only.ex.txt`.
- `buenzli.credo_baseline`: print / `--check` / `--write` the per-file baseline
  (`config/buenzli_baseline.exs`, or `BUENZLI_BASELINE_FILE`). `--write` refuses a count that
  rose; `--write --allow-rise` writes it.
- `buenzli.ratchets` (`--write`): the source ratchet counts of
  `Buenzli.Ratchets` (TEST_SUPPORT.md), paths from its options. `--write` refuses a count that
  rose; `--write --allow-rise` writes it.
- `buenzli.rules_sync` (`--check` for CI, `--convert` for a `buenzli.toml` from before 0.15): writes
  `.claude/rules/*.md` and `glob-table.json`. The `buenzli` binary does the work, the task tells it what only Mix
  knows. What it writes, the config and the header are the contract of `core/process/rule-delivery.md`, section 5;
  a config with every key is `buenzli.toml.example`. On this side:
  - `Mix.Tasks.Buenzli.RulesSync` finds the verified binary, asks it with `fetch-rules --needs` what the config names,
    hands over a JSON file (`fetch-rules --request`), prints the answer and passes on the exit status;
  - `Buenzli.RulesSync.Request` builds that file: the app or the apps of an umbrella, the checkout and its commit in
    `mix.lock`, folder and version of each package whose text is taken, the evaluated `rules/upstream_edits.exs`, and the
    files behind `:oban_workers`;
  - `Buenzli.Deps` reads `mix.lock` and the dependency folders (`deps_path:`, `MIX_DEPS_PATH`); a path dependency has no
    commit and is refused.

  The task's own test is `test/mix/buenzli_rules_sync_task_test.exs`; the cases of the generator are in
  `core/go/fetchrules/`.
- `buenzli.sync_usage_rules` (**deprecated**, superseded by `buenzli.rules_sync`;
  still works, not extended): vendor `deps/phoenix/usage-rules/*.md` into
  `.claude/rules/phoenix/` with a `paths:` frontmatter derived from the project's
  `:app`; the project test in TEST_SUPPORT.md guards it.
