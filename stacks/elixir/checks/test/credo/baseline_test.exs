defmodule PhoenixGuardrails.Credo.BaselineTest do
  # Writes the baseline cache in :persistent_term (global).
  use Credo.Test.Case, async: false

  alias PhoenixGuardrails.Credo.Baseline
  alias PhoenixGuardrails.Credo.NoSystemClock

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
      assert issue.message =~ "mix guardrails.credo_baseline --write"
    end)
  end

  test "other files have no allowance", %{key: key} do
    :persistent_term.put(key, {Baseline.stamp(), %{"NoSystemClock" => %{"lib/other.ex" => 5}}})
    @code |> to_source_file("lib/sample.ex") |> run_check(NoSystemClock) |> assert_issues()
  end

  describe "the cache follows the baseline file" do
    setup %{key: _} do
      dir =
        Path.join(System.tmp_dir!(), "guardrails_baseline_#{System.unique_integer([:positive])}")

      File.mkdir_p!(dir)
      file = Path.join(dir, "baseline.exs")
      previous = System.get_env("GUARDRAILS_BASELINE_FILE")
      System.put_env("GUARDRAILS_BASELINE_FILE", file)

      on_exit(fn ->
        :persistent_term.erase({Baseline, File.cwd!(), file})

        if previous,
          do: System.put_env("GUARDRAILS_BASELINE_FILE", previous),
          else: System.delete_env("GUARDRAILS_BASELINE_FILE")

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
end
