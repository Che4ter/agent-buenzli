defmodule Buenzli.Credo.BaselineTest do
  # Writes the baseline cache in :persistent_term (global).
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.IndexFromParams
  alias Buenzli.Credo.NoSystemClock
  alias Credo.CLI.Options
  alias Credo.Execution
  alias Credo.Execution.ExecutionIssues

  @code """
  defmodule Sample do
    def a, do: DateTime.utc_now()
    def b, do: DateTime.utc_now()
  end
  """

  setup do
    key = {Baseline, File.cwd!(), Baseline.path()}
    previous = :persistent_term.get(key, nil)

    on_exit(fn ->
      if previous, do: :persistent_term.put(key, previous), else: :persistent_term.erase(key)
    end)

    %{key: key}
  end

  defp run(key, allowed) do
    :persistent_term.put(
      key,
      {Baseline.stamp(), %{"NoSystemClock" => %{"lib/sample.ex" => allowed}}}
    )

    @code |> to_source_file("lib/sample.ex") |> run_check(NoSystemClock)
  end

  test "an allowance equal to the count silences the file", %{key: key} do
    key |> run(2) |> refute_issues()
  end

  test "a count above the allowance reports every issue", %{key: key} do
    key |> run(1) |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "a count below the allowance asks to lower it", %{key: key} do
    key
    |> run(3)
    |> assert_issue(fn issue ->
      assert issue.message =~ "mix buenzli.credo_baseline --write"
    end)
  end

  describe "a run that names files, for a check that reads other files" do
    @live """
    defmodule MyAppWeb.RowsLive do
      def handle_event("drop", %{"index" => i}, socket), do: MyApp.Rows.drop(socket, i)
      def handle_event("cut", %{"index" => i}, s), do: Enum.at(s.rows, String.to_integer(i))
    end
    """

    # The messages for the live view, whose first hit lies in a file outside the run.
    defp partial(key, allowed, switches) do
      :persistent_term.put(
        key,
        {Baseline.stamp(), %{"IndexFromParams" => %{"lib/rows_live.ex" => allowed}}}
      )

      live = to_source_file(@live, "lib/rows_live.ex")

      exec = %{
        (Execution.build()
         |> Execution.put_source_files([live]))
        | cli_options: %Options{switches: switches}
      }

      :ok = IndexFromParams.run_on_all_source_files(exec, [live], [])
      for issue <- ExecutionIssues.get(exec, live), do: issue.message
    end

    test "a count below the allowance is no reason to lower it", %{key: key} do
      assert partial(key, 2, %{files_included: ["lib/rows_live.ex"]}) == []
      assert [message] = partial(key, 2, %{files_included: []})
      assert message =~ "mix buenzli.credo_baseline --write"
    end

    test "a count above the allowance is still reported", %{key: key} do
      assert [message] = partial(key, 0, %{files_included: ["lib/rows_live.ex"]})
      refute message =~ "credo_baseline"
    end
  end

  test "other files have no allowance", %{key: key} do
    :persistent_term.put(key, {Baseline.stamp(), %{"NoSystemClock" => %{"lib/other.ex" => 5}}})
    @code |> to_source_file("lib/sample.ex") |> run_check(NoSystemClock) |> assert_issues()
  end

  describe "the cache follows the baseline file" do
    setup %{key: _} do
      dir =
        Path.join(System.tmp_dir!(), "buenzli_baseline_#{System.unique_integer([:positive])}")

      File.mkdir_p!(dir)
      file = Path.join(dir, "baseline.exs")
      previous = System.get_env("BUENZLI_BASELINE_FILE")
      System.put_env("BUENZLI_BASELINE_FILE", file)

      on_exit(fn ->
        :persistent_term.erase({Baseline, File.cwd!(), file})

        if previous,
          do: System.put_env("BUENZLI_BASELINE_FILE", previous),
          else: System.delete_env("BUENZLI_BASELINE_FILE")

        File.rm_rf!(dir)
      end)

      %{bfile: file}
    end

    defp write_baseline(file, allowed, mtime) do
      File.write!(file, inspect(%{"NoSystemClock" => %{"lib/sample.ex" => allowed}}))
      File.touch!(file, mtime)
    end

    test "a rewritten file replaces the cached allowance in a long-lived VM", %{bfile: file} do
      write_baseline(file, 2, {{2030, 1, 1}, {0, 0, 0}})
      @code |> to_source_file("lib/sample.ex") |> run_check(NoSystemClock) |> refute_issues()

      write_baseline(file, 1, {{2030, 1, 1}, {0, 0, 10}})

      @code
      |> to_source_file("lib/sample.ex")
      |> run_check(NoSystemClock)
      |> assert_issues(fn issues -> assert length(issues) == 2 end)
    end

    test "a rewrite within the same second is seen when the size differs", %{bfile: file} do
      same = {{2030, 1, 1}, {0, 0, 0}}
      write_baseline(file, 2, same)
      @code |> to_source_file("lib/sample.ex") |> run_check(NoSystemClock) |> refute_issues()

      File.write!(file, inspect(%{"NoSystemClock" => %{"lib/sample.ex" => 1}}) <> "\n")
      File.touch!(file, same)

      @code
      |> to_source_file("lib/sample.ex")
      |> run_check(NoSystemClock)
      |> assert_issues(fn issues -> assert length(issues) == 2 end)
    end
  end

  describe "environment switches" do
    setup do
      old_file = System.get_env("BUENZLI_BASELINE_FILE")
      old_off = System.get_env("BUENZLI_BASELINE")

      on_exit(fn ->
        restore("BUENZLI_BASELINE_FILE", old_file)
        restore("BUENZLI_BASELINE", old_off)
      end)
    end

    defp restore(name, nil), do: System.delete_env(name)
    defp restore(name, value), do: System.put_env(name, value)

    test "the default baseline file is config/buenzli_baseline.exs" do
      System.delete_env("BUENZLI_BASELINE_FILE")
      assert Baseline.path() == "config/buenzli_baseline.exs"
    end

    test "BUENZLI_BASELINE=off ignores the file" do
      key = {Baseline, File.cwd!(), Baseline.path()}
      data = %{"NoSystemClock" => %{"lib/sample.ex" => 2}}
      :persistent_term.put(key, {Baseline.stamp(), data})
      on_exit(fn -> :persistent_term.erase(key) end)

      System.delete_env("BUENZLI_BASELINE")
      assert Baseline.allowed(NoSystemClock, "lib/sample.ex") == 2

      System.put_env("BUENZLI_BASELINE", "off")
      assert Baseline.allowed(NoSystemClock, "lib/sample.ex") == 0
    end

    test "the retired baseline env name from before 0.4.0 no longer switches the baseline off" do
      # Built from parts so the retired name is not written out in the source (clean cut, no fallback).
      retired = "GUARDRAILS" <> "_BASELINE"
      key = {Baseline, File.cwd!(), Baseline.path()}
      data = %{"NoSystemClock" => %{"lib/sample.ex" => 2}}
      :persistent_term.put(key, {Baseline.stamp(), data})
      previous = System.get_env(retired)

      on_exit(fn ->
        :persistent_term.erase(key)
        restore(retired, previous)
      end)

      System.delete_env("BUENZLI_BASELINE")
      System.put_env(retired, "off")
      assert Baseline.allowed(NoSystemClock, "lib/sample.ex") == 2
    end
  end
end
