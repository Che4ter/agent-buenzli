defmodule Buenzli.Credo.NoProcessSleep do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [allowed_files: []],
    explanations: [
      check: """
      `Process.sleep/1` and `:timer.sleep/1` block the calling process. In runtime code use
      `Process.send_after/3` and handle the message. In tests (TEST-01) synchronize with
      `assert_receive`, `Process.monitor/1`, `:sys.get_state/1` or the project's wait helper,
      never in real time. The few allowed exceptions (a boot backoff, the test wait helpers) are
      excluded by scope in the Credo config, or listed in `allowed_files:`.
      `sleep(:infinity)` parks a process (no wait) and is not reported.

      Params: `allowed_files` (path suffixes of files that may sleep, matched on whole segments; say why in a comment
      there, for example a test whose name states a captured-deadline contract).
      """,
      params: [allowed_files: "Path suffixes of files that may sleep."]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.Check.Params

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    allowed = Params.get(params, :allowed_files, __MODULE__)

    if Enum.any?(allowed, &suffix_match?(source_file.filename, &1)) do
      []
    else
      issue_meta = Credo.IssueMeta.for(source_file, params)
      test? = Regex.match?(~r{(^|/)test/}, source_file.filename)

      aliases = Aliases.aliases(Credo.SourceFile.ast(source_file))

      source_file
      |> Credo.Code.prewalk(&walk(&1, &2, issue_meta, {test?, aliases}))
      |> Common.finish(__MODULE__, source_file, issue_meta)
    end
  end

  # A suffix is whole path segments: `deadline_test.exs` does not allow `other_deadline_test.exs`.
  defp suffix_match?(filename, suffix),
    do: filename == suffix or String.ends_with?(filename, "/" <> suffix)

  # `sleep(:infinity)` parks a process (a placeholder child, a CLI after boot): no wait.
  defp walk({:|>, _, [:infinity, {_, _, []} = call]} = ast, issues, _issue_meta, {_, aliases}),
    do: if(sleep(call, aliases), do: {:parked, issues}, else: {ast, issues})

  defp walk({_, meta, args} = ast, issues, issue_meta, {test?, aliases}) do
    case sleep(ast, aliases) do
      nil -> {ast, issues}
      _ when args == [:infinity] -> {:parked, issues}
      trigger -> {ast, [issue(issue_meta, meta, trigger, test?) | issues]}
    end
  end

  defp walk(ast, issues, _issue_meta, _ctx), do: {ast, issues}

  # The name of the sleep a node calls, or nil.
  defp sleep(node, aliases) do
    case Calls.target(node, aliases) do
      {mod, :sleep} when mod in ["Process", ":timer"] -> "#{mod}.sleep"
      _ -> nil
    end
  end

  defp issue(issue_meta, meta, trigger, true),
    do:
      Common.issue(
        issue_meta,
        __MODULE__,
        "TEST-01: no real-time waits in tests: synchronize with assert_receive, " <>
          "Process.monitor/1 or :sys.get_state/1 (#{trigger})",
        meta[:line],
        trigger
      )

  defp issue(issue_meta, meta, trigger, false),
    do:
      Common.issue(
        issue_meta,
        __MODULE__,
        "#{trigger} blocks the process: use Process.send_after/3.",
        meta[:line],
        trigger
      )
end
