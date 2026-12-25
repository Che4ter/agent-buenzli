defmodule Buenzli.Credo.GenericLogRefuteInAsyncTest do
  use Credo.Test.Case

  alias Buenzli.Credo.GenericLogRefuteInAsync

  defp check(body, head \\ "use ExUnit.Case, async: true") do
    """
    defmodule SampleTest do
      #{head}

      test "x", %{pid: pid, secret: secret} do
        #{body}
      end
    end
    """
    |> to_source_file("test/sample_test.exs")
    |> run_check(GenericLogRefuteInAsync)
  end

  defp captured(refute_line),
    do: "log = capture_log(fn -> Sample.run(pid) end)\n#{refute_line}"

  test "flags a plain literal refuted on captured log text" do
    for line <- [
          ~s|refute log =~ "error"|,
          ~s|refute log =~ ~s(could not)|,
          ~s|refute log =~ ~S(could not)|,
          ~s|refute String.contains?(log, "[error]")|,
          ~s|refute log =~ "Bearer", "leaked"|
        ] do
      assert [%{trigger: "refute", message: message}] = line |> captured() |> check()
      assert message =~ "TEST-27"
    end
  end

  test "flags every way to capture" do
    for body <- [
          ~s|refute capture_log(fn -> Sample.run(pid) end) =~ "error"|,
          ~s|log = ExUnit.CaptureLog.capture_log(fn -> Sample.run(pid) end)\nrefute log =~ "error"|,
          ~s|{_result, log} = with_log(fn -> Sample.run(pid) end)\nrefute log =~ "error"|,
          ~s|{result, log} =\n  ExUnit.CaptureLog.with_log(fn -> Sample.run(pid) end)\nassert result\nrefute log =~ "error"|,
          ~s|assert log = capture_log(fn -> Sample.run(pid) end)\nrefute log =~ "error"|,
          ~s|log = fn -> Sample.run(pid) end \|> capture_log()\nrefute log \|> String.contains?("error")|
        ] do
      assert [_] = check(body)
    end
  end

  test "flags a literal that only holds a module name" do
    for literal <- ["no WriteInReadOnlyMode", "Sample.Worker stopped"] do
      assert [_] = "refute log =~ #{inspect(literal)}" |> captured() |> check()
    end
  end

  test "reads helper functions" do
    for kind <- ["def", "defp"] do
      """
      defmodule SampleTest do
        use ExUnit.Case, async: true

        #{kind} quiet(pid) do
          log = capture_log(fn -> Sample.run(pid) end)
          refute log =~ "error"
        end
      end
      """
      |> to_source_file("test/sample_test.exs")
      |> run_check(GenericLogRefuteInAsync)
      |> assert_issue()
    end
  end

  test "reads every section of a definition with rescue, catch or after" do
    refuting = ~s|refute capture_log(fn -> Sample.run() end) =~ "error"|

    for {head, section} <- [
          {~s|test "x"|, "after"},
          {~s|test "x"|, "rescue"},
          {"def quiet", "catch"}
        ],
        body <- [
          "  #{refuting}\n#{section}\n  _ -> :ok",
          "  :ok\n#{section}\n  _ -> #{refuting}"
        ] do
      """
      defmodule SampleTest do
        use ExUnit.Case, async: true

        #{head} do
        #{body}
        end
      end
      """
      |> to_source_file("test/sample_test.exs")
      |> run_check(GenericLogRefuteInAsync)
      |> assert_issue()
    end
  end

  test "reads an alias of CaptureLog" do
    "log = Logs.capture_log(fn -> Sample.run(pid) end)\nrefute log =~ \"error\""
    |> check("use ExUnit.Case, async: true\n  alias ExUnit.CaptureLog, as: Logs")
    |> assert_issue()
  end

  test "passes a literal unique to the test" do
    for line <- [
          ~s|refute log =~ secret|,
          ~s|refute log =~ "user \#{pid}"|,
          ~s|refute log =~ "WriteInReadOnlyMode"|,
          ~s|refute log =~ "Sample.Worker"|,
          ~s|refute log =~ ~S(Sample.Worker)|
        ] do
      line |> captured() |> check() |> refute_issues()
    end
  end

  test "passes what is no captured log" do
    for body <- [
          ~s|html = render(pid)\nrefute html =~ "error"|,
          ~s|log = Sample.log(pid)\nrefute log =~ "error"|,
          ~s|log = Sample.capture_log(pid)\nrefute log =~ "error"|,
          ~s|{log, _rest} = with_log(fn -> Sample.run(pid) end)\nrefute log =~ "error"|,
          captured(~s|assert log =~ "error"|),
          captured(~s|refute Sample.member?(log, "error")|),
          ~s|{:ok, rest} = Sample.pair(pid)\nrefute rest =~ "error"|
        ] do
      body |> check() |> refute_issues()
    end
  end

  test "passes a module that is not async" do
    for head <- [
          "use ExUnit.Case, async: false",
          "use ExUnit.Case",
          "use Sample.DataCase",
          "use Sample.Web, :view"
        ] do
      ~s|refute log =~ "error"| |> captured() |> check(head) |> refute_issues()
    end
  end

  test "reads each module by its own async option" do
    """
    defmodule SyncTest do
      use ExUnit.Case

      test "x" do
        refute capture_log(fn -> :ok end) =~ "error"
      end
    end

    defmodule AsyncTest do
      use Sample.ConnCase, async: true

      test "x" do
        refute capture_log(fn -> :ok end) =~ "error"
      end
    end
    """
    |> to_source_file("test/sample_test.exs")
    |> run_check(GenericLogRefuteInAsync)
    |> assert_issue(fn issue -> assert issue.line_no == 13 end)
  end

  test "a nested module is async by its own option only" do
    """
    defmodule OuterTest do
      use ExUnit.Case, async: true

      defmodule SyncTest do
        use ExUnit.Case, async: false

        test "x" do
          refute capture_log(fn -> :ok end) =~ "error"
        end
      end
    end
    """
    |> to_source_file("test/sample_test.exs")
    |> run_check(GenericLogRefuteInAsync)
    |> refute_issues()
  end

  test "passes a module of one statement, which holds no use beside a test" do
    """
    defmodule SampleTest do
      def quiet, do: refute(capture_log(fn -> :ok end) =~ "error")
    end
    """
    |> to_source_file("test/sample_test.exs")
    |> run_check(GenericLogRefuteInAsync)
    |> refute_issues()
  end

  test "marker log-refute-ok with a reason exempts its own line only" do
    """
    log = capture_log(fn -> Sample.run(pid) end)
    # log-refute-ok: only this module logs the word
    refute log =~ "one"
    refute log =~ "two" # log-refute-ok: only this module logs the word
    refute log =~ "three"
    # log-refute-ok:
    refute log =~ "four"
    """
    |> check()
    |> then(&assert(Enum.sort(Enum.map(&1, fn i -> i.line_no end)) == [9, 11]))
  end
end
