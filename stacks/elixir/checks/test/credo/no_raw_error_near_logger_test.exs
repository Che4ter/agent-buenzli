defmodule Buenzli.Credo.NoRawErrorNearLoggerTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoRawErrorNearLogger

  defp check(code), do: code |> to_source_file() |> run_check(NoRawErrorNearLogger)

  test "flags a message bound to a variable before the Logger call" do
    """
    defmodule Sample do
      require Logger

      def run do
        work()
      rescue
        e in Postgrex.Error ->
          msg = Exception.message(e)
          Logger.error(msg)
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 8 end)
  end

  test "flags a rescued exception interpolated into a Logger call" do
    ~S'''
    defmodule Sample do
      require Logger

      def run do
        work()
      rescue
        err -> Logger.warning("failed: #{inspect(err)}")
      end
    end
    '''
    |> check()
    |> assert_issue()
  end

  test "accepts the describer, the struct name, functions without Logger, and Exception.message inside Logger (NoRawErrorInLogger's)" do
    ~S'''
    defmodule Sample do
      require Logger
      alias MyApp.ErrorText

      def a do
        work()
      rescue
        e -> Logger.error("failed: #{ErrorText.describe_error(e)} #{inspect(e.__struct__)}")
      end

      def b(e), do: Exception.message(e)

      def c do
        work()
      rescue
        e -> Logger.error(Exception.message(e))
      end
    end
    '''
    |> check()
    |> refute_issues()
  end

  test "a configured describer delegate is safe" do
    code = ~S'''
    defmodule Sample do
      require Logger
      alias MyApp.Notes.NoteServer.Util

      def touch(state) do
        write(state)
      rescue
        exception ->
          Logger.warning("heartbeat write failed: " <> Util.describe_error(exception))
          :ok
      end
    end
    '''

    code |> check() |> assert_issue()

    code
    |> to_source_file()
    |> run_check(NoRawErrorNearLogger,
      describers: [
        "MyApp.ErrorText.*",
        "MyApp.Notes.NoteServer.Util.describe_error"
      ]
    )
    |> refute_issues()
  end

  test "the default message is neutral; the describe param names the helper" do
    code = ~S'''
    defmodule Sample do
      require Logger

      def run do
        work()
      rescue
        err -> Logger.warning("failed: #{inspect(err)}")
      end
    end
    '''

    [issue] = code |> to_source_file() |> run_check(NoRawErrorNearLogger)
    assert issue.message =~ "log the project's error-kind helper instead."
    refute issue.message =~ "MyApp"

    [issue] =
      code
      |> to_source_file()
      |> run_check(NoRawErrorNearLogger, describe: "MyApp.ErrorText.describe_error/1")

    assert issue.message =~ "log MyApp.ErrorText.describe_error/1 instead."
  end

  test "a piped Logger call is a Logger call" do
    ~S'''
    defmodule Sample do
      require Logger

      def run do
        work()
      rescue
        error ->
          "failed: #{inspect(error)}" |> Logger.error()
      end
    end
    '''
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 8 end)
  end

  test "a piped Exception.message is left to NoRawErrorInLogger, like the direct one" do
    source =
      ~S'''
      defmodule Sample do
        require Logger

        def run do
          work()
        rescue
          error ->
            "failed: #{Exception.message(error)}" |> Logger.error()
        end
      end
      '''
      |> to_source_file()

    source |> run_check(NoRawErrorNearLogger) |> refute_issues()
    source |> run_check(Buenzli.Credo.NoRawErrorInLogger) |> assert_issue()
  end

  test "a rescued name is one only inside its rescue clause" do
    """
    defmodule Sample do
      def run(x) do
        with {:ok, y} <- fetch(x) do
          y
        else
          error -> Logger.error("failed: \#{kind(error)}")
        end
      rescue
        error -> reraise error, __STACKTRACE__
      end
    end
    """
    |> to_source_file()
    |> run_check(Buenzli.Credo.NoRawErrorNearLogger)
    |> refute_issues()
  end

  test "the same name in a try inside the function is still reported in its clause" do
    """
    defmodule Sample do
      def run(x) do
        case fetch(x) do
          {:error, error} -> Logger.warning(kind(error))
          ok -> ok
        end

        try do
          call(x)
        rescue
          error -> Logger.error("boom: \#{inspect(error)}")
        end
      end
    end
    """
    |> to_source_file()
    |> run_check(Buenzli.Credo.NoRawErrorNearLogger)
    |> assert_issue(fn issue -> assert issue.line_no == 11 end)
  end

  test "honours raw-error-ok on a rescued name in its clause" do
    """
    defmodule Sample do
      def run(x) do
        call(x)
      rescue
        # raw-error-ok: a parse error of a constant holds no row data
        error -> Logger.error("boom: \#{inspect(error)}")
      end
    end
    """
    |> to_source_file()
    |> run_check(Buenzli.Credo.NoRawErrorNearLogger)
    |> refute_issues()
  end

  test "every rescue of the function is read" do
    """
    defmodule Sample do
      def run(x) do
        try do
          call(x)
        rescue
          first -> Logger.error("boom: \#{inspect(first)}")
        end

        try do
          call(x)
        rescue
          second -> Logger.error("boom: \#{inspect(second)}")
        end
      end
    end
    """
    |> to_source_file()
    |> run_check(Buenzli.Credo.NoRawErrorNearLogger)
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end
end
