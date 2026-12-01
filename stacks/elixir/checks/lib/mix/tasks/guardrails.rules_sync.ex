defmodule Mix.Tasks.Guardrails.RulesSync do
  @shortdoc "Generate .claude/rules from the playbook, upstream usage rules and house overlays"
  @moduledoc """
  Writes `.claude/rules/*.md` and `.claude/rules/glob-table.json`.

      mix guardrails.rules_sync           # write
      mix guardrails.rules_sync --check   # exit 1 if a generated file differs, is missing or stale (CI)

  Exit status: 0 ok; 1 drift (`--check` only); 2 any other failure (usage, missing `rules:`
  config, a missing source, a stale edit, an unlocked playbook, a path-dependency playbook (its
  own message: path dependencies carry no commit), an unknown header version, a symlink at a
  write target, an unexpected raise).

  A write also deletes the files this task generated earlier that the config no longer
  produces (one line per deletion); hand-written files and files of another generator stay.
  Never writes when a source is missing, an upstream edit is stale or the playbook is
  not in `mix.lock`; the message names what to fix (`mix deps.get`). Configuration:
  the `rules:` key of `mix.exs`; its keys, the source forms, the generated header and
  the glob table are documented in `PhoenixGuardrails.RulesSync`, the contract in
  `core/process/rule-delivery.md` of the playbook, section 5.

  Supersedes `mix guardrails.sync_usage_rules`.
  """

  use Mix.Task

  alias PhoenixGuardrails.RulesSync

  @impl Mix.Task
  def run(argv), do: run(argv, Mix.Project.config()[:rules])

  @doc false
  def run(argv, config) do
    case OptionParser.parse(argv, strict: [check: :boolean]) do
      {opts, [], []} -> sync(Keyword.get(opts, :check, false), config)
      _ -> fail("usage: mix guardrails.rules_sync [--check]")
    end
  end

  defp sync(_check, nil) do
    fail(
      "guardrails.rules_sync: no `rules:` config in mix.exs " <>
        "(`rules: [files: [{\"liveview.md\", sources: [...], paths: [...]}]]`, see " <>
        "PhoenixGuardrails.RulesSync and the package README)"
    )
  end

  defp sync(check, config) do
    case guarded(fn -> do_sync(check, config) end) do
      {:crashed, exception} ->
        fail(
          "guardrails.rules_sync: unexpected failure (#{inspect(exception.__struct__)}): " <>
            "#{Exception.message(exception)}. Files may be partly written; run the task again."
        )

      result ->
        result
    end
  end

  # Any raise inside the generator (a broken edits file, an unreadable folder) is a setup
  # failure, exit 2; a raise must never reach the shell as exit 1, which means drift.
  # Mix.Error is not rescued here: `fail/1` and the drift error pass through untouched.
  defp guarded(fun) do
    fun.()
  rescue
    exception in Mix.Error -> reraise exception, __STACKTRACE__
    # rescue-ok: boundary: the task is the top of the call stack; any raise becomes exit 2
    exception -> {:crashed, exception}
  end

  defp do_sync(true, config) do
    case RulesSync.check(config: config) do
      :ok ->
        Mix.shell().info("rules: generated files are up to date")

      {:error, [%{kind: :build_error, message: message}]} ->
        fail(message)

      {:error, entries} ->
        Mix.raise(
          Enum.map_join(entries, "\n", &describe/1) <>
            "\nRun `mix guardrails.rules_sync` to regenerate."
        )
    end
  end

  defp do_sync(false, config) do
    case RulesSync.build(config: config) do
      {:ok, files} ->
        with :ok <- RulesSync.write(File.cwd!(), files),
             {:ok, removed} <- RulesSync.prune([config: config], files) do
          Enum.each(removed, &Mix.shell().info("rules: deleted #{&1} (no longer configured)"))
          Mix.shell().info("rules: wrote #{map_size(files)} files")
        else
          {:error, reason} -> fail(RulesSync.format_error(reason))
        end

      {:error, reason} ->
        fail(RulesSync.format_error(reason))
    end
  end

  # Drift is exit 1 (`Mix.raise/1`); every other failure is exit 2 (`Mix.raise/2` with
  # `exit_status: 2`), so CI can tell them apart.
  defp fail(message), do: Mix.raise(message, exit_status: 2)

  defp describe(%{kind: :build_error, message: message}), do: message
  defp describe(%{kind: kind, path: path}), do: "rules: #{path} is #{kind}"
end
