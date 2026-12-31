# Test support

Modules of the `:buenzli_elixir` dependency for a project's own tests (they are
compiled with the dependency in `:dev` and `:test`; nothing is copied).

- `Buenzli.LiveAssert`: `capture_renders/2` (changed assign keys and stream
  inserts/deletes/resets per render, from `[:phoenix, :live_view, :render, :start]`; those of a
  LiveComponent too, also when its parent draws it),
  `stream_ops/1`, `changed_keys/1`, `socket_size/1`. Reads the private
  `Phoenix.LiveView.LiveStream` fields; the package test
  `test/test_support/live_assert_test.exs` pins them (LiveView 1.x). Needs LiveView (and `:telemetry`):
  compiled only when `phoenix_live_view` is present.
- `Buenzli.SchemaAssert`: `assert_foreign_keys_indexed(MyApp.Repo, except: [])` fails for every
  foreign key of the test database that no index serves (MIG-08, PostgreSQL). `except:` takes
  `{"constraint_name", "reason"}`; an entry that is no longer needed fails too, and so does a
  database without any foreign key. `foreign_keys_without_index(MyApp.Repo)` returns the list.
- `Buenzli.QueryBudget`: `count(pid, fun, opts)` = Ecto queries the given
  process ran during `fun` (repo telemetry, emitted in the querying process). Needs the
  `:telemetry` application (any Phoenix or Ecto project has it); in a project without it the
  package still compiles warning-free and `count/3` raises `UndefinedFunctionError`. It listens
  to `opts[:event]`, else to `config :buenzli_elixir, :query_event`, else to every running repo.
  When it counted nothing and no running repo sends the event it listened to, it raises: a 0
  would say nothing. `expect_none: true` accepts it for an event that no repo names.
- `Buenzli.Ratchets`: source counts that may only fall (raw `<form>`, inline
  `to_form`/map forms, `:for` without `:key`, components without attr/slot, helper
  copies, orders that end in no unique key, second-precision `timestamps`). Paths default to `lib/<app>_web`, `lib`, `lib/<app>/ecto_helpers.ex` and the
  ratchet file `config/buenzli_ratchets.exs` (`test/quality/ratchets.exs` where a project has it from
  before 0.14.0: move it, or name it in `test_ignore_filters:` of `mix.exs`, else Elixir 1.19 and newer warn about it
  and `mix test --warnings-as-errors` fails); override with
  `config :buenzli_elixir, :ratchets, web: ..., lib: ..., blank_to_nil_home: ...,
  ratchet_file: ..., unique_keys: [...], pagination_calls: [...]` or per call.
  `mix buenzli.ratchets --write` writes the file; it refuses a count above the committed one
  unless `--allow-rise` is given. A count rises only through the flag, for a new or changed
  check, with the reason in the commit, never to get a change merged. A ratchet file that does not
  evaluate (merge conflict markers, for example) is an error that names it: resolve the file (either
  side will do, then write), or delete it for a first write, or use `--allow-rise`; the last two
  check no rise. A `lib` or `web` that is no folder raises;
  `web: nil` is a project without a web folder. An umbrella root has no `lib`: see
  [Ratchets in an umbrella](#ratchets-in-an-umbrella).
- `Buenzli.CredoConfig`: `checks/1` reads the `checks.extra` list of a Credo
  config, `in_scope?/2` applies a check's `files:` scope.

## Ratchets in an umbrella

Each app has its own ratchet file and drift test. `mix buenzli.ratchets` takes neither `web:`
nor `root:`, and `config :buenzli_elixir, :ratchets` is shared by all apps, so pass the app's
own options per call. The default web folder of an app `shop_web` is `lib/shop_web_web`, so a
web app usually sets `web: "lib/shop_web"`; an app without a web folder sets `web: nil`.

Write an app's file from inside the app (also when its test says to run
`mix buenzli.ratchets --write`):

```sh
cd apps/shop_web
mix run --no-start -e '
  opts = [web: "lib/shop_web"]
  {:ok, _counts} = Buenzli.Ratchets.write(opts)
'
```

A risen count fails that match and names it; `Buenzli.Ratchets.write(opts ++ [allow_rise: true])`
writes it, under the same rule as the flag. The app's drift test (next section) passes the same options:
`Buenzli.Ratchets.check(web: "lib/shop_web")`.

## Project tests

The drift guard (fails on a rise and on an unrecorded fall):

```elixir
defmodule MyApp.Quality.RatchetsTest do
  use ExUnit.Case, async: true

  test "no ratchet count rose or fell without updating the ratchet file" do
    assert Buenzli.Ratchets.check() == :ok
  end
end
```

The reference modules that plans tell agents to copy pass every check in scope with
zero tolerance (a path outside the baseline, so no allowance applies):

```elixir
defmodule MyApp.Quality.ReferenceModulesTest do
  use Credo.Test.Case, async: true

  alias Buenzli.CredoConfig

  @references ["lib/my_app_web/live/note_live/index.ex", "lib/my_app/notes.ex"]
  @checks CredoConfig.checks("config/.credo.exs")

  # the dependency is `runtime: false`, so nothing has started Credo
  setup_all do
    {:ok, _apps} = Application.ensure_all_started(:credo)
    :ok
  end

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

Only for a project that vendors the Phoenix usage rules with the deprecated `mix buenzli.sync_usage_rules`
(`mix buenzli.rules_sync --check` does this job otherwise): they match `deps/phoenix/usage-rules/`:

```elixir
defmodule MyApp.Quality.UsageRulesSyncTest do
  use ExUnit.Case, async: true

  alias Mix.Tasks.Buenzli.SyncUsageRules

  for name <- SyncUsageRules.names() do
    test "#{name}.md matches deps/phoenix/usage-rules" do
      name = unquote(name)
      vendored = File.read!(SyncUsageRules.target_path(name))

      assert SyncUsageRules.body(vendored) == File.read!(SyncUsageRules.source_path(name)),
             "run `mix buenzli.sync_usage_rules`"
    end
  end
end
```
