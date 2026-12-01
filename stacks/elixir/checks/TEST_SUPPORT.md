# Test support

Modules of the `:phoenix_guardrails` dependency for a project's own tests (they are
compiled with the dependency in `:dev` and `:test`; nothing is copied).

- `PhoenixGuardrails.LiveAssert`: `capture_renders/2` (changed assign keys and stream
  inserts/deletes/resets per render, from `[:phoenix, :live_view, :render, :start]`),
  `stream_ops/1`, `changed_keys/1`, `socket_size/1`. Reads the private
  `Phoenix.LiveView.LiveStream` fields; the package test
  `test/test_support/live_assert_test.exs` pins them (LiveView 1.x). Needs LiveView (and `:telemetry`):
  compiled only when `phoenix_live_view` is present.
- `PhoenixGuardrails.QueryBudget`: `count(pid, fun, opts)` = Ecto queries the given
  process ran during `fun` (repo telemetry, emitted in the querying process). Needs the
  `:telemetry` application (any Phoenix or Ecto project has it); in a project without it the
  package still compiles warning-free and `count/3` raises `UndefinedFunctionError`. The event
  is `opts[:event]`, `config :phoenix_guardrails, :query_event`, or
  `[<app>, :repo, :query]`.
- `PhoenixGuardrails.Ratchets`: source counts that may only fall (raw `<form>`, inline
  `to_form`/map forms, `:for` without `:key`, components without attr/slot, helper
  copies). Paths default to `lib/<app>_web`, `lib`, `lib/<app>/ecto_helpers.ex` and the
  ratchet file `test/quality/ratchets.exs`; override with
  `config :phoenix_guardrails, :ratchets, web: ..., lib: ..., blank_to_nil_home: ...,
  ratchet_file: ...` or per call. `mix guardrails.ratchets --write` writes the file.
- `PhoenixGuardrails.CredoConfig`: `checks/1` reads the `checks.extra` list of a Credo
  config, `in_scope?/2` applies a check's `files:` scope.

## Project tests

The drift guard (fails on a rise and on an unrecorded fall):

```elixir
defmodule MyApp.Quality.RatchetsTest do
  use ExUnit.Case, async: true

  test "no ratchet count rose or fell without updating the ratchet file" do
    assert PhoenixGuardrails.Ratchets.check() == :ok
  end
end
```

The reference modules that plans tell agents to copy pass every check in scope with
zero tolerance (a path outside the baseline, so no allowance applies):

```elixir
defmodule MyApp.Quality.ReferenceModulesTest do
  use Credo.Test.Case, async: true

  alias PhoenixGuardrails.CredoConfig

  @references ["lib/my_app_web/live/note_live/index.ex", "lib/my_app/notes.ex"]
  @checks CredoConfig.checks("config/.credo.exs")

  for file <- @references do
    test "#{file} passes every guardrail check in scope" do
      file = unquote(file)

      for {check, params} <- @checks, CredoConfig.in_scope?(file, params[:files]) do
        file
        |> File.read!()
        |> to_source_file("reference/" <> file)
        |> run_check(check, Keyword.delete(params, :files))
        |> refute_issues()
      end
    end
  end
end
```

The vendored Phoenix usage rules match `deps/phoenix/usage-rules/`:

```elixir
defmodule MyApp.Quality.UsageRulesSyncTest do
  use ExUnit.Case, async: true

  alias Mix.Tasks.Guardrails.SyncUsageRules

  for name <- SyncUsageRules.names() do
    test "#{name}.md matches deps/phoenix/usage-rules" do
      name = unquote(name)
      vendored = File.read!(SyncUsageRules.target_path(name))

      assert SyncUsageRules.body(vendored) == File.read!(SyncUsageRules.source_path(name)),
             "run `mix guardrails.sync_usage_rules`"
    end
  end
end
```
