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
  alias Credo.Check.Params

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    allowed = Params.get(params, :allowed_files, __MODULE__)

    if Enum.any?(allowed, &suffix_match?(source_file.filename, &1)) do
      []
    else
      issue_meta = Credo.IssueMeta.for(source_file, params)
      test? = Regex.match?(~r{(^|/)test/}, source_file.filename)

      source_file
      |> Credo.Code.prewalk(&walk(&1, &2, issue_meta, test?))
      |> Common.finish(__MODULE__, source_file, issue_meta)
    end
  end

  # A suffix is whole path segments: `deadline_test.exs` does not allow `other_deadline_test.exs`.
  defp suffix_match?(filename, suffix),
    do: filename == suffix or String.ends_with?(filename, "/" <> suffix)

  # `sleep(:infinity)` parks a process (a placeholder child, a CLI after boot): no wait.
  defp walk({:|>, _, [:infinity, {{:., _, [_mod, :sleep]}, _, []} = call]}, issues, _m, _t),
    do: if(sleep?(call), do: {:parked, issues}, else: {call, issues})

  defp walk({{:., _, [_mod, :sleep]}, _, [:infinity]} = ast, issues, _issue_meta, _test?),
    do: if(sleep?(ast), do: {:parked, issues}, else: {ast, issues})

  defp walk(
         {{:., _, [{:__aliases__, _, [:Process]}, :sleep]}, meta, _args} = ast,
         issues,
         issue_meta,
         test?
       ),
       do: {ast, [issue(issue_meta, meta, "Process.sleep", test?) | issues]}

  defp walk({{:., _, [:timer, :sleep]}, meta, _args} = ast, issues, issue_meta, test?),
    do: {ast, [issue(issue_meta, meta, ":timer.sleep", test?) | issues]}

  defp walk(ast, issues, _issue_meta, _test?), do: {ast, issues}

  defp sleep?({{:., _, [{:__aliases__, _, [:Process]}, :sleep]}, _, _}), do: true
  defp sleep?({{:., _, [:timer, :sleep]}, _, _}), do: true
  defp sleep?(_ast), do: false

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
