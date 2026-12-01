defmodule Mix.Tasks.Guardrails.SyncUsageRules do
  @shortdoc "Re-vendors deps/phoenix/usage-rules into .claude/rules/phoenix"
  @moduledoc """
  **Deprecated** in favour of `mix guardrails.rules_sync`, which merges the upstream
  usage rules with the playbook rules and house overlays and writes a versioned
  header and `glob-table.json`. This task still works and is kept for projects that
  vendor only the upstream files; it is not extended and may be removed in a later
  release.

  Copies each `deps/phoenix/usage-rules/<name>.md` verbatim into
  `.claude/rules/phoenix/<name>.md`, below a path-scoping frontmatter and one
  attribution line. A project test (see TEST_SUPPORT.md) fails when a dependency
  update changed a rule file and this task has not been run.

      mix guardrails.sync_usage_rules

  The `paths:` globs use the Mix project's `:app` (`lib/<app>_web/**`, ...).
  """
  use Mix.Task

  @source "deps/phoenix/usage-rules"
  @target ".claude/rules/phoenix"

  @names ~w(ecto elixir html liveview phoenix)

  @doc "Which files each vendored rule loads for (Claude Code `paths:` frontmatter)."
  def paths(name, app \\ app()) do
    web = "lib/#{app}_web"

    case name do
      "liveview" -> ["#{web}/**", "test/#{app}_web/**"]
      "html" -> ["#{web}/**", "test/#{app}_web/**"]
      "ecto" -> ["lib/#{app}/**", "priv/repo/**"]
      "elixir" -> ["lib/**", "test/**"]
      "phoenix" -> ["#{web}/router.ex", "#{web}/*.ex"]
    end
  end

  defp app, do: Mix.Project.config()[:app] || :my_app

  @doc "The vendored file's expected content for `name` (`liveview`, ...)."
  def render(name, body, version, app \\ app()) do
    paths = Enum.map_join(paths(name, app), "\n", &~s(  - "#{&1}"))

    """
    ---
    paths:
    #{paths}
    ---

    #{attribution(name, version)}

    """ <> body
  end

  @doc "The attribution line (the sync test skips it and compares the body)."
  def attribution(name, version),
    do:
      "<!-- From Phoenix #{version} deps/phoenix/usage-rules/#{name}.md (MIT, Copyright (c) 2014 Chris McCord). " <>
        "Vendored by `mix guardrails.sync_usage_rules`; do not edit. -->"

  def names, do: @names
  def source_path(name), do: Path.join(@source, name <> ".md")
  def target_path(name), do: Path.join(@target, name <> ".md")

  @doc "The vendored body: everything after the attribution line and the blank line after it."
  def body(content) do
    case String.split(content, ~r/^<!-- From Phoenix .*-->\n\n/m, parts: 2) do
      [_head, body] -> body
      _ -> nil
    end
  end

  @impl Mix.Task
  def run(_args) do
    version = phoenix_version()
    File.mkdir_p!(@target)

    for name <- names() do
      File.write!(target_path(name), render(name, File.read!(source_path(name)), version))
      Mix.shell().info("wrote #{target_path(name)}")
    end
  end

  defp phoenix_version do
    case Regex.run(~r/"phoenix": \{:hex, :phoenix, "([^"]+)"/, File.read!("mix.lock")) do
      [_, version] -> version
      _ -> "unknown"
    end
  end
end
