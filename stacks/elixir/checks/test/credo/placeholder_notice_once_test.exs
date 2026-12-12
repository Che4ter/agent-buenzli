defmodule Buenzli.Credo.PlaceholderNoticeOnceTest do
  use Credo.Test.Case

  alias Credo.Execution
  alias Credo.Execution.ExecutionIssues

  # Every check that reports an unset placeholder config, with its default params: the notice is
  # one per run, not one per file (as NoReadInBroadcastHandler already did for `messages:`).
  @checks [
    Buenzli.Credo.BangInEvent,
    Buenzli.Credo.CatchAllElse,
    {Buenzli.Credo.ForbiddenCall, [rules: [%{id: "R", calls: ["MyApp.Repo.insert"]}]]},
    {Buenzli.Credo.ForbiddenLocalHelper, [shapes: [:blank_to_nil]]},
    Buenzli.Credo.HelperWriteRecheck,
    Buenzli.Credo.NoContextCallInComponent,
    Buenzli.Credo.NoContextReadInUpdate,
    Buenzli.Credo.NoIoInInit,
    Buenzli.Credo.NoReadInBroadcastHandler,
    Buenzli.Credo.NoWorkInRender,
    Buenzli.Credo.OneWritePerEvent,
    Buenzli.Credo.SizeGuard,
    Buenzli.Credo.SwallowedChangesetError,
    {Buenzli.Credo.UnsafeApi,
     [categories: [%{name: "sql", id: "UNSAFE-03", calls: ["MyApp.Repo.query!"]}]]}
  ]

  # Config notices that are not the placeholder one: a bad value, still one per run.
  @bad_config [
    {Buenzli.Credo.ForbiddenCall, [rules: [%{id: "R", calls: ["Foo.bar"], pth: "x"}]],
     "unknown rule key"},
    {Buenzli.Credo.ForbiddenCall, [rules: [%{id: "R", calls: ["Foo.bar"], arity: -1}]],
     "arity must be"},
    {Buenzli.Credo.NoInlineStyle, [csp_allows_inline_style: "false"], "must be true or false"},
    {Buenzli.Credo.UnsafeApi, [detectors: [:nope]], "unknown detectors"},
    {Buenzli.Credo.CatchAllElse, [context_prefix: "Real.Ctx", write_calls: [:bad]],
     "write_calls"},
    {Buenzli.Credo.HandleInfoCatchAllViaHelper, [helper: :bad], "param :helper"}
  ]

  defp files do
    for n <- 1..3,
        do:
          to_source_file(
            "defmodule Sample#{n} do\n  def handle_info(:x, s), do: {:noreply, s}\nend\n",
            "lib/my_app_web/live/sample#{n}.ex"
          )
  end

  # `shapes:` is on for ForbiddenLocalHelper: its notice belongs to that part.
  for {check, extra, regex} <-
        Enum.map(@checks, fn
          {check, extra} -> {check, extra, ~r/placeholder|is empty/}
          check -> {check, [], ~r/placeholder|is empty/}
        end) ++ @bad_config do
    test "#{inspect(check)} #{inspect(extra)}: two files with the config notice give one" do
      check = unquote(check)
      extra = unquote(Macro.escape(extra))
      regex = unquote(Macro.escape(regex))
      files = files()
      exec = Execution.build() |> Execution.put_source_files(files)

      assert :ok = check.run_on_all_source_files(exec, files, extra)

      notices =
        files
        |> Enum.flat_map(&ExecutionIssues.get(exec, &1))
        |> Enum.filter(&(&1.message =~ regex))

      assert [_one] = notices
    end
  end

  # `Buenzli.Credo.Common.first_reportable/2` never meets a file that does not parse, because
  # Credo (1.7.19) filters it out before any check runs: `Credo.SourceFile.parse/2` marks it
  # `:invalid` when `Credo.Code.ast/2` fails (`lib/credo/source_file.ex`, `lib/credo/code.ex`),
  # `Credo.CLI.Task.LoadAndValidateSourceFiles` keeps only the `:valid` ones in the execution
  # (`lib/credo/cli/task/load_and_validate_source_files.ex`), and `Credo.Check.Runner` reads the
  # files of the checks from there (`lib/credo/check/runner.ex`). Re-read them on a Credo bump.
  # The filter itself, end to end: `credo_unparsable_filter_test.exs`.
  test "Credo never hands a check an unparsable file (first_reportable relies on it)" do
    assert Credo.SourceFile.parse("defmodule A do\n", "a.ex").status == :invalid
    assert Credo.SourceFile.parse("defmodule A do\nend\n", "a.ex").status == :valid
  end
end
